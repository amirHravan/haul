package daemon

import (
	"errors"
	"strconv"

	"haul/internal/core"
	"haul/internal/engine"
)

func validRate(n int64) bool { return n == 0 || n >= 2 && n <= 1<<62 }

func (m *manager) bandwidth(r core.Request) error {
	if !validRate(r.SpeedLimit) {
		return errors.New("invalid speed limit")
	}
	switch r.Op {
	case "limit-file":
		if len(r.IDs) != 1 || r.Playlist != "" {
			return errors.New("select one download")
		}
		indexes := make(map[string]int, len(m.q.Jobs))
		for i, j := range m.q.Jobs {
			indexes[j.ID] = i
		}
		r.Batch = false
		targets, err := resolveJobs(r, indexes)
		if err != nil {
			return err
		}
		j := m.q.Jobs[indexes[targets[0].ID]]
		if m.held(j.ID) || j.Removal != "" {
			return errors.New("removal in progress")
		}
		return m.fileRates([]*core.Job{j}, m.q.List(j.Playlist), &j.SpeedLimit, r.SpeedLimit, false)
	case "limit-playlist":
		p := m.q.List(r.Playlist)
		if p == nil || len(r.IDs) != 0 {
			return errors.New("select one playlist")
		}
		var jobs []*core.Job
		for _, j := range m.q.Jobs {
			if j.Playlist == p.Name {
				jobs = append(jobs, j)
			}
		}
		return m.fileRates(jobs, p, &p.SpeedLimit, r.SpeedLimit, true)
	case "limit", "limit-save", "limit-config":
		if len(r.IDs) != 0 || r.Playlist != "" {
			return errors.New("unexpected global limit target")
		}
		return m.globalRate(r)
	}
	return errors.New("unknown bandwidth command")
}

// Only the queue loop can observe the tentative edit. Restore every touched
// GID on failure, including an RPC whose reply may have been lost.
func (m *manager) fileRates(jobs []*core.Job, p *core.Playlist, field *int64, rate int64, playlist bool) error {
	before := *field
	old := make([]int64, len(jobs))
	for i, j := range jobs {
		if j.Media != nil && rate > 0 && (!playlist || j.State != core.Completed) {
			return errors.New("media does not support file or playlist limits")
		}
		old[i] = j.Limit(p)
	}
	*field = rate
	undo := map[string]int64{}
	rollback := func(err error) error {
		*field = before
		for gid, prior := range undo {
			if e := m.eng.SetJobLimit(gid, prior); e != nil {
				m.resetRates = true
				err = errors.Join(err, errors.New("could not restore engine limit"))
			}
		}
		return err
	}
	for i, j := range jobs {
		next := j.Limit(p)
		if next == old[i] {
			continue
		}
		gid := m.parked[j.ID]
		if f := m.running[j.ID]; f != nil && f.gid != "" {
			gid = f.gid
		}
		if gid != "" {
			undo[gid] = old[i]
			if err := m.eng.SetJobLimit(gid, next); err != nil {
				// A rejected GID may already have finished. Only undo
				// successful calls and calls with an ambiguous outcome.
				if errors.Is(err, engine.ErrRejected) {
					delete(undo, gid)
				}
				return rollback(errors.New("cannot change file speed"))
			}
		}
	}
	dirty := map[string]bool{}
	if !playlist {
		dirty[jobs[0].ID] = true
	}
	if err := m.store.save(m.q, dirty, playlist); err != nil {
		return rollback(errors.New("cannot save speed limit"))
	}
	for _, j := range jobs {
		if f := m.running[j.ID]; f != nil && f.check != nil {
			f.check.JobBudget.Set(j.Limit(p))
		}
	}
	return nil
}

func (m *manager) globalRate(r core.Request) error {
	b := m.q.Bandwidth
	b.Temporary = r.Op == "limit"
	rate := r.SpeedLimit
	if r.Op == "limit-config" {
		rate = b.Configured
		b.Saved = nil
	}
	if r.Op == "limit-save" {
		b.Saved = &rate
	}
	if rate > 0 {
		for _, f := range m.running {
			if f.media {
				return errors.New("stop media before enabling a global limit")
			}
		}
	}
	set := func(n int64) error {
		if m.eng == nil {
			return nil
		}
		if m.budget != nil {
			n -= n / 2
		}
		return m.eng.SetLimit(strconv.FormatInt(n, 10))
	}
	err := set(rate)
	if errors.Is(err, engine.ErrRejected) {
		return errors.New("global speed change rejected")
	}
	if err == nil && !b.Temporary {
		if b.Saved == nil {
			_, err = m.store.db.Exec("DELETE FROM bandwidth")
		} else {
			_, err = m.store.db.Exec("INSERT OR REPLACE INTO bandwidth VALUES(1,?)", rate)
		}
	}
	if err != nil {
		if set(b.Global) != nil {
			m.resetRates = true
			return errors.New("could not restore global engine limit")
		}
		return errors.New("cannot apply global limit")
	}
	if m.budget != nil {
		m.budget.Set(rate / 2)
	}
	m.cfg.Downloads.Limit = strconv.FormatInt(rate, 10)
	b.Global = rate
	m.q.Bandwidth = b
	return nil
}
