package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	"strconv"
	"sync"
	"time"

	"haul/internal/core"
	"haul/internal/engine"
)

var errPoll = errors.New("engine status unavailable")

type flight struct {
	media    bool
	gid      string
	cancel   context.CancelFunc
	stopping bool
	check    *engine.Check
}
type probed struct {
	recovered *core.Ownership
	id        string
	source    core.Source
	flight    *flight
	owned     *core.Ownership
	err       error
}
type manager struct {
	mediaEvents chan mediaEvent
	workers     sync.WaitGroup
	workerCtx   context.Context
	verified    chan verificationResult
	cfg         core.Config
	store       store
	q           core.Queue
	eng         engine.Engine
	running     map[string]*flight
	parked      map[string]string // job ID to paused aria2 GID, consumes no scheduler slot
	lastList    string
	probes      chan probed
	wake        chan struct{}
	clients     map[chan []byte]bool
	cleanup     *cleanupPlan
	previews    map[string]*removalPlan
	removing    *removalBatch
	resetRates  bool
	budget      *engine.Budget
	cooldown    map[string]time.Time
}

func (m *manager) reset() {
	active := make(map[string]*flight)
	for id, f := range m.running {
		if f.media {
			active[id] = f
		} else {
			f.cancel()
		}
	}
	m.running = active
	m.parked = make(map[string]string)
	m.resetRates = false
	m.budget = nil
	for _, j := range m.q.Jobs {
		if j.Media != nil && m.running[j.ID] != nil {
			continue
		}
		j.Speed = 0
		j.Connections = 0
		j.Phase, j.Hold = "", ""
	}
}
func (m *manager) release(id string) error {
	gid, ok := m.parked[id]
	if !ok {
		return nil
	}
	if e := m.eng.Remove(gid); e != nil {
		return e
	}
	delete(m.parked, id)
	m.eng.Forget(gid)
	return nil
}

func (m *manager) launch(j *core.Job) error {
	if j.Media != nil {
		return m.launchMedia(j)
	}
	limit, _ := strconv.ParseInt(m.cfg.Downloads.Limit, 10, 64)
	if m.budget == nil {
		if limit > 1 {
			if err := m.eng.SetLimit(strconv.FormatInt(limit-limit/2, 10)); err != nil {
				return err
			}
		}
		m.budget = &engine.Budget{Rate: limit / 2}
	}
	check := &engine.Check{JobBudget: &engine.Budget{Rate: j.Limit(m.q.List(j.Playlist))}, Network: m.cfg.Network, Budget: m.budget, Start: time.Now()}
	j.Check = core.Verification{}
	ctx, cancel := context.WithCancel(context.Background())
	f := &flight{cancel: cancel, check: check}
	m.running[j.ID] = f
	j.State, j.Phase, j.Hold = core.Active, "connecting", ""
	if j.Done > 0 {
		j.Phase = "checking"
	}
	jobCopy := *j
	j.AllowVerification = false
	j.VerifyBytes = 0
	go func(job core.Job) {
		owned, e := prepareStage(job)
		var source core.Source
		var recovered *core.Ownership
		if e == nil && job.Total > 0 && job.Done > 0 {
			files, err := inspectStage(job.Stage())
			if err == nil && files.Control.Inode == 0 && files.Payload.Size == job.Total {
				recovered = &files
				e = engine.VerifyFinished(ctx, job, check)
			}
		}
		if e == nil && recovered == nil {
			source, e = engine.ProbeChecked(ctx, job, check)
			if e == nil && ctx.Err() == nil {
				e = checkStorage(job, source)
			}
		}
		m.probes <- probed{recovered: recovered, id: job.ID, source: source, flight: f, owned: owned, err: e}
	}(jobCopy)
	return nil
}

func sampleCheck(j *core.Job, f *flight) {
	if c := f.check; c != nil && (j.Done > 0 || c.Received.Load() > 0) {
		j.Check = core.Verification{Bytes: c.Verified.Load(), Received: c.Received.Load(), Elapsed: time.Since(c.Start).Round(time.Millisecond)}
	}
}
func (m *manager) ready(p probed) error {
	if m.running[p.id] != p.flight {
		return nil
	}
	f := p.flight
	f.cancel()
	for _, j := range m.q.Jobs {
		if j.ID != p.id {
			continue
		}
		sampleCheck(j, f)
		f.check = nil
		if p.owned != nil {
			j.Owned = p.owned
		}
		j.Problem, j.Phase = "", ""
		if f.stopping || j.Terminal() || desired(j, m.q.List(j.Playlist), time.Now()) != core.Queued {
			delete(m.running, j.ID)
			return m.persist(j)
		}
		if p.recovered != nil && p.err == nil {
			files, err := inspectStage(j.Stage())
			if err != nil || files != *p.recovered || j.Check.Bytes != j.Total || m.parked[j.ID] != "" {
				p.err = errors.New("staged data changed during recovery, keeping files")
			} else {
				delete(m.running, j.ID)
				j.Owned = &files
				j.State, j.Done, j.Pieces = core.Publishing, j.Total, ""
				if err := m.persist(j); err != nil {
					return err
				}
				return m.finish(j)
			}
		}
		if p.err != nil {
			delete(m.running, j.ID)
			var transient *engine.Transient
			j.Problem = p.err.Error()
			if errors.As(p.err, &transient) && m.retryLater(j, time.Now(), transient.After) {
				return m.persist(j)
			}
			var needed *engine.VerificationRequired
			if errors.As(p.err, &needed) {
				j.VerifyBytes = needed.Bytes
			} else {
				j.Candidate = ""
			}
			j.State = core.Failed

			return m.persist(j)
		}
		if j.Candidate != "" {
			j.URL, j.Candidate = j.Candidate, ""
		}
		j.Recheck = false
		j.Source = p.source
		if m.parked[j.ID] == "" {
			if p.source.RangeStatus == "unsupported" {
				j.Allocated = 1
			}
			if m.cfg.Downloads.Adaptive && j.MaxConnections == 0 {
				j.Allocated = min(j.Allocated, core.SuggestedConnections(p.source.SourceSize, p.source.RangeStatus))
			}
		}
		j.Phase = "connecting"
		if j.Done > 0 {
			j.Phase = "resuming"
		}
		if j.Owned != nil {
			// An engine crash can leave a newer checkpoint than SQLite.
			owned := *j.Owned
			owned.Writing = true
			j.Owned = &owned
		}
		if e := m.persist(j); e != nil {
			return e
		}
		var startErr error
		if gid, ok := m.parked[j.ID]; ok {
			f.gid = gid
			startErr = m.eng.Resume(gid)
			if !errors.Is(startErr, engine.ErrRejected) {
				delete(m.parked, j.ID)
			}
		} else {
			f.gid = core.ID()
			transfer := *j
			transfer.SpeedLimit = j.Limit(m.q.List(j.Playlist))
			startErr = m.eng.Add(transfer, f.gid)
		}
		if e := startErr; e != nil {
			// An ambiguous transport failure may have submitted a live transfer.
			// Retain its slot so polling reconciles the assigned GID.
			if !errors.Is(e, engine.ErrRejected) {
				return nil
			}
			j.Phase = ""
			j.Problem = fmt.Sprintf("start transfer: %v", e)
			j.State = core.Failed
			delete(m.running, j.ID)

			return m.persist(j)
		}
		return nil
	}
	return errors.New("unknown active job")
}
func (m *manager) persist(j *core.Job) error {
	if e := m.store.save(m.q, map[string]bool{j.ID: true}, false); e != nil {
		return e
	}
	m.broadcast(core.Response{Changes: []*core.Job{j}})
	return nil
}
func (m *manager) finish(j *core.Job) error {
	if j.Signature != nil {
		j.Phase = "verifying signature"
		if err := m.persist(j); err != nil {
			return err
		}
		go m.verify(*j)
		return nil
	}
	return m.finalize(j, nil)
}
func (m *manager) finalize(j *core.Job, failure error) error {
	j.Phase = ""
	if failure == nil {
		failure = publish(j)
	}
	if e := failure; e != nil {
		checkpointOwnership(j)
		j.State = core.Failed
		j.Problem = e.Error()
	}
	if e := m.persist(j); e != nil {
		return e
	}
	if j.State == core.Completed {
		// The link changes ctime. Verify the stage payload is the object
		// just published, then record the final identity after unlinking it.
		files, err := inspectStage(j.Stage())
		if err != nil || files.Payload.Device != j.Device || files.Payload.Inode != j.Inode || files.Control.Inode != 0 || removeStage(j.Stage(), files) != nil {
			log.Print("staging cleanup failed for ", j.ID)
		} else if f, err := os.Lstat(j.Path); err == nil && f.Mode().IsRegular() {
			id := stamp(f)
			if id.Device == j.Device && id.Inode == j.Inode {
				j.Owned = &core.Ownership{Published: id}
				if err := m.persist(j); err != nil {
					return err
				}
				if j.Media != nil {
					m.cleanCompletedMedia(j)
				}
			}
		}
	}

	return nil
}
func (m *manager) poll(now time.Time) error {
	if m.resetRates {
		return fmt.Errorf("%w: cannot confirm engine speed limits", errPoll)
	}
	ids := make([]string, 0, len(m.running))
	jobs := map[string]*core.Job{}
	for _, j := range m.q.Jobs {
		if f := m.running[j.ID]; f != nil && f.gid != "" {
			ids = append(ids, f.gid)
			jobs[f.gid] = j
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var states []engine.Status
	var e error
	if detailed, ok := m.eng.(interface {
		PollDetails([]string, bool) ([]engine.Status, error)
	}); ok && len(m.clients) > 0 {
		states, e = detailed.PollDetails(ids, true)
	} else {
		states, e = m.eng.Poll(ids)
	}
	if e != nil {
		return fmt.Errorf("%w: %v", errPoll, e)
	}
	var changes []*core.Job
	for _, s := range states {
		j := jobs[s.GID]
		j.Total = s.Total
		j.Done = s.Done
		j.Speed = s.Speed
		j.Connections = s.Connections
		j.Rates = s.Rates
		j.Pieces = s.Pieces()
		if s.Status == "active" || s.Status == "waiting" {
			if !m.running[j.ID].stopping {
				switch {
				case s.Verifying || s.Verified > 0:
					j.Phase = "verifying"
				case s.Done > 0 || s.Speed > 0:
					j.Phase = ""
				case j.Phase != "resuming":
					j.Phase = "connecting"
				}
			}
			if j.Owned != nil && j.Owned.Payload.Inode == 0 && j.Done > 0 {
				if files, err := inspectStage(j.Stage()); err == nil && stageMatches(*j.Owned, files, true) {
					files.Writing = true
					j.Owned = &files
				}
			}
			changes = append(changes, j)
			continue
		}
		delete(m.running, j.ID)
		j.Phase = ""
		if s.Status == "paused" {
			// Keep the engine checkpoint and GID for a real unpause. Only
			// cancellation discards a paused transfer here.
			m.parked[j.ID] = s.GID
			if j.State == core.Cancelled {
				if e := m.release(j.ID); e != nil {
					return fmt.Errorf("%w: %v", errPoll, e)
				}
			}
		} else {
			m.eng.Forget(s.GID)
		}
		j.Speed = 0
		j.Connections = 0
		if s.Status == "complete" {
			j.State = core.Publishing
			j.Problem = ""
			if e := m.persist(j); e != nil {
				return e
			}
			if e := m.finish(j); e != nil {
				return e
			}
			continue
		}
		checkpointOwnership(j)
		if s.Status == "paused" {
			if err := m.backupCheckpoint(j); err != nil {
				return err
			}
		}
		if j.State != core.Cancelled {
			if s.Status == "error" {
				message, transient := engine.Failure(s.ErrorCode)
				j.State = core.Failed
				j.Problem = message
				if transient {
					m.retryLater(j, now, time.Time{})
				}
			} else {
				j.State = desired(j, m.q.List(j.Playlist), now)
			}
		}
		if e := m.persist(j); e != nil {
			return e
		}
	}
	if len(changes) > 0 {
		m.broadcast(core.Response{Changes: changes})
	}
	return nil
}

func (m *manager) retryLater(j *core.Job, now, after time.Time) bool {
	if j.Retries >= m.cfg.Retry.Attempts {
		return false
	}
	delay := m.cfg.Retry.Initial
	for n := 0; n < j.Retries && delay < m.cfg.Retry.Max; n++ {
		delay = min(delay*2, m.cfg.Retry.Max)
	}
	j.Retries++
	j.RetryAt = now.Add(min(delay, m.cfg.Retry.Max))
	if after.After(j.RetryAt) {
		j.RetryAt = after
	}
	if m.cooldown == nil {
		m.cooldown = map[string]time.Time{}
	}
	host := sourceHost(j)
	if until := m.cooldown[host]; !until.Before(j.RetryAt) {
		j.RetryAt = until.Add(150 * time.Millisecond)
	}
	m.cooldown[host] = j.RetryAt
	j.State = core.Retrying
	return true
}

// Rotate between eligible lists (including standalone files), preserving FIFO
// within each list. Stopping transfers retain their slot until checkpointed.
func (m *manager) dispatch(now time.Time) error {
	for host, until := range m.cooldown {
		if !now.Before(until) {
			delete(m.cooldown, host)
		}
	}
	groups := []string{""}
	lists := map[string]*core.Playlist{}
	for _, p := range m.q.Lists {
		groups = append(groups, p.Name)
		lists[p.Name] = p
	}
	budget := newAllocation(m.cfg)
	waiting := 0
	counts := map[string]int{}
	pending := map[string][]*core.Job{}
	dirty := map[string]bool{}
	var changed []*core.Job
	for _, j := range m.q.Jobs {
		p := lists[j.Playlist]
		target := desired(j, p, now)
		if f := m.running[j.ID]; f != nil {
			if f.check != nil && j.Done > 0 {
				sampleCheck(j, f)
				changed = append(changed, j)
			}
			counts[j.Playlist]++
			budget.reserve(j, max(1, j.Allocated))
			if !f.stopping && (m.held(j.ID) || j.Terminal() || target != core.Queued || p != nil && counts[j.Playlist] > p.Parallel) {
				f.stopping = true
				if f.gid == "" {
					f.cancel()
				} else {
					if e := m.eng.Pause(f.gid); e != nil {
						f.stopping = false
					}
				}
			}
			if f.stopping {
				phase := "pausing"
				if j.State == core.Cancelled || m.held(j.ID) {
					phase = "stopping"
				}
				if j.Phase != phase {
					j.Phase = phase
					changed = append(changed, j)
				}
			}
			continue
		}
		if j.Terminal() || m.held(j.ID) || j.Removal != "" {
			continue
		}
		if target == core.Queued && len(m.cooldown) > 0 && j.Retries == 0 {
			if until := m.cooldown[sourceHost(j)]; until.After(now) {
				j.RetryAt = until
				target = core.Retrying
			}
		}
		if j.State != target {
			j.State = target
			dirty[j.ID] = true
		}
		if target == core.Queued && len(pending[j.Playlist]) < m.cfg.Downloads.Max {
			pending[j.Playlist] = append(pending[j.Playlist], j)
			waiting++
		}
	}
	start := 0
	for i, name := range groups {
		if name == m.lastList {
			start = i + 1
		}
	}
	for missed := 0; missed < len(groups) && len(m.running) < m.cfg.Downloads.Max; {
		name := groups[start%len(groups)]
		start++
		p := lists[name]
		if len(pending[name]) == 0 || p != nil && counts[name] >= p.Parallel {
			missed++
			continue
		}
		j := pending[name][0]
		share := min(waiting, m.cfg.Downloads.Max-len(m.running))
		n := m.allocate(j, &budget, share)
		if n == 0 {
			missed++
			continue
		}
		j.Allocated = n
		budget.reserve(j, n)
		waiting--
		pending[name] = pending[name][1:]
		if err := m.launch(j); err != nil {
			return err
		}
		counts[name]++
		dirty[j.ID] = true
		m.lastList = name
		missed = 0
	}
	for _, j := range m.q.Jobs {
		hold := ""
		if j.State == core.Queued {
			hold = "waiting for download slot"
			if budget.available(j) == 0 {
				hold = "connection limit"
			}
			if p := lists[j.Playlist]; p != nil && counts[j.Playlist] >= p.Parallel {
				hold = fmt.Sprintf("playlist limit (%d)", p.Parallel)
			}
		}
		if dirty[j.ID] || j.Hold != hold {
			j.Hold = hold
			changed = append(changed, j)
		}
	}
	if len(dirty) > 0 {
		if e := m.store.save(m.q, dirty, false); e != nil {
			return e
		}
	}
	if m.budget != nil {
		checking := false
		for _, f := range m.running {
			if f.check != nil {
				checking = true
				break
			}
		}
		if !checking {
			if m.cfg.Downloads.Limit != "0" {
				if err := m.eng.SetLimit(m.cfg.Downloads.Limit); err != nil {
					return err
				}
			}
			m.budget = nil
		}
	}
	if len(changed) > 0 {
		m.broadcast(core.Response{Changes: changed})
	}
	return nil
}

func (m *manager) needsEngine(now time.Time) bool {
	for _, j := range m.q.Jobs {
		if j.Media == nil && !j.Terminal() && j.Removal == "" && !m.held(j.ID) && desired(j, m.q.List(j.Playlist), now) == core.Queued {
			return true
		}
	}
	return false
}

func (m *manager) loop(ctx context.Context, commands chan request) error {
	var cancel context.CancelFunc
	m.workerCtx, cancel = context.WithCancel(ctx)
	defer func() { cancel(); m.workers.Wait() }()
	m.mediaEvents = make(chan mediaEvent, 64)
	m.verified = make(chan verificationResult)
	m.reset()
	m.store.emit = notifier(ctx, m.cfg, time.Now, desktopSender())
	if err := m.recoverRemovals(); err != nil {
		return err
	}
	for _, j := range m.q.Jobs {
		if j.Media != nil && j.State == core.Active {
			j.State, j.Problem = core.Failed, "media interrupted, use explicit restart"
			if err := m.persist(j); err != nil {
				return err
			}
		}
		if j.State == core.Publishing {
			// An interrupted recovery must never publish a replacement of the verified file.
			if j.Owned != nil && !j.Owned.Writing && j.Owned.Payload.Inode != 0 {
				files, err := inspectStage(j.Stage())
				if err != nil || files.Payload != j.Owned.Payload {
					// A crash after linking changes ctime and leaves both names behind.
					dest, de := os.Lstat(j.Path)
					payload, pe := os.Lstat(j.Payload())
					if err != nil || de != nil || pe != nil || !os.SameFile(dest, payload) || !sameObject(files.Payload, j.Owned.Payload) || files.Payload.Modified != j.Owned.Payload.Modified {
						if err := m.finalize(j, errOwnership); err != nil {
							return err
						}
						continue
					}
				}
			}
			if e := m.finish(j); e != nil {
				return e
			}
		}
	}
	defer func() {
		m.reset()
		if m.eng != nil {
			m.eng.Close()
		}
	}()
	timer := time.NewTimer(0)
	defer timer.Stop()
	var dead <-chan struct{}
	var nextStart time.Time
	for {
		select {
		case <-ctx.Done():
			m.checkpointShutdown()
			return nil
		case c := <-commands:
			if c.msg.Op == "shutdown" {
				m.checkpointShutdown()
				c.reply <- encode(core.Response{})
				return nil
			}
			m.handle(c)
			switch c.msg.Op {
			case "list", "tray", "status", "watch", "disconnect", "metrics":
				continue
			}
		case e := <-m.mediaEvents:
			if err := m.updateMedia(e); err != nil {
				return err
			}
		case result := <-m.verified:
			if err := m.acceptVerification(result); err != nil {
				return err
			}
		case p := <-m.probes:
			if e := m.ready(p); e != nil {
				return e
			}
		case <-timer.C:
		case <-m.wake:
		case <-dead:
			m.reset()
			m.eng = nil
			dead = nil
			nextStart = time.Now().Add(time.Second)
		}
		now := time.Now()
		if m.eng == nil && !m.needsEngine(now) {
			if err := m.advanceRemoval(now); err != nil {
				return err
			}
			// Re-evaluate playlist holds and windows even without an engine.
			if !m.needsEngine(now) {
				if err := m.dispatch(now); err != nil {
					return err
				}
				timer.Reset(2 * time.Second)
				continue
			}
		}
		if m.eng == nil && !now.Before(nextStart) {
			eng, e := engine.Start(m.cfg, m.wake)
			if e != nil {
				return e
			}
			m.eng = eng
			dead = eng.Exited()
		}
		if m.eng != nil {
			if e := m.poll(now); e != nil {
				if !errors.Is(e, errPoll) {
					return e
				}
				log.Printf("transfer reconciliation failed: %v", e)
				m.eng.Close()
				m.eng = nil
				dead = nil
				m.reset()
				nextStart = time.Now().Add(time.Second)
			} else if e := m.advanceRemoval(now); e != nil {
				return e
			} else if e := m.dispatch(now); e != nil {
				return e
			}
		}
		interval := 2 * time.Second
		if m.eng == nil {
			interval = time.Second
		}
		if len(m.running) > 0 {
			if len(m.clients) > 0 {
				interval = m.cfg.UI.Refresh
			} else {
				interval = min(2*time.Second, 4*m.cfg.UI.Refresh)
			}
		}
		if m.removing != nil {
			interval = min(interval, 100*time.Millisecond)
		}
		timer.Reset(interval)
	}
}

// Keep the original manual intent. Reconcile completed jobs and persist
// acknowledged pauses before closing aria2. Leave time for engine shutdown
// within the packaged unit's 20 second stop timeout.
func (m *manager) checkpointShutdown() {
	if m.eng == nil {
		return
	}
	deadline := time.Now().Add(8 * time.Second)
	for _, f := range m.running {
		if f.gid != "" && !f.stopping && time.Now().Before(deadline) {
			if err := m.eng.Pause(f.gid); err == nil {
				f.stopping = true
			}
		}
	}
	for time.Now().Before(deadline) {
		pending := false
		for _, f := range m.running {
			if f.gid != "" {
				pending = true
				break
			}
		}
		if !pending {
			return
		}
		if err := m.poll(time.Now()); err != nil {
			log.Print("shutdown checkpoint reconciliation failed")
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}
