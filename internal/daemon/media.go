package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"haul/internal/core"
	"haul/internal/media"
)

type mediaEvent struct {
	work   *core.MediaWorkspace
	id     string
	f      *flight
	sample *media.Progress
	owned  *core.Ownership
	err    error
}

func (m *manager) launchMedia(j *core.Job) error {
	if m.cfg.Downloads.Limit != "0" || j.Limit(m.q.List(j.Playlist)) != 0 {
		j.State, j.Problem = core.Failed, "Media requires unlimited rates. Clear the limit and restart."
		return nil
	}
	ctx, cancel := context.WithCancel(m.workerCtx)
	f := &flight{cancel: cancel, media: true}
	m.running[j.ID] = f
	j.State, j.Phase, j.Hold = core.Active, "extracting", ""
	if err := m.persist(j); err != nil {
		return err
	}
	m.workers.Add(1)
	go func(job core.Job) {
		defer m.workers.Done()
		send := func(event mediaEvent) {
			event.f, event.id = f, job.ID
			select {
			case m.mediaEvents <- event:
			case <-m.workerCtx.Done():
			}
		}
		owned, err := prepareStage(job)
		if err == nil && owned == nil {
			err = errOwnership
		}
		if err == nil {
			err = checkStorage(job, core.Source{})
		}
		var work *core.MediaWorkspace
		if err == nil {
			work, err = runMedia(ctx, job, func(p media.Progress) { send(mediaEvent{sample: &p}) })
		}
		send(mediaEvent{owned: owned, work: work, err: err})
	}(*j)
	return nil
}

// Capture the workspace after the tool exits, including on failure. A
// later restart can then verify the exact remnants before removing them.
func runMedia(ctx context.Context, job core.Job, report func(media.Progress)) (*core.MediaWorkspace, error) {
	dir, err := os.MkdirTemp(filepath.Dir(job.Path), ".haul-media-"+job.ID+"-")
	if err != nil {
		return nil, errors.New("cannot create media workspace")
	}
	initial, err := os.Lstat(dir)
	if err != nil || !initial.IsDir() {
		return nil, errOwnership
	}
	err = media.Download(ctx, job, dir, report)
	w, inspectErr := inspectMedia(dir)
	if inspectErr != nil || !sameObject(w.Directory, stamp(initial)) {
		return nil, err
	}
	if len(w.Files) == 0 {
		_ = removeEmptyMedia(dir, w.Directory)
		return nil, err
	}
	return &w, err
}

func (m *manager) updateMedia(e mediaEvent) error {
	if m.running[e.id] != e.f {
		return nil
	}
	for _, j := range m.q.Jobs {
		if j.ID != e.id {
			continue
		}
		if p := e.sample; p != nil {
			if !e.f.stopping {
				j.Phase = p.Phase
				if p.Phase == "downloading" {
					j.Done, j.Total = int64(p.Done), int64(p.Total)
				}
				j.Speed = int64(p.Speed)
				m.broadcast(core.Response{Changes: []*core.Job{j}})
			}
			return nil
		}
		e.f.cancel()
		delete(m.running, j.ID)
		j.Phase, j.Speed, j.Owned = "", 0, e.owned
		checkpointOwnership(j)
		if e.work != nil {
			j.MediaWork = append(j.MediaWork, *e.work)
		}
		if j.State == core.Cancelled {
			return m.persist(j)
		}
		if e.f.stopping || m.held(j.ID) || desired(j, m.q.List(j.Playlist), time.Now()) != core.Queued {
			e.err = errors.New("media interrupted, use explicit restart")
		}
		if e.err != nil {
			j.State, j.Problem = core.Failed, e.err.Error()
			return m.persist(j)
		}
		file, err := os.Lstat(j.Payload())
		if err != nil || j.Owned == nil || stamp(file) != j.Owned.Payload {
			j.State, j.Problem = core.Failed, "media staging changed"
			return m.persist(j)
		}
		j.Total, j.Done = file.Size(), file.Size()
		j.State, j.Problem = core.Publishing, ""
		if err := m.persist(j); err != nil {
			return err
		}
		return m.finish(j)
	}
	return errors.New("unknown media job")
}
