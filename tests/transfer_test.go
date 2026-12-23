package tests

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"haul/internal/client"
	"haul/internal/core"
	"haul/internal/daemon"
)

func TestDaemonProcess(t *testing.T) {
	if os.Getenv("HAUL_TEST_PROCESS") != "yes" {
		return
	}
	c, e := core.Load()
	if e != nil {
		t.Fatal(e)
	}
	c.Downloads.Directory = os.Getenv("HAUL_TEST_OUT")
	c.Downloads.Split = "1048576"
	c.Downloads.Connections = 4
	c.UI.Refresh = 100 * time.Millisecond
	c.Desktop.Notifications = false
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer cancel()
	if e = daemon.Run(ctx, c); e != nil {
		t.Fatal(e)
	}
}

type slow struct{ http.ResponseWriter }

func (w slow) Write(b []byte) (int, error) {
	time.Sleep(6 * time.Millisecond)
	return w.ResponseWriter.Write(b)
}
func isolated(t *testing.T) func() *exec.Cmd {
	t.Helper()
	if _, e := exec.LookPath("aria2c"); e != nil {
		if os.Getenv("HAUL_REQUIRE_ENGINE") == "1" {
			t.Fatal("missing required aria2c")
		}
		t.Skip("requires aria2c")
	}
	dir, e := os.MkdirTemp("", "haul-test")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	for _, k := range []string{"XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(k, dir)
	}
	t.Setenv("HAUL_TEST_PROCESS", "yes")
	t.Setenv("HAUL_TEST_OUT", dir)
	return func() *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=^TestDaemonProcess$")
		cmd.Stderr = os.Stderr
		cmd.Stdout = os.Stdout
		if e := cmd.Start(); e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
		for i := 0; i < 100; i++ {
			if _, e := client.Call(core.Request{Op: "list"}); e == nil {
				return cmd
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("daemon startup timed out")
		return nil
	}
}
func call(t *testing.T, r core.Request) core.Response {
	t.Helper()
	res, e := client.Call(r)
	if e != nil {
		t.Fatal(e)
	}
	return res
}
func waitJob(t *testing.T, id, state string, progress bool) *core.Job {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	var j *core.Job
	for time.Now().Before(deadline) {
		res := call(t, core.Request{Op: "list"})
		for _, job := range res.Queue.Jobs {
			if job.ID == id {
				j = job
			}
		}
		if j != nil {
			if j.State == state && (!progress || j.Done > 128*1024) {
				return j
			}
			if j.State == core.Failed || j.State == core.Completed {
				break
			}
		}
		time.Sleep(80 * time.Millisecond)
	}
	t.Fatalf("want %s, got %+v", state, j)
	return nil
}
func TestTransfer(t *testing.T) {
	start := isolated(t)
	data := make([]byte, 32<<20)
	for i := range data {
		data[i] = byte(i*31 + i>>16)
	}
	var ranges atomic.Int32
	var version atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			ranges.Add(1)
		}
		w.Header().Set("ETag", fmt.Sprintf("\"v%d\"", version.Load()))
		http.ServeContent(slow{w}, r, "file.bin", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	proc := start()
	add := func() string { return call(t, core.Request{Op: "add", URLs: []string{srv.URL + "/file.bin"}}).IDs[0] }
	id := add()
	waitJob(t, id, core.Active, true)
	call(t, core.Request{Op: "pause", IDs: []string{id}})
	paused := waitJob(t, id, core.Paused, false)
	if _, e := os.Stat(paused.Payload() + ".aria2"); e != nil {
		t.Fatal("checkpoint", e)
	}
	proc.Process.Kill()
	proc.Wait()
	proc = start()
	waitJob(t, id, core.Paused, false)
	call(t, core.Request{Op: "resume", IDs: []string{id}})
	waitJob(t, id, core.Active, true)
	children, e := exec.Command("pgrep", "-P", strconv.Itoa(proc.Process.Pid), "aria2c").Output()
	if e != nil {
		t.Fatal(e)
	}
	pid, e := strconv.Atoi(strings.TrimSpace(string(children)))
	if e != nil {
		t.Fatal(e)
	}
	if e = syscall.Kill(pid, syscall.SIGKILL); e != nil {
		t.Fatal(e)
	}
	done := waitJob(t, id, core.Completed, false)
	actual, e := os.ReadFile(done.Path)
	if e != nil || !bytes.Equal(actual, data) {
		t.Fatalf("file differs: %v", e)
	}
	if ranges.Load() < 2 {
		t.Fatal("missing parallel range requests")
	}
	id = add()
	waitJob(t, id, core.Active, true)
	call(t, core.Request{Op: "pause", IDs: []string{id}})
	j := waitJob(t, id, core.Paused, false)
	if j.Path == done.Path {
		t.Fatal("collision")
	}
	version.Add(1)
	call(t, core.Request{Op: "resume", IDs: []string{id}})
	j = waitJob(t, id, core.Failed, false)
	if !strings.Contains(j.Problem, "changed") {
		t.Fatalf("unexpected error %q", j.Problem)
	}
}
func TestSmall(t *testing.T) {
	start := isolated(t)
	data := []byte("complete payload")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/file", 302)
			return
		}
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/chunked" {
			w.(http.Flusher).Flush()
		}
		w.Write(data)
	}))
	defer srv.Close()
	start()
	for _, name := range []string{"redirect", "chunked", "missing", "bad"} {
		hash := fmt.Sprintf("%x", sha256.Sum256(data))
		state := core.Completed
		if name == "bad" {
			hash = strings.Repeat("0", 64)
			state = core.Failed
		}
		if name == "missing" {
			state = core.Failed
		}
		id := call(t, core.Request{Op: "add", URLs: []string{srv.URL + "/" + name}, Checksum: hash}).IDs[0]
		j := waitJob(t, id, state, false)
		b, e := os.ReadFile(filepath.Clean(j.Path))
		if state == core.Completed && (e != nil || !bytes.Equal(b, data)) {
			t.Fatalf("invalid result %v", e)
		}
		if state == core.Failed && !os.IsNotExist(e) {
			t.Fatal("published failed transfer")
		}
	}
}

func TestHTTPFailures(t *testing.T) {
	start := isolated(t)
	var tries atomic.Int32
	payload := bytes.Repeat([]byte("haul"), 2<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/retry":
			if r.Method == "GET" && tries.Add(1) == 1 {
				http.Error(w, "try later", http.StatusServiceUnavailable)
				return
			}
		case "/truncated":
			w.Header().Set("Content-Length", "10000")
			w.Write([]byte("short"))
			return
		}
		// Deliberately ignore Range requests.
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		if r.Method == "GET" {
			w.Write(payload)
		}
	}))
	defer srv.Close()
	start()
	ids := call(t, core.Request{Op: "add", URLs: []string{srv.URL + "/plain", srv.URL + "/retry", srv.URL + "/truncated"}}).IDs
	for i, id := range ids[:2] {
		j := waitJob(t, id, core.Completed, false)
		data, e := os.ReadFile(j.Path)
		if e != nil || !bytes.Equal(data, payload) {
			t.Fatal("wrong non-range result", e)
		}
		if i == 1 && j.Retries != 1 {
			t.Fatalf("expected one managed retry, got %d", j.Retries)
		}
	}
	j := waitJob(t, ids[2], core.Failed, false)
	if _, e := os.Stat(j.Path); !os.IsNotExist(e) {
		t.Fatal("truncated file published")
	}
}

func TestConcurrentClients(t *testing.T) {
	start := isolated(t)
	start()
	call(t, core.Request{Op: "playlist-create", Playlist: "hold", Parallel: 2})
	call(t, core.Request{Op: "playlist-pause", Playlist: "hold"})
	var stream client.Stream
	defer stream.Close()
	r, e := stream.Next()
	if e != nil || r.Queue == nil {
		t.Fatal(e)
	}
	added := make(chan error, 8)
	for range 8 {
		go func() {
			_, e := client.Call(core.Request{Op: "add", Playlist: "hold", URLs: []string{"https://example.invalid/file"}})
			added <- e
		}()
	}
	successes := 0
	for range 8 {
		if <-added == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatal("concurrent duplicate accepted")
	}
	r, e = stream.Next()
	if e != nil || r.Queue == nil || len(r.Queue.Jobs) != 1 || r.Queue.Jobs[0].State != core.Paused {
		t.Fatalf("bad stream event %v %v", r, e)
	}
}

type measuredWriter struct {
	slow
	sent *atomic.Int64
}

func (w measuredWriter) Write(b []byte) (int, error) {
	n, err := w.slow.Write(b)
	w.sent.Add(int64(n))
	return n, err
}

func TestStoppedResume(t *testing.T) {
	start := isolated(t)
	data := make([]byte, 32<<20)
	for i := range data {
		data[i] = byte(i*137 + i>>17)
	}
	var sent atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"stable"`)
		http.ServeContent(measuredWriter{slow{w}, &sent}, r, "payload", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	start()
	id := call(t, core.Request{Op: "add", URLs: []string{srv.URL + "/payload"}}).IDs[0]
	deadline := time.Now().Add(15 * time.Second)
	for waitJob(t, id, core.Active, true).Done < 8<<20 {
		if time.Now().After(deadline) {
			t.Fatal("no progress")
		}
		time.Sleep(50 * time.Millisecond)
	}
	call(t, core.Request{Op: "cancel", IDs: []string{id}})
	stopped := waitJob(t, id, core.Cancelled, false)
	// The stop intent is visible before the writer has checkpointed.
	for stopped.Connections != 0 {
		if time.Now().After(deadline) {
			t.Fatal("writer still active")
		}
		time.Sleep(50 * time.Millisecond)
		stopped = waitJob(t, id, core.Cancelled, false)
	}
	if _, err := os.Stat(stopped.Payload() + ".aria2"); err != nil {
		t.Fatal("stop lost checkpoint", err)
	}
	before := sent.Load()
	call(t, core.Request{Op: "resume", IDs: []string{id}})
	j := waitJob(t, id, core.Completed, false)
	result, err := os.ReadFile(j.Path)
	if err != nil || !bytes.Equal(result, data) {
		t.Fatalf("resumed file differs, err %v", err)
	}
	// A new GID may open a plain GET for metadata, then close it early.
	if n := sent.Load() - before; n > int64(len(data))-stopped.Done+(2<<20) {
		t.Fatalf("sent %d bytes after stop with %d already saved", n, stopped.Done)
	}
}

// No ETag, no Last-Modified and no HEAD support. The server still honors ranges.
func TestNativeResume(t *testing.T) {
	start := isolated(t)
	data := make([]byte, 32<<20)
	for i := range data {
		data[i] = byte(i*137 + i>>17)
	}
	var gets, full atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "HEAD" {
			w.WriteHeader(405)
			return
		}
		gets.Add(1)
		if r.Header.Get("Range") == "" {
			full.Add(1)
		}
		http.ServeContent(slow{w}, r, "payload", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	start()
	id := call(t, core.Request{Op: "add", URLs: []string{srv.URL + "/payload"}}).IDs[0]
	var done int64
	for range 2 {
		deadline := time.Now().Add(15 * time.Second)
		for {
			j := waitJob(t, id, core.Active, true)
			if j.Done > done+512*1024 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("resume made no progress")
			}
			time.Sleep(50 * time.Millisecond)
		}
		call(t, core.Request{Op: "pause", IDs: []string{id}})
		paused := waitJob(t, id, core.Paused, false)
		done = paused.Done
		n := gets.Load()
		time.Sleep(350 * time.Millisecond)
		still := waitJob(t, id, core.Paused, false)
		if still.Done != done || still.Speed != 0 || still.Connections != 0 || gets.Load() != n {
			t.Fatal("transfer continued while paused")
		}
		call(t, core.Request{Op: "resume", IDs: []string{id}})
		blocked := waitJob(t, id, core.Failed, false)
		if blocked.VerifyBytes == 0 || gets.Load() != n || blocked.Check.Received != 0 {
			t.Fatal("unexpected unapproved network verification", blocked.Check)
		}
		call(t, core.Request{Op: "retry", AllowVerification: true, IDs: []string{id}})
	}
	j := waitJob(t, id, core.Completed, false)
	result, e := os.ReadFile(j.Path)
	if e != nil || !bytes.Equal(result, data) || full.Load() > 1 {
		t.Fatalf("bad data or restarted transfer, err %v, full requests %d", e, full.Load())
	}
}

func TestResumeValidation(t *testing.T) {
	for _, test := range []string{"date", "changed-date", "changed-bytes", "ignored-range"} {
		t.Run(test, func(t *testing.T) {
			start := isolated(t)
			data := bytes.Repeat([]byte("abcdefgh"), 2<<20)
			var changed, conditional atomic.Bool
			const date = "Mon, 02 Jan 2006 15:04:05 GMT"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				original := !changed.Load()
				if test == "date" || test == "changed-date" {
					w.Header().Set("Last-Modified", date)
					if !original && test == "changed-date" {
						w.Header().Set("Last-Modified", "Wed, 04 Jan 2006 15:04:05 GMT")
					}
					if !original && r.Method == "GET" && r.Header.Get("If-Unmodified-Since") == date {
						conditional.Store(true)
					}
				}
				if !original && test == "ignored-range" && r.Method == "GET" {
					w.WriteHeader(http.StatusOK)
					return
				}
				if !original && test == "changed-bytes" && r.Method == "GET" {
					http.ServeContent(w, r, "test", time.Time{}, bytes.NewReader(bytes.Repeat([]byte("X"), len(data))))
					return
				}
				http.ServeContent(slow{w}, r, "test", time.Time{}, bytes.NewReader(data))
			}))
			defer srv.Close()
			start()
			id := call(t, core.Request{Op: "add", URLs: []string{srv.URL + "/test"}}).IDs[0]
			waitJob(t, id, core.Active, true)
			call(t, core.Request{Op: "pause", IDs: []string{id}})
			j := waitJob(t, id, core.Paused, true)
			changed.Store(true)
			call(t, core.Request{Op: "resume", AllowVerification: true, IDs: []string{id}})
			if test == "date" {
				waitJob(t, id, core.Completed, false)
				if b, e := os.ReadFile(j.Path); e != nil || !bytes.Equal(b, data) || !conditional.Load() {
					t.Fatalf("date resume failed: %v conditional=%v", e, conditional.Load())
				}
			} else {
				failed := waitJob(t, id, core.Failed, false)
				if !strings.Contains(failed.Problem, "changed") && !strings.Contains(failed.Problem, "ignored range") {
					t.Fatal(failed.Problem)
				}
				if _, e := os.Stat(j.Path); !os.IsNotExist(e) {
					t.Fatal("unverified data published")
				}
				if _, e := os.Stat(j.Payload()); e != nil {
					t.Fatal("lost partial", e)
				}
				res := confirmRemoval(t, []string{id}, true)
				if res.Counts().Applied != 1 {
					t.Fatalf("delete failed %+v", res.Results)
				}
				if _, e := os.Stat(j.Payload()); !os.IsNotExist(e) {
					t.Fatal("partial not removed")
				}
			}
		})
	}
}

func TestConcurrentBatches(t *testing.T) {
	isolated(t)()
	call(t, core.Request{Op: "playlist-create", Playlist: "held"})
	call(t, core.Request{Op: "playlist-pause", Playlist: "held"})
	ids := call(t, core.Request{Op: "add", Playlist: "held", URLs: []string{"http://localhost/1", "http://localhost/2", "http://localhost/3"}}).IDs
	results := make(chan core.Response, 2)
	for _, id := range ids[1:] {
		go func() {
			res, err := client.Call(core.Request{Op: "pause", Batch: true, ExactIDs: true, IDs: []string{ids[0], id, ids[0]}})
			if err != nil {
				res.Error = err.Error()
			}
			results <- res
		}()
	}
	var applied, skipped int
	for range 2 {
		res := <-results
		if res.Error != "" || len(res.Results) != 2 || res.Results[0].ID != ids[0] || res.Results[1].Status != core.Applied {
			t.Fatalf("bad response %+v", res)
		}
		c := res.Counts()
		applied += c.Applied
		skipped += c.Skipped
	}
	if applied != 3 || skipped != 1 {
		t.Fatalf("applied %d skipped %d", applied, skipped)
	}
	// A legacy command must still fail as a unit.
	if _, err := client.Call(core.Request{Op: "resume", IDs: []string{ids[0], "missing"}}); err == nil {
		t.Fatal("legacy command accepted invalid target")
	}
	for _, j := range call(t, core.Request{Op: "list"}).Queue.Jobs {
		if !j.Manual {
			t.Fatal("lost manual hold", j.ID)
		}
	}
}

func confirmRemoval(t *testing.T, ids []string, physical bool) core.Response {
	t.Helper()
	r := core.Request{Op: "preview-remove", IDs: ids, Delete: physical, ExactIDs: true}
	p := call(t, r).Preview
	if p == nil || p.Key == "" {
		t.Fatalf("no removal preview %+v", p)
	}
	r.Op, r.Confirmation, r.DeleteMany = "commit-remove", p.Key, physical && len(ids) > 1
	return call(t, r)
}

func TestActiveRemoval(t *testing.T) {
	isolated(t)()
	data := bytes.Repeat([]byte("01234567"), 8<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/done" {
			http.ServeContent(w, r, "done", time.Time{}, bytes.NewReader(data[:1024]))
			return
		}
		http.ServeContent(slow{w}, r, "partial", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	doneID := call(t, core.Request{Op: "add", URLs: []string{srv.URL + "/done"}}).IDs[0]
	done := waitJob(t, doneID, core.Completed, false)
	call(t, core.Request{Op: "playlist-create", Playlist: "serial", Parallel: 1})
	ids := call(t, core.Request{Op: "add", Playlist: "serial", URLs: []string{srv.URL + "/partial", srv.URL + "/kept", srv.URL + "/other"}}).IDs
	partial := waitJob(t, ids[0], core.Active, true)
	assertQueued := func(id string) {
		t.Helper()
		for _, j := range call(t, core.Request{Op: "list"}).Queue.Jobs {
			if j.ID == id && j.State == core.Queued && j.Done == 0 {
				return
			}
		}
		t.Fatal("playlist limit violated")
	}
	assertQueued(ids[1])
	res := confirmRemoval(t, []string{doneID, ids[0]}, true)
	if res.Counts().Applied != 2 {
		t.Fatalf("delete %+v", res.Results)
	}
	for _, path := range []string{done.Path, partial.Stage()} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("still present %s %v", path, err)
		}
	}
	kept := waitJob(t, ids[1], core.Active, true)
	assertQueued(ids[2])
	res = confirmRemoval(t, ids[1:2], false)
	if res.Counts().Applied != 1 || !strings.Contains(res.Results[0].Reason, kept.Stage()) {
		t.Fatalf("record removal %+v", res.Results)
	}
	for _, path := range []string{kept.Payload(), kept.Payload() + ".aria2"} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal("checkpoint lost", err)
		}
	}
	other := waitJob(t, ids[2], core.Completed, false)
	if got, err := os.ReadFile(other.Path); err != nil || !bytes.Equal(got, data) {
		t.Fatal("unselected download damaged", err)
	}
}

func TestRepairAndReplace(t *testing.T) {
	isolated(t)()
	data := bytes.Repeat([]byte("contents"), 4<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"first"`)
		if r.URL.Path == "/wrong" {
			w.Header().Set("ETag", `"wrong"`)
		}
		http.ServeContent(slow{w}, r, "payload", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	ids := call(t, core.Request{Op: "add", URLs: []string{srv.URL + "/initial"}}).IDs
	id := ids[0]
	waitJob(t, id, core.Active, true)
	call(t, core.Request{Op: "pause", IDs: ids})
	paused := waitJob(t, id, core.Paused, true)
	if err := os.Truncate(paused.Payload()+".aria2", 8); err != nil {
		t.Fatal(err)
	}
	call(t, core.Request{Op: "repair", IDs: ids})
	call(t, core.Request{Op: "replace", IDs: ids, URLs: []string{srv.URL + "/wrong"}})
	call(t, core.Request{Op: "resume", AllowVerification: true, IDs: ids})
	failed := waitJob(t, id, core.Failed, false)
	if failed.URL != paused.URL || failed.Done == 0 {
		t.Fatal("lost original on mismatched replacement")
	}
	call(t, core.Request{Op: "replace", IDs: ids, URLs: []string{srv.URL + "/new"}})
	call(t, core.Request{Op: "retry", AllowVerification: true, IDs: ids})
	done := waitJob(t, id, core.Completed, false)
	got, err := os.ReadFile(done.Path)
	if err != nil || !bytes.Equal(got, data) || done.Check.Bytes == 0 || done.URL != srv.URL+"/new" {
		t.Fatalf("bad repair or replacement: %v %+v", err, done.Check)
	}
}

func TestPauseDuringVerification(t *testing.T) {
	isolated(t)()
	data := bytes.Repeat([]byte("abcdefgh"), 4<<20)
	var verifying atomic.Bool
	entered, stopped := make(chan struct{}, 1), make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if verifying.Load() && r.Method == "GET" {
			select {
			case entered <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
			}
			select {
			case stopped <- struct{}{}:
			default:
			}
			return
		}
		http.ServeContent(slow{w}, r, "payload", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	ids := call(t, core.Request{Op: "add", URLs: []string{srv.URL + "/payload"}}).IDs
	waitJob(t, ids[0], core.Active, true)
	call(t, core.Request{Op: "pause", IDs: ids})
	before := waitJob(t, ids[0], core.Paused, true)
	verifying.Store(true)
	call(t, core.Request{Op: "resume", AllowVerification: true, IDs: ids})
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no verification")
	}
	call(t, core.Request{Op: "pause", IDs: ids})
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("verification continued")
	}
	after := waitJob(t, ids[0], core.Paused, true)
	if after.Done != before.Done || !after.Manual {
		t.Fatal("checkpoint changed during check")
	}
	verifying.Store(false)
	call(t, core.Request{Op: "resume", AllowVerification: true, IDs: ids})
	done := waitJob(t, ids[0], core.Completed, false)
	file, err := os.ReadFile(done.Path)
	if err != nil || sha256.Sum256(file) != sha256.Sum256(data) {
		t.Fatal("bad resumed hash", err)
	}
}

// Together with TestTransfer, TestSmall, TestHTTPFailures, TestNativeResume
// and TestResumeValidation this covers the fourteen appendix regressions.
func TestTinyAndExistingDestination(t *testing.T) {
	isolated(t)()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "eight", time.Time{}, strings.NewReader("12345678"))
	}))
	defer srv.Close()
	path := filepath.Join(os.Getenv("HAUL_TEST_OUT"), "eight")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	id := call(t, core.Request{Op: "add", URLs: []string{srv.URL + "/eight"}}).IDs[0]
	j := waitJob(t, id, core.Completed, false)
	for file, want := range map[string]string{path: "original", j.Path: "12345678"} {
		b, err := os.ReadFile(file)
		if j.Path == path || j.Done != 8 || err != nil || string(b) != want {
			t.Fatal("incorrect tiny file or overwrite", file, err)
		}
	}
}

func TestAuthenticatedTransfer(t *testing.T) {
	start := isolated(t)
	data := bytes.Repeat([]byte("private"), 1<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			w.WriteHeader(401)
			return
		}
		http.ServeContent(w, r, "test", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	t.Setenv("HAUL_TEST_AUTH", "Bearer fixture")
	if err := os.MkdirAll(core.Dir("CONFIG"), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf("[network]\norigin=%q\n[network.header_env]\nAuthorization='HAUL_TEST_AUTH'\n", srv.URL)
	if err := os.WriteFile(core.ConfigFile(), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	start()
	id := call(t, core.Request{Op: "add", URLs: []string{srv.URL + "/file"}, Mirrors: []string{srv.URL + "/backup"}, Checksum: fmt.Sprintf("%x", sha256.Sum256(data))}).IDs[0]
	done := waitJob(t, id, core.Completed, false)
	got, err := os.ReadFile(done.Path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("authenticated download differs", err)
	}
}

func TestThrottleAndLiveLimit(t *testing.T) {
	isolated(t)()
	var attempts atomic.Int32
	data := bytes.Repeat([]byte("test"), 1<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "HEAD" && attempts.Add(1) == 1 {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(429)
			return
		}
		http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	call(t, core.Request{Op: "limit", SpeedLimit: 1 << 20})
	before := time.Now()
	id := call(t, core.Request{Op: "add", URLs: []string{srv.URL + "/limited"}, SpeedLimit: 4 << 20}).IDs[0]
	retrying := waitJob(t, id, core.Retrying, false)
	if retrying.RetryAt.Before(before.Add(3 * time.Second)) {
		t.Fatal("ignored Retry-After")
	}
	call(t, core.Request{Op: "limit", SpeedLimit: 0})
	done := waitJob(t, id, core.Completed, false)
	got, err := os.ReadFile(done.Path)
	if err != nil || !bytes.Equal(got, data) || done.Retries != 1 {
		t.Fatal("throttle recovery", err)
	}
}

func TestServiceStopCheckpoint(t *testing.T) {
	start := isolated(t)
	data := bytes.Repeat([]byte("checkpoint fixture"), 2<<20)
	var sent atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"original"`)
		http.ServeContent(measuredWriter{slow{w}, &sent}, r, "file", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	proc := start()
	id := call(t, core.Request{Op: "add", URLs: []string{srv.URL + "/file"}}).IDs[0]
	j := waitJob(t, id, core.Active, true)
	deadline := time.Now().Add(12 * time.Second)
	for j.Done < 8<<20 {
		if time.Now().After(deadline) {
			t.Fatal("no progress")
		}
		time.Sleep(50 * time.Millisecond)
		j = waitJob(t, id, core.Active, true)
	}
	if err := proc.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := proc.Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(j.Payload() + ".aria2"); err != nil {
		t.Fatal(err)
	}
	before := sent.Load()
	start()
	result := waitJob(t, id, core.Completed, false)
	got, err := os.ReadFile(result.Path)
	if err != nil || !bytes.Equal(data, got) || sent.Load()-before > int64(len(data))-j.Done+(2<<20) {
		t.Fatal("restart lost bytes or repeated full download", err, sent.Load()-before, j.Done)
	}
}

func TestPlaylistBandwidth(t *testing.T) {
	start := isolated(t)
	data := bytes.Repeat([]byte("limits!!"), 5<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"series"`)
		http.ServeContent(slow{w}, r, "file", time.Time{}, bytes.NewReader(data))
	}))
	t.Cleanup(srv.Close)
	proc := start()
	const mb = 1 << 20
	call(t, core.Request{Op: "playlist-create", Playlist: "series", Parallel: 2})
	cap := func(rate int64) { call(t, core.Request{Op: "limit-playlist", Playlist: "series", SpeedLimit: rate}) }
	cap(mb)
	call(t, core.Request{Op: "limit-save", SpeedLimit: mb})

	ids := call(t, core.Request{Op: "add", Playlist: "series", URLs: []string{srv.URL + "/a", srv.URL + "/b"}, MaxConnections: 1}).IDs
	for _, id := range ids {
		waitJob(t, id, core.Active, true)
	}
	snapshot := func() *core.Queue { return call(t, core.Request{Op: "list"}).Queue }
	measure := func(seconds time.Duration) (float64, float64) {
		before := snapshot()
		now := time.Now()
		time.Sleep(seconds * time.Second)
		after := snapshot()
		elapsed := time.Since(now).Seconds()
		delta := func(i int) float64 { return float64(after.Jobs[i].Done-before.Jobs[i].Done) / mb / elapsed }
		t.Logf("MiB/s %.2f %.2f", delta(0), delta(1))
		return delta(0), delta(1)
	}
	if a, b := measure(6); a+b < 0.45 || a+b > 1.55 {
		t.Fatal("expected global ceiling")
	}
	call(t, core.Request{Op: "limit"})
	if a, b := measure(11); a < 0.6 || b < 0.6 || a > 1.45 || b > 1.45 || a+b < 1.45 {
		t.Fatal("expected independent ceilings")
	}
	file := func(rate int64) { call(t, core.Request{Op: "limit-file", IDs: ids[:1], SpeedLimit: rate}) }
	file(mb / 2)
	// Let aria2 age out pre-edit traffic before measuring the lower rate.
	call(t, core.Request{Op: "pause", IDs: ids[1:]})
	waitJob(t, ids[1], core.Paused, false)
	cap(2 * mb)
	time.Sleep(10 * time.Second)
	if a, b := measure(11); a < 0.15 || a > 0.85 || b != 0 {
		t.Fatal("expected individual ceiling and paused peer")
	}
	file(0)
	if err := proc.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := proc.Wait(); err != nil {
		t.Fatal(err)
	}
	start()
	q := snapshot()
	if q.Bandwidth.Global != mb || q.Bandwidth.Temporary || q.List("series").SpeedLimit != 2*mb || q.Jobs[0].SpeedLimit != 0 || !q.Jobs[1].Manual {
		t.Fatal("restart changed limits or manual pause")
	}
	call(t, core.Request{Op: "limit-config"})
	cap(0)
	call(t, core.Request{Op: "resume", IDs: ids[1:]})
	for _, id := range ids {
		j := waitJob(t, id, core.Completed, false)
		got, err := os.ReadFile(j.Path)
		if err != nil || sha256.Sum256(got) != sha256.Sum256(data) {
			t.Fatal("corrupt download", err)
		}
	}
}
