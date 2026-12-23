package engine

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"haul/internal/core"
)

var errChanged = errors.New("remote file changed, verify source before restart")
var errCheckpoint = errors.New("invalid or unsupported aria2 checkpoint, use restart")

type Transient struct {
	Message string
	After   time.Time
}

func (e *Transient) Error() string { return e.Message }

func throttled(res *http.Response) error {
	if res.StatusCode != 429 && res.StatusCode != 503 {
		return nil
	}
	raw := res.Header.Get("Retry-After")
	when, _ := http.ParseTime(raw)
	if seconds, err := strconv.ParseUint(raw, 10, 31); err == nil {
		when = time.Now().Add(time.Duration(seconds) * time.Second)
	}
	return &Transient{Message: fmt.Sprintf("server busy (HTTP %d)", res.StatusCode), After: when}
}

func metadata(ctx context.Context, client *http.Client, raw string) (core.Source, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, http.MethodHead, raw, nil)
	if e != nil {
		return core.Source{}, nil
	}
	req.Header.Set("User-Agent", "aria2/1.37.0")
	req.Header.Set("Accept-Encoding", "identity")
	res, e := client.Do(req)
	if e != nil {
		return core.Source{}, &Transient{Message: "network unavailable, checking again later"}
	}
	defer res.Body.Close()
	if err := throttled(res); err != nil {
		return core.Source{}, err
	}
	if res.StatusCode != http.StatusOK {
		return core.Source{}, nil
	}
	src := core.Source{SourceSize: res.ContentLength}
	if strings.EqualFold(res.Header.Get("Accept-Ranges"), "bytes") {
		src.RangeStatus = "advertised"
	} else if res.Header.Get("Accept-Ranges") == "none" {
		src.RangeStatus = "unsupported"
	}
	tag := res.Header.Get("ETag")
	if len(tag) >= 2 && strings.HasPrefix(tag, "\"") && strings.HasSuffix(tag, "\"") && !strings.ContainsAny(tag[1:len(tag)-1], "\"\r\n") {
		src.ETag = tag
	} else if t, e := http.ParseTime(res.Header.Get("Last-Modified")); e == nil && res.ContentLength > 0 {
		src.LastModified = t.UTC().Format(http.TimeFormat)
	}
	return src, nil
}

// Probe runs outside the queue loop. Never discard partial data or accept a
// changed source just because the HTTP server doesn't implement HEAD.
func Probe(ctx context.Context, j core.Job) (core.Source, error) {
	return ProbeChecked(ctx, j, &Check{})
}

func ProbeChecked(ctx context.Context, j core.Job, check *Check) (core.Source, error) {
	var zero core.Source
	client, err := networkClient(check.Network)
	if err != nil {
		return zero, err
	}
	defer client.CloseIdleConnections()
	check.client = client
	if e := os.MkdirAll(j.Stage(), 0700); e != nil {
		return zero, e
	}
	info, e := os.Lstat(j.Stage())
	if e != nil || !info.IsDir() {
		return zero, errors.New("unsafe staging directory")
	}
	if _, e = os.Lstat(j.Path); !os.IsNotExist(e) {
		return zero, errors.New("destination already exists or is inaccessible")
	}
	var partial, control bool
	for _, path := range []string{j.Payload(), j.Payload() + ".aria2"} {
		f, e := os.Lstat(path)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || !f.Mode().IsRegular() {
			return zero, errors.New("invalid partial file")
		}
		if path == j.Payload() {
			partial = true
		} else {
			control = true
		}
	}
	if partial != control || !partial && j.Done > 0 {
		return zero, errors.New("missing partial data or checkpoint, use restart")
	}
	if !partial {
		return metadata(ctx, client, j.URL)
	}
	total, spans, err := Checkpoint(j)
	if err != nil {
		return zero, err
	}
	replacing := j.Candidate != ""
	if replacing {
		j.URL = j.Candidate
	}
	src, err := metadata(ctx, client, j.URL)
	if err != nil {
		return zero, err
	}
	if replacing {
		if j.Checksum == "" && (j.ETag == "" || j.ETag != src.ETag || src.SourceSize != total) {
			return zero, errors.New("replacement needs the original strong ETag and size or a supplied checksum")
		}
		j.Source = src
	}
	if src.SourceSize > 0 && src.SourceSize != total || j.ETag != "" && src.ETag != "" && src.ETag != j.ETag ||
		j.LastModified != "" && src.LastModified != "" && src.LastModified != j.LastModified {
		return zero, errChanged
	}
	// Always require real 206 support, even for a matching strong ETag.
	// Modification times alone cannot distinguish same-size replacements.
	if !replacing && !j.Recheck && (j.Checksum != "" || j.ETag != "" && src.ETag == j.ETag) {
		if len(spans) > 0 {
			spans = []span{{spans[0].start, spans[0].start + 1}}
		}
	}
	if !j.AllowVerification {
		var cost int64
		for _, s := range spans {
			cost += s.end - s.start
		}
		if cost > 1 {
			return zero, &VerificationRequired{Bytes: cost}
		}
	}
	if err := verifyRanges(ctx, j, total, spans, check); err != nil {
		return zero, err
	}
	source := j.Source
	source.RangeStatus = "verified"
	return source, nil
}

// aria2 version 1 HTTP control files contain a bitmap of complete pieces,
// followed by finer-grained bitmaps for unfinished pieces. Read only. Never
// infer saved progress from file size, which may include sparse holes.
// https://github.com/aria2/aria2/blob/release-1.37.0/src/DefaultBtProgressInfoFile.cc
type span struct{ start, end int64 } // end is exclusive
func savedRanges(r io.Reader) (int64, []span, error) {
	var h struct {
		Version                uint16
		Flags, HashSize, Piece uint32
		Total, Uploaded        uint64
		MapSize                uint32
	}
	read := func(v any) error { return binary.Read(r, binary.BigEndian, v) }
	if read(&h) != nil || h.Version != 1 || h.Flags != 0 || h.HashSize != 0 || h.Piece == 0 || h.Total == 0 || h.Total > 1<<60 || h.MapSize > 8<<20 {
		return 0, nil, errCheckpoint
	}
	total, piece := int64(h.Total), int64(h.Piece)
	var spans []span
	bitmap := func(start, size, unit int64, n uint32) error {
		bits := (size + unit - 1) / unit
		if int64(n) != (bits+7)/8 || n > 8<<20 {
			return errCheckpoint
		}
		data := make([]byte, n)
		if _, e := io.ReadFull(r, data); e != nil {
			return errCheckpoint
		}
		for i := int64(0); i < bits; i++ {
			if data[i/8]&(0x80>>(i%8)) == 0 {
				continue
			}
			from, to := start+i*unit, start+min(size, (i+1)*unit)
			if len(spans) > 0 && spans[len(spans)-1].end == from {
				spans[len(spans)-1].end = to
			} else {
				if len(spans) >= 65536 {
					return errCheckpoint
				}
				spans = append(spans, span{from, to})
			}
		}
		return nil
	}
	if e := bitmap(0, total, piece, h.MapSize); e != nil {
		return 0, nil, e
	}
	var count uint32
	if read(&count) != nil || count > 65536 {
		return 0, nil, errCheckpoint
	}
	for range count {
		var p struct{ Index, Size, MapSize uint32 }
		if read(&p) != nil || int64(p.Index) > (total-1)/piece {
			return 0, nil, errCheckpoint
		}
		offset := int64(p.Index) * piece
		if int64(p.Size) != min(total-offset, piece) {
			return 0, nil, errCheckpoint
		}
		if e := bitmap(offset, int64(p.Size), 16<<10, p.MapSize); e != nil {
			return 0, nil, e
		}
	}
	return total, spans, nil
}

func Checkpoint(j core.Job) (int64, []span, error) {
	f, err := os.Open(j.Payload() + ".aria2")
	if err != nil {
		return 0, nil, errCheckpoint
	}
	defer f.Close()
	total, spans, err := savedRanges(f)
	info, statErr := os.Lstat(j.Payload())
	if err != nil || statErr != nil || !info.Mode().IsRegular() || j.Total > 0 && j.Total != total || j.SourceSize > 0 && j.SourceSize != total || j.Done > 0 && len(spans) == 0 {
		return 0, nil, errCheckpoint
	}
	slices.SortFunc(spans, func(a, b span) int { return cmp.Compare(a.start, b.start) })
	var end int64
	for _, part := range spans {
		if part.start < end || part.end > info.Size() {
			return 0, nil, errCheckpoint
		}
		end = part.end
	}
	return total, spans, nil
}

func verifyRanges(ctx context.Context, j core.Job, total int64, spans []span, check *Check) error {
	file, e := os.Open(j.Payload())
	if e != nil {
		return e
	}
	defer file.Close()
	var local, remote [32 << 10]byte
	if len(spans) == 0 {
		return compare(ctx, j, nil, 0, 1, total, local[:], remote[:], check)
	}
	for _, part := range spans {
		for start := part.start; start < part.end; {
			end := min(part.end, start+8<<20)
			if e := compare(ctx, j, file, start, end, total, local[:], remote[:], check); e != nil {
				return e
			}
			start = end
		}
	}
	return nil
}

func compare(ctx context.Context, j core.Job, file *os.File, start, end, total int64, local, remote []byte, check *Check) error {
	// Keep the network timeout independent of waits under live speed caps.
	ctx, cancel := context.WithCancel(ctx)
	timeout := time.AfterFunc(5*time.Minute, cancel)
	defer timeout.Stop()
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, j.URL, nil)
	if e != nil {
		return errors.New("invalid source URL")
	}
	if j.ETag != "" {
		req.Header.Set("If-Match", j.ETag)
	} else if j.LastModified != "" {
		req.Header.Set("If-Unmodified-Since", j.LastModified)
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end-1))
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", "aria2/1.37.0")
	res, e := check.client.Do(req)
	timeout.Stop()
	if e != nil {
		return &Transient{Message: "cannot reach source to verify saved data"}
	}
	defer res.Body.Close()
	if err := throttled(res); err != nil {
		return err
	}
	if res.StatusCode == http.StatusPreconditionFailed || j.ETag != "" && res.Header.Get("ETag") != "" && j.ETag != res.Header.Get("ETag") {
		return errChanged
	}
	if res.StatusCode == http.StatusOK {
		return errors.New("server ignored range request, use restart")
	}
	if res.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("cannot verify saved data (HTTP %d)", res.StatusCode)
	}
	if res.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", start, end-1, total) {
		return errChanged
	}
	for pos := start; pos < end; {
		n := min(int64(len(local)), end-pos)
		if rate := check.Budget.rate(); rate > 0 {
			n = min(n, max(1, rate/8))
		}
		if file != nil {
			if _, e := file.ReadAt(local[:n], pos); e != nil {
				return errCheckpoint
			}
		}
		if rate := check.JobBudget.rate(); rate > 0 {
			n = min(n, max(1, rate/8))
			if e := check.JobBudget.wait(ctx, n); e != nil {
				return e
			}
		}
		if e := check.Budget.wait(ctx, n); e != nil {
			return e
		}
		timeout.Reset(5 * time.Minute)
		got, e := io.ReadFull(res.Body, remote[:n])
		timeout.Stop()
		check.Received.Add(int64(got))
		if e != nil {
			return errors.New("interrupted verification, retry later")
		}
		if file != nil && !bytes.Equal(local[:n], remote[:n]) {
			return errChanged
		}
		if file != nil {
			check.Verified.Add(n)
		}
		pos += n
	}
	return nil
}
