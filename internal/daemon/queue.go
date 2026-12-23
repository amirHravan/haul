package daemon

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"haul/internal/core"
)

func rememberFile(j *core.Job, f os.FileInfo) {
	st := f.Sys().(*syscall.Stat_t)
	j.Device = uint64(st.Dev)
	j.Inode = st.Ino
}
func desired(j *core.Job, p *core.Playlist, now time.Time) string {
	if j.Manual || p != nil && p.Paused {
		return core.Paused
	}
	if !j.Schedule.Allows(now) || p != nil && !p.Schedule.Allows(now) {
		return core.Scheduled
	}
	if j.RetryAt.After(now) {
		return core.Retrying
	}
	return core.Queued
}

func (m *manager) add(r core.Request, dirty map[string]bool) ([]string, error) {
	if sig := r.Signature; sig != nil {
		if _, err := hex.DecodeString(sig.Signer); err != nil || (len(sig.Signer) != 40 && len(sig.Signer) != 64) || len(sig.Data) == 0 || len(sig.Data) > 65536 || len(r.URLs) != 1 {
			return nil, errors.New("supply one URL, a signature and a full signing fingerprint")
		}
	}
	if len(r.MediaTitles) > 0 && len(r.MediaTitles) != len(r.URLs) {
		return nil, errors.New("media titles must match pages")
	}
	if r.Media != nil {
		if err := r.Media.Validate(); err != nil {
			return nil, err
		}
		if r.Checksum != "" || r.Signature != nil || len(r.Mirrors) > 0 || r.MaxConnections != 0 || r.SpeedLimit != 0 {
			return nil, errors.New("unsupported media options")
		}
		r.MaxConnections = 1
	}
	if !validRate(r.SpeedLimit) {
		return nil, errors.New("invalid speed")
	}
	if r.MaxConnections < 0 || r.MaxConnections > 16 {
		return nil, errors.New("connections must be 1 to 16")
	}
	if len(r.URLs) == 0 {
		return nil, errors.New("no URLs supplied")
	}
	if len(r.Mirrors) > 0 {
		if r.Checksum == "" {
			return nil, errors.New("mirrors require a SHA-256 checksum")
		}
		for _, raw := range r.Mirrors {
			if _, err := core.Filename(raw); err != nil {
				return nil, err
			}
		}
	}
	if r.Checksum != "" {
		if _, e := hex.DecodeString(r.Checksum); e != nil || len(r.Checksum) != 64 || len(r.URLs) != 1 {
			return nil, errors.New("supply one SHA-256 for one URL")
		}
	}
	p := m.q.List(r.Playlist)
	if r.Playlist != "" && p == nil {
		return nil, errors.New("unknown playlist")
	}
	if p != nil && p.SpeedLimit > 0 && r.Media != nil {
		return nil, errors.New("media cannot use playlist speed limits")
	}
	dir := r.Directory
	if dir == "" && p != nil {
		dir = p.Directory
	}
	if dir == "" {
		dir = m.cfg.Downloads.Directory
	}
	if !filepath.IsAbs(dir) {
		return nil, errors.New("destination must be absolute")
	}
	paths, urls := map[string]bool{}, map[string]bool{}
	for _, j := range m.q.Jobs {
		paths[j.Path] = true
		if !j.Terminal() {
			urls[j.URL] = true
		}
	}
	nextSuffix := map[string]int{}
	batch := ""
	if len(r.URLs) > 1 {
		batch = core.ID()
	}
	var jobs []*core.Job
	var ids []string
	for i, raw := range r.URLs {
		name, e := core.Filename(raw)
		if e != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, e)
		}
		if r.Media != nil {
			if r.Media.Zen && !core.YouTube(raw) {
				return nil, errors.New("Zen requires HTTPS YouTube pages")
			}
			if core.YouTubePlaylist(raw) {
				return nil, errors.New("expand YouTube playlists with --media-playlist")
			}
			name = strings.TrimSuffix(name, "."+r.Media.Extension())
			if len(r.MediaTitles) > 0 {
				title := strings.TrimSpace(strings.ReplaceAll(core.Clean(r.MediaTitles[i]), "/", "-"))
				if title != "" && !strings.ContainsAny(title, "?@") && !strings.Contains(title, ":--") {
					name = title
				}
				name = fmt.Sprintf("%02d - %s", i+1, name)
			}
			name = string([]rune(name)[:min(50, len([]rune(name)))]) + "." + r.Media.Extension()
		}
		if urls[raw] {
			return nil, fmt.Errorf("line %d: duplicate URL", i+1)
		}
		urls[raw] = true
		path := filepath.Join(dir, name)
		for n := max(1, nextSuffix[name]); ; n++ {
			_, err := os.Lstat(path)
			if !paths[path] && os.IsNotExist(err) {
				nextSuffix[name] = n
				break
			}
			if err != nil && !os.IsNotExist(err) {
				return nil, err
			}
			ext := filepath.Ext(name)
			path = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), n, ext))
		}
		paths[path] = true
		j := &core.Job{Media: r.Media, Signature: r.Signature, BatchID: batch, SpeedLimit: r.SpeedLimit, Mirrors: r.Mirrors, MaxConnections: r.MaxConnections, ID: core.ID(), URL: raw, Path: path, Playlist: r.Playlist, Schedule: r.Schedule, Checksum: r.Checksum, Created: time.Now()}
		j.State = desired(j, p, time.Now())
		jobs = append(jobs, j)
		ids = append(ids, j.ID)
		dirty[j.ID] = true
	}
	m.q.Jobs = append(m.q.Jobs, jobs...)
	return ids, nil
}
func (m *manager) edit(r core.Request, dirty map[string]bool, res *core.Response) error {
	if r.Directory != "" && !filepath.IsAbs(r.Directory) {
		return errors.New("use an absolute directory")
	}
	if r.Schedule.Window != "" || r.Schedule.Days != "" {
		s, e := core.ParseSchedule(r.Schedule.String())
		if e != nil {
			return e
		}
		r.Schedule = s
	}
	if r.Op == "add" {
		ids, err := m.add(r, dirty)
		res.IDs = ids
		return err
	}
	if strings.HasPrefix(r.Op, "playlist-") {
		p := m.q.List(r.Playlist)
		if r.Op == "playlist-create" {
			if p != nil || r.Playlist == "" || r.Playlist != core.Clean(r.Playlist) {
				return errors.New("invalid or duplicate playlist name")
			}
			p = &core.Playlist{Name: r.Playlist, Parallel: m.cfg.Playlists.Parallel}
			m.q.Lists = append(m.q.Lists, p)
		} else if p == nil {
			return errors.New("unknown playlist")
		}
		switch r.Op {
		case "playlist-create", "playlist-set":
			if r.Parallel < 0 {
				return errors.New("parallel must be positive")
			}
			if r.Parallel > 0 {
				p.Parallel = r.Parallel
			}
			if r.Directory != "" {
				p.Directory = r.Directory
			}
		case "playlist-pause":
			p.Paused = true
		case "playlist-resume":
			p.Paused = false
		case "playlist-schedule":
			p.Schedule = r.Schedule
		case "playlist-retry":
			for i, j := range m.q.Jobs {
				if j.Playlist == p.Name && !m.held(j.ID) && j.Removal == "" && j.ActionBlock("retry") == "" {
					v := *j
					retry(&v)
					m.q.Jobs[i] = &v
					dirty[j.ID] = true
				}
			}
		default:
			return errors.New("unknown playlist command")
		}
		return nil
	}
	return m.editJobs(r, dirty, res)
}

// Resolve against one queue snapshot before any engine or filesystem operation.
// Exact IDs win over prefixes. Keep first occurrence order for reporting.
func resolveJobs(r core.Request, indexes map[string]int) ([]core.ActionResult, error) {
	if len(r.IDs) == 0 {
		return nil, errors.New("select a download")
	}
	var out []core.ActionResult
	seen := make(map[string]bool)
	for pos, raw := range r.IDs {
		if seen[raw] {
			continue
		}
		id := raw
		_, found := indexes[raw]
		if !found && !r.ExactIDs && raw != "" {
			for candidate := range indexes {
				if strings.HasPrefix(candidate, raw) {
					if found {
						return nil, errors.New("ambiguous ID")
					}
					id, found = candidate, true
				}
			}
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		result := core.ActionResult{ID: id}
		if !found {
			if !r.Batch {
				return nil, errors.New("unknown download")
			}
			// Never reflect pasted URLs or credentials as download IDs.
			if raw == "" || len(raw) > 16 || strings.Trim(raw, "0123456789abcdefABCDEF") != "" {
				result.ID = fmt.Sprintf("argument %d", pos+1)
			}
			result.Status, result.Reason = core.Failed, "unknown download"
		}
		out = append(out, result)
	}
	return out, nil
}

func (m *manager) editJobs(r core.Request, dirty map[string]bool, res *core.Response) error {
	indexes := make(map[string]int, len(m.q.Jobs))
	for i, j := range m.q.Jobs {
		indexes[j.ID] = i
	}
	results, err := resolveJobs(r, indexes)
	if err != nil {
		return err
	}
	switch r.Op {
	case "replace", "repair", "restart", "up", "down", "remove":
		if r.Delete {
			return errors.New("preview and confirm deletion first")
		}
		if len(results) > 1 && r.Op != "remove" {
			return errors.New("select one download at a time")
		}
	case "pause", "resume", "retry", "cancel", "schedule":
	default:
		return errors.New("unknown command")
	}
	// Legacy requests must pass validation as a whole before we detach any GID.
	for i := range results {
		out := &results[i]
		if out.Status != "" {
			continue
		}
		j := m.q.Jobs[indexes[out.ID]]
		if reason := m.blocked(r, j); reason != "" {
			if !r.Batch {
				return errors.New(reason)
			}
			out.Status, out.Reason = core.Skipped, reason
		}
	}
	for i := range results {
		out := &results[i]
		if out.Status != "" {
			continue
		}
		idx := indexes[out.ID]
		copyJob := *m.q.Jobs[idx]
		m.q.Jobs[idx] = &copyJob
		if err := m.applyJob(r, idx); err != nil {
			if !r.Batch {
				return err
			}
			out.Status, out.Reason = core.Failed, err.Error()
			continue
		}
		j := &copyJob
		if m.running[j.ID] == nil {
			j.Phase, j.Hold = "", ""
		} else if r.Op == "pause" {
			j.Phase = "pausing"
		} else if r.Op == "cancel" {
			j.Phase = "stopping"
		}
		dirty[out.ID] = true
		out.Status, out.Reason = core.Applied, r.Op+" accepted"
	}
	if r.Op == "remove" {
		m.q.Jobs = slices.DeleteFunc(m.q.Jobs, func(j *core.Job) bool { return dirty[j.ID] })
	}
	if r.Batch {
		res.Results = results
	}
	return nil
}

func (m *manager) blocked(r core.Request, j *core.Job) string {
	if m.held(j.ID) || j.Removal != "" {
		return "removal in progress"
	}
	switch r.Op {
	case "replace", "repair":
		if j.Media != nil {
			return "media requires explicit restart"
		}
		if m.running[j.ID] != nil || (j.State != core.Failed && j.State != core.Paused && j.State != core.Cancelled) || j.Done == 0 {
			return "select a paused, failed or stopped partial download"
		}
		return ""
	case "up", "down", "schedule":
		return ""
	}
	if reason := j.ActionBlock(r.Op); reason != "" {
		return reason
	}
	if r.Quick && !j.QuickEligible(r.Op) {
		return "no longer eligible for quick action"
	}
	if r.Op == "remove" && j.State == core.Active {
		return "preview active removal first"
	}
	if m.running[j.ID] != nil && (j.State == core.Cancelled || r.Op == "remove" || r.Op == "restart" || r.Op == "retry") {
		return "wait for checkpoint before continuing"
	}
	return ""
}

func (m *manager) applyJob(r core.Request, i int) error {
	j := m.q.Jobs[i]
	if r.Op == "resume" || r.Op == "retry" || r.Op == "pause" || r.Op == "cancel" || r.Op == "restart" {
		j.AllowVerification = (r.Op == "resume" || r.Op == "retry") && r.AllowVerification
	}
	if r.Op == "restart" || r.Op == "cancel" || r.Op == "remove" {
		if err := m.release(j.ID); err != nil {
			return err
		}
	}
	switch r.Op {
	case "repair":
		return m.repair(j)
	case "replace":
		if len(r.URLs) != 1 {
			return errors.New("provide one replacement URL")
		}
		if _, err := core.Filename(r.URLs[0]); err != nil {
			return err
		}
		if err := m.release(j.ID); err != nil {
			return err
		}
		j.Candidate = r.URLs[0]
	case "pause", "resume":
		if j.State == core.Cancelled {
			j.State = core.Queued
		}
		j.Manual = r.Op == "pause"
	case "retry", "restart":
		if r.Op == "restart" {
			if err := cleanStage(j); err != nil {
				return err
			}
			j.Owned = nil
			j.Candidate, j.Recheck = "", false
			j.Done, j.Total, j.Pieces, j.Source = 0, 0, "", core.Source{}
		}
		retry(j)
	case "cancel":
		j.State, j.Speed = core.Cancelled, 0
	case "remove":
		return nil
	case "schedule":
		j.Schedule = r.Schedule
	case "up", "down":
		step := 1
		if r.Op == "up" {
			step = -1
		}
		for k := i + step; k >= 0 && k < len(m.q.Jobs); k += step {
			if m.q.Jobs[k].Playlist == j.Playlist {
				m.q.Jobs[i], m.q.Jobs[k] = m.q.Jobs[k], j
				break
			}
		}
	}
	if m.running[j.ID] == nil && !j.Terminal() {
		j.State = desired(j, m.q.List(j.Playlist), time.Now())
	}
	return nil
}

func retry(j *core.Job) {
	j.State = core.Queued
	j.Retries = 0
	j.RetryAt = time.Time{}
	j.Manual = false
	j.Problem = ""
}

func (m *manager) command(r core.Request) core.Response {
	if r.Op == "add-zen" {
		if r.Media == nil || !r.Media.Zen {
			return core.Response{Error: "Zen options required"}
		}
		r.Op = "add-media"
	}
	if r.Op == "add-media" {
		if r.Media == nil {
			return core.Response{Error: "media options required"}
		}
		r.Op = "add"
	}
	if r.Op == "add-signed" {
		if r.Signature == nil {
			return core.Response{Error: "signature required"}
		}
		r.Op = "add"
	}
	// Validate the entire selection before committing a queue mutation.
	original := m.q
	m.q.Jobs = slices.Clone(original.Jobs)
	structure := strings.HasPrefix(r.Op, "playlist-") || r.Op == "up" || r.Op == "down" || r.Op == "remove"
	if strings.HasPrefix(r.Op, "playlist-") {
		m.q.Lists = slices.Clone(original.Lists)
		for i, p := range original.Lists {
			if p.Name == r.Playlist {
				v := *p
				m.q.Lists[i] = &v
			}
		}
	}
	dirty := map[string]bool{}
	var res core.Response
	e := m.edit(r, dirty, &res)
	if e == nil && len(res.Results) > 0 && len(dirty) == 0 {
		m.q = original
		return res
	}
	update := core.Response{Queue: &m.q}
	if e == nil {
		if !structure && r.Op != "add" && len(m.clients) > 0 {
			update.Queue = nil
			for _, j := range m.q.Jobs {
				if dirty[j.ID] {
					update.Changes = append(update.Changes, j)
				}
			}
		}
		e = m.store.save(m.q, dirty, structure)
	}
	if e != nil {
		m.q = original
		if len(res.Results) > 0 {
			for i := range res.Results {
				if item := &res.Results[i]; item.Status == core.Applied {
					item.Status, item.Reason = core.Failed, "could not save queue change"
				}
			}
			return res
		}
		return core.Response{Error: e.Error()}
	}
	m.broadcast(update)
	return res
}
