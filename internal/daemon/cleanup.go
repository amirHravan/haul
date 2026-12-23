package daemon

import (
	"errors"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"haul/internal/core"
)

// A workspace is flat. Unknown contents invalidate the whole directory.
// Never traverse links or count a shared inode as reclaimable.
var streamName = regexp.MustCompile(`^media(\.f[A-Za-z0-9_-]+)?\.(mp4|webm|mkv|m4a|opus|mp3|flac|ogg|aac|mov|ts)(\.part(-Frag[0-9]+)?|\.ytdl)?$`)
var tempSuffix = regexp.MustCompile(`^[0-9]{1,10}$`)

func inspectMedia(path string) (core.MediaWorkspace, error) {
	w := core.MediaWorkspace{Name: filepath.Base(path), Files: map[string]core.FileStamp{}}
	d, err := os.Lstat(path)
	if err != nil || !d.IsDir() || d.Mode().Perm() != 0700 || d.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return w, errOwnership
	}
	w.Directory = stamp(d)
	entries, err := os.ReadDir(path)
	if err != nil {
		return w, err
	}
	for _, entry := range entries {
		if !streamName.MatchString(entry.Name()) {
			return w, errOwnership
		}
		f, err := entry.Info()
		if err != nil || !f.Mode().IsRegular() {
			return w, errOwnership
		}
		st := f.Sys().(*syscall.Stat_t)
		if st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || uint64(st.Dev) != w.Directory.Device {
			return w, errOwnership
		}
		w.Files[entry.Name()] = stamp(f)
	}
	return w, nil
}

func removeEmptyMedia(path string, want core.FileStamp) error {
	d, err := os.Lstat(path)
	if err != nil || !d.IsDir() || !sameObject(stamp(d), want) {
		return errOwnership
	}
	return unix.Rmdir(path)
}

func workspaceName(id, name string) bool {
	prefix := ".haul-media-" + id + "-"
	return filepath.Base(name) == name && strings.HasPrefix(name, prefix) && tempSuffix.MatchString(strings.TrimPrefix(name, prefix))
}

func matchesMedia(path string, w core.MediaWorkspace) bool {
	got, err := inspectMedia(path)
	return err == nil && got.Directory == w.Directory && maps.Equal(got.Files, w.Files)
}

func removeMedia(j *core.Job, w core.MediaWorkspace) error {
	if !workspaceName(j.ID, w.Name) {
		return errOwnership
	}
	dir := filepath.Dir(j.Path)
	path := filepath.Join(dir, w.Name)
	if !matchesMedia(path, w) {
		return errOwnership
	}
	if _, err := ownedFiles(j, false); err != nil {
		return err
	}
	// Pin the directory and recheck each file relative to that handle.
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	d, err := root.Stat(".")
	if err != nil || stamp(d) != w.Directory {
		return errOwnership
	}
	for name, want := range w.Files {
		f, err := root.Lstat(name)
		if err != nil || !f.Mode().IsRegular() || stamp(f) != want {
			return errOwnership
		}
		if err := root.Remove(name); err != nil {
			return err
		}
	}
	return removeEmptyMedia(path, w.Directory)
}

func (m *manager) canClean(j *core.Job) bool {
	return j.Media != nil && j.State == core.Completed && j.Removal == "" && !m.held(j.ID) && m.running[j.ID] == nil && j.Owned != nil && j.Owned.Published.Inode != 0
}

func (m *manager) cleanCompletedMedia(j *core.Job) {
	if !m.canClean(j) {
		return
	}
	for _, work := range j.MediaWork {
		if err := removeMedia(j, work); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Print("kept changed or unavailable media workspace for ", j.ID)
		}
	}
}

type cleanupTarget struct {
	id, path  string
	published core.FileStamp
	work      core.MediaWorkspace
}
type cleanupPlan struct {
	key     string
	expires time.Time
	targets []cleanupTarget
}

// Older attempts have no recorded stamps. Show only private, job-specific
// directories created during the job's lifetime, and require manual approval.
func (m *manager) previewCleanup() core.Response {
	p := &core.RemovalPreview{Cleanup: true}
	plan := &cleanupPlan{expires: time.Now().Add(5 * time.Minute)}
	dirs := map[string]map[string][]string{}
	for _, j := range m.q.Jobs {
		if !m.canClean(j) {
			continue
		}
		dir := filepath.Dir(j.Path)
		entries, ok := dirs[dir]
		if !ok {
			entries = make(map[string][]string)
			dirs[dir] = entries
			list, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, entry := range list {
				if !entry.IsDir() {
					continue
				}
				suffix, ok := strings.CutPrefix(entry.Name(), ".haul-media-")
				if !ok {
					continue
				}
				id, _, ok := strings.Cut(suffix, "-")
				if ok && workspaceName(id, entry.Name()) {
					entries[id] = append(entries[id], entry.Name())
				}
			}
		}
		// Linux filesystem timestamps may be rounded down to a clock tick.
		earliest := j.Created.Add(-time.Second).UnixNano()
		for _, name := range entries[j.ID] {
			path := filepath.Join(dir, name)
			w, err := inspectMedia(path)
			if err != nil || len(w.Files) == 0 || w.Directory.Changed < earliest || w.Directory.Changed > j.Owned.Published.Changed {
				continue
			}
			if _, err := ownedFiles(j, false); err != nil {
				continue
			}
			if i := slices.IndexFunc(j.MediaWork, func(v core.MediaWorkspace) bool { return v.Name == w.Name }); i >= 0 {
				old := j.MediaWork[i]
				if old.Directory != w.Directory || !maps.Equal(old.Files, w.Files) {
					continue
				}
			}
			valid := true
			for _, f := range w.Files {
				if f.Changed < earliest || f.Changed > j.Owned.Published.Changed {
					valid = false
				}
			}
			if !valid {
				continue
			}
			plan.targets = append(plan.targets, cleanupTarget{j.ID, j.Path, j.Owned.Published, w})
			for _, name := range slices.Sorted(maps.Keys(w.Files)) {
				p.Items = append(p.Items, core.RemovalItem{ID: j.ID, Path: filepath.Join(path, name), Done: w.Files[name].Size})
			}
		}
	}
	if len(p.Items) > 0 {
		plan.key = core.ID() + core.ID()
		p.Key = plan.key
	}
	m.cleanup = plan
	return core.Response{Preview: p}
}

func (m *manager) commitCleanup(key string) core.Response {
	plan := m.cleanup
	if key == "" || plan == nil || plan.key != key || time.Now().After(plan.expires) {
		return core.Response{Error: "preview media cleanup again"}
	}
	m.cleanup = nil
	jobs := map[string]*core.Job{}
	for _, j := range m.q.Jobs {
		jobs[j.ID] = j
	}
	var res core.Response
	for _, target := range plan.targets {
		j := jobs[target.id]
		result := core.ActionResult{ID: target.id, Status: core.Skipped, Reason: "job or files changed"}
		if j != nil && m.canClean(j) && j.Path == target.path && j.Owned.Published == target.published {
			if err := removeMedia(j, target.work); err == nil {
				result.Status, result.Reason = core.Applied, "temporary files removed"
			} else {
				result.Status, result.Reason = core.Failed, "cleanup incomplete, inspect temporary files"
			}
		}
		res.Results = append(res.Results, result)
	}
	return res
}
