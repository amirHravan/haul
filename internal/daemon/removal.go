package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"haul/internal/core"
)

type removalTarget struct {
	job    core.Job
	writer *flight
	files  core.Ownership
}

type removalPlan struct {
	preview core.RemovalPreview
	ids     []string
	expires time.Time
	targets map[string]removalTarget
}

type removalBatch struct {
	plan     *removalPlan
	reply    chan []byte
	results  []core.ActionResult
	deadline time.Time
}

func (m *manager) held(id string) bool {
	if m.removing == nil {
		return false
	}
	_, ok := m.removing.plan.targets[id]
	return ok
}

func (m *manager) previewRemoval(r core.Request) core.Response {
	indexes := make(map[string]int, len(m.q.Jobs))
	for i, j := range m.q.Jobs {
		indexes[j.ID] = i
	}
	r.Batch = true
	results, err := resolveJobs(r, indexes)
	if err != nil {
		return core.Response{Error: err.Error()}
	}
	now := time.Now()
	if m.previews == nil {
		m.previews = make(map[string]*removalPlan)
	}
	var oldest string
	for k, p := range m.previews {
		if now.After(p.expires) {
			delete(m.previews, k)
			continue
		}
		if oldest == "" || p.expires.Before(m.previews[oldest].expires) {
			oldest = k
		}
	}
	if len(m.previews) >= 16 {
		delete(m.previews, oldest)
	}
	p := &removalPlan{ids: r.IDs, expires: now.Add(5 * time.Minute), targets: map[string]removalTarget{}}
	p.preview.Delete = r.Delete
	for _, result := range results {
		item := core.RemovalItem{ID: result.ID, Reason: result.Reason}
		if result.Status == "" {
			j := m.q.Jobs[indexes[result.ID]]
			item.Path, item.State, item.Done, item.Total = j.Path, j.State, j.Done, j.Total
			if j.State != core.Completed {
				item.Stage = j.Stage()
			}
			t := removalTarget{job: *j, writer: m.running[j.ID]}
			switch {
			case m.held(j.ID) || j.Removal != "" || j.State == core.Publishing:
				item.Reason = "job is busy"
			case j.State == core.Active && t.writer == nil || t.writer != nil && (t.writer.gid == "" || t.writer.stopping):
				item.Reason = "wait for verification or checkpoint"
			case r.Delete:
				files, err := ownedFiles(j, t.writer != nil)
				if err != nil {
					item.Reason = err.Error()
				} else {
					t.files = files
				}
			}
			if item.Reason == "" {
				p.targets[j.ID] = t
			}
		}
		p.preview.Items = append(p.preview.Items, item)
	}
	if len(p.targets) > 0 {
		p.preview.Key = core.ID() + core.ID()
		m.previews[p.preview.Key] = p
	}
	return core.Response{Preview: &p.preview}
}

func (t removalTarget) unchanged(j *core.Job) bool {
	return j != nil && j.Path == t.job.Path && j.Created == t.job.Created && j.URL == t.job.URL &&
		j.Playlist == t.job.Playlist && j.Schedule == t.job.Schedule && j.Manual == t.job.Manual &&
		j.Source == t.job.Source && j.Checksum == t.job.Checksum && j.Removal == "" &&
		(t.job.Total == 0 || j.Total == t.job.Total) && (t.writer != nil || j.Done == t.job.Done && j.Total == t.job.Total)
}

func (m *manager) beginRemoval(c request) {
	r := c.msg
	p := m.previews[r.Confirmation]
	if p == nil || time.Now().After(p.expires) || p.preview.Delete != r.Delete || !slices.Equal(p.ids, r.IDs) ||
		(r.Delete && len(p.preview.Items) > 1 && !r.DeleteMany) {
		c.reply <- encode(core.Response{Error: "preview and explicitly confirm this selection again"})
		return
	}
	if m.removing != nil {
		c.reply <- encode(core.Response{Error: "another removal is in progress"})
		return
	}
	delete(m.previews, r.Confirmation)
	b := &removalBatch{plan: p, reply: c.reply, deadline: time.Now().Add(12 * time.Second)}
	jobs := map[string]*core.Job{}
	for _, j := range m.q.Jobs {
		jobs[j.ID] = j
	}
	for _, item := range p.preview.Items {
		t, ok := p.targets[item.ID]
		j := jobs[item.ID]
		out := core.ActionResult{ID: item.ID}
		switch {
		case !ok:
			out.Status, out.Reason = core.Skipped, item.Reason
			if item.Path == "" {
				out.Status = core.Failed
			}
		case !t.unchanged(j) || j.State != t.job.State || m.running[item.ID] != t.writer || t.writer != nil && t.writer.stopping:
			out.Status, out.Reason = core.Skipped, "job changed since preview"
		case r.Delete:
			files, err := ownedFiles(j, t.writer != nil)
			if err != nil || !t.matches(files) {
				out.Status, out.Reason = core.Skipped, "files changed since preview"
			}
		}
		if out.Status != "" {
			delete(p.targets, item.ID)
		}
		b.results = append(b.results, out)
	}
	m.removing = b
}

func (t removalTarget) matches(files core.Ownership) bool {
	if t.writer == nil {
		return t.files == files
	}
	return stageMatches(t.files, files, true)
}

// Poll and dispatch continue normally for other jobs. A held writer must
// report a paused GID, even when the user confirms during the last piece.
func (m *manager) advanceRemoval(now time.Time) error {
	b := m.removing
	if b == nil {
		return nil
	}
	for id := range b.plan.targets {
		if m.running[id] != nil && now.Before(b.deadline) {
			return nil
		}
	}
	jobs := map[string]*core.Job{}
	for _, j := range m.q.Jobs {
		jobs[j.ID] = j
	}
	intents := map[string]bool{}
	dirty := map[string]bool{}
	removed := map[string]bool{}
	for i := range b.results {
		out := &b.results[i]
		if out.Status != "" {
			continue
		}
		j, t := jobs[out.ID], b.plan.targets[out.ID]
		switch {
		case m.running[out.ID] != nil:
			out.Status, out.Reason = core.Failed, "checkpoint timed out"
			continue
		case !t.unchanged(j) || t.writer != nil && (j.Terminal() || m.parked[out.ID] != t.writer.gid) || t.writer == nil && j.State != t.job.State:
			out.Status, out.Reason = core.Skipped, "job changed or finished"
			continue
		}
		// Keep a checkpointed writer paused if detachment or deletion fails.
		if t.writer != nil {
			j.State, j.Manual = core.Paused, true
			dirty[j.ID] = true
		}
		if err := m.release(j.ID); err != nil {
			out.Status, out.Reason = core.Failed, "could not detach transfer"
			continue
		}
		if b.plan.preview.Delete {
			files, err := ownedFiles(j, false)
			if err != nil || !t.matches(files) {
				out.Status, out.Reason = core.Skipped, "files changed during checkpoint"
				continue
			}
			if files.Stage.Inode != 0 || files.Published.Inode != 0 {
				j.Removal = filepath.Join(filepath.Dir(j.Path), ".haul-delete-"+core.ID())
				intents[j.ID] = true
			}
		}
	}
	// Persist every intent in one transaction before the first rename.
	// A subsequent failure must leave recovery evidence in the database.
	if len(intents) > 0 {
		if err := m.store.save(m.q, intents, false); err != nil {
			return err
		}
	}
	for i := range b.results {
		out := &b.results[i]
		if out.Status != "" {
			continue
		}
		j := jobs[out.ID]
		if b.plan.preview.Delete {
			if j.Removal != "" {
				if err := deleteFiles(j); err != nil {
					out.Status, out.Reason = core.Failed, err.Error()
					holdInterrupted(j)
					dirty[j.ID] = true
					continue
				}
			}
			out.Reason = "record and owned data deleted"
		} else {
			out.Reason = "record removed, data kept at " + j.Path
			if j.State != core.Completed {
				out.Reason = "record removed, partial data kept in " + j.Stage()
			}
		}
		out.Status = core.Applied
		removed[j.ID], dirty[j.ID] = true, true
	}
	if len(dirty) > 0 {
		m.q.Jobs = slices.DeleteFunc(m.q.Jobs, func(j *core.Job) bool { return removed[j.ID] })
		if err := m.store.save(m.q, dirty, true); err != nil {
			return err
		}
		m.broadcast(core.Response{Queue: &m.q})
	}
	b.reply <- encode(core.Response{Results: b.results})
	m.removing = nil
	return nil
}

func holdInterrupted(j *core.Job) {
	j.Problem = "Deletion interrupted. Review retained files before retrying."
	if !j.Terminal() {
		j.State, j.Manual = core.Paused, true
	}
	if _, err := os.Lstat(j.Removal); os.IsNotExist(err) {
		j.Removal = ""
	} else {
		j.Problem = "Deletion interrupted. Retained data at " + j.Removal
	}
}

// Never replay an unlink by pathname on startup. Complete the database
// change only when both names are absent. Otherwise preserve the record.
func (m *manager) recoverRemovals() error {
	dirty, removed := map[string]bool{}, map[string]bool{}
	for _, j := range m.q.Jobs {
		if j.Removal == "" {
			continue
		}
		if filepath.Dir(j.Removal) != filepath.Dir(j.Path) || !strings.HasPrefix(filepath.Base(j.Removal), ".haul-delete-") {
			return errors.New("invalid persisted removal path")
		}
		_, srcErr := os.Lstat(removalSource(j))
		_, trashErr := os.Lstat(j.Removal)
		if os.IsNotExist(srcErr) && os.IsNotExist(trashErr) {
			removed[j.ID] = true
		} else {
			holdInterrupted(j)
		}
		dirty[j.ID] = true
	}
	if len(dirty) == 0 {
		return nil
	}
	m.q.Jobs = slices.DeleteFunc(m.q.Jobs, func(j *core.Job) bool { return removed[j.ID] })
	return m.store.save(m.q, dirty, true)
}
