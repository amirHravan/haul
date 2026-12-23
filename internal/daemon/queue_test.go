package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"haul/internal/core"
	"haul/internal/engine"
)

func testManager(t *testing.T) *manager {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_DATA_HOME", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	if e := os.Mkdir(core.Dir("DATA"), 0700); e != nil {
		t.Fatal(e)
	}
	s, q, e := openStore()
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.db.Close() })
	cfg, e := core.Load()
	if e != nil {
		t.Fatal(e)
	}
	cfg.Downloads.Directory = root
	cfg.Desktop.Notifications = false
	return &manager{store: s, q: q, cfg: cfg, running: map[string]*flight{}, probes: make(chan probed, 10)}
}
func must(t *testing.T, m *manager, r core.Request) []string {
	t.Helper()
	res := m.command(r)
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	return res.IDs
}
func TestStoppedResume(t *testing.T) {
	m := testManager(t)
	must(t, m, core.Request{Op: "playlist-create", Playlist: "hold"})
	ids := must(t, m, core.Request{Op: "add", Playlist: "hold", URLs: []string{"http://localhost/song"}})
	if m.command(core.Request{Op: "retry", IDs: ids}).Error == "" {
		t.Fatal("retry accepted a queued job")
	}
	m.q.Jobs[0].Done = 500
	m.q.Jobs[0].Schedule.At = time.Now().Add(time.Hour)
	must(t, m, core.Request{Op: "cancel", IDs: ids})
	if err := m.dispatch(time.Now()); err != nil || m.q.Jobs[0].State != core.Cancelled {
		t.Fatal("automatic dispatch released stop", err)
	}
	m.running[ids[0]] = &flight{}
	if m.command(core.Request{Op: "resume", IDs: ids}).Error == "" {
		t.Fatal("resumed before checkpoint")
	}
	delete(m.running, ids[0])
	must(t, m, core.Request{Op: "playlist-pause", Playlist: "hold"})
	must(t, m, core.Request{Op: "resume", IDs: ids})
	if j := m.q.Jobs[0]; j.State != core.Paused || j.Manual || j.Done != 500 {
		t.Fatal("lost checkpoint or ignored playlist")
	}
	must(t, m, core.Request{Op: "pause", IDs: ids})
	must(t, m, core.Request{Op: "playlist-resume", Playlist: "hold"})
	must(t, m, core.Request{Op: "resume", IDs: ids})
	if m.q.Jobs[0].State != core.Scheduled {
		t.Fatal("ignored schedule")
	}
}

func TestQueue(t *testing.T) {
	m := testManager(t)
	must(t, m, core.Request{Op: "playlist-create", Playlist: "night", Parallel: 2})
	ids := must(t, m, core.Request{Op: "add", Playlist: "night", URLs: []string{"http://localhost/1", "http://localhost/2", "http://localhost/3"}})
	if m.command(core.Request{Op: "pause", IDs: []string{ids[0], "bogus"}}).Error == "" || m.q.Jobs[0].Manual {
		t.Fatal("non-atomic edit")
	}
	if m.command(core.Request{Op: "add", URLs: []string{"http://localhost/4", "http://localhost/2"}}).Error == "" || len(m.q.Jobs) != 3 {
		t.Fatal("duplicate bulk import")
	}
	must(t, m, core.Request{Op: "up", IDs: ids[2:]})
	must(t, m, core.Request{Op: "remove", IDs: ids[:1]})
	must(t, m, core.Request{Op: "add", URLs: []string{"http://localhost/extra"}})
	s, q, e := openStore()
	if e != nil {
		t.Fatal(e)
	}
	defer s.db.Close()
	if len(q.Jobs) != 3 || q.Jobs[0].ID != ids[2] || q.Jobs[1].ID != ids[1] || q.List("night").Parallel != 2 {
		t.Fatalf("bad persisted order %+v", q)
	}
}
func TestManualPauseWins(t *testing.T) {
	now := time.Now()
	p := &core.Playlist{Schedule: core.Schedule{At: now.Add(time.Hour)}}
	j := &core.Job{Manual: true}
	if desired(j, p, now) != core.Paused || desired(j, p, now.Add(2*time.Hour)) != core.Paused {
		t.Fatal("lost manual pause")
	}
	j.Manual = false
	if desired(j, p, now) != core.Scheduled || desired(j, p, now.Add(time.Hour)) != core.Queued {
		t.Fatal("schedule")
	}
}
func TestDispatch(t *testing.T) {
	m := testManager(t)
	defer m.reset()
	must(t, m, core.Request{Op: "playlist-create", Playlist: "one", Parallel: 1})
	must(t, m, core.Request{Op: "playlist-create", Playlist: "two", Parallel: 2})
	for _, p := range []string{"one", "two", ""} {
		must(t, m, core.Request{Op: "add", Playlist: p, URLs: []string{"http://127.0.0.1:1/" + p + "1", "http://127.0.0.1:1/" + p + "2"}})
	}
	if e := m.dispatch(time.Now()); e != nil {
		t.Fatal(e)
	}
	for i, j := range m.q.Jobs {
		if (i%2 == 0) != (j.State == core.Active) {
			t.Errorf("unfair queue at %d", i)
		}
	}
	for range 3 {
		<-m.probes
	}
}

type fault struct{ engine.Engine }

func (fault) Poll([]string) ([]engine.Status, error) {
	return []engine.Status{{GID: "gid", Status: "error", ErrorCode: "2"}}, nil
}
func (fault) Forget(string) error { return nil }
func TestRetryBudget(t *testing.T) {
	m := testManager(t)
	m.eng = fault{}
	m.cfg.Retry.Attempts = 2
	id := must(t, m, core.Request{Op: "add", URLs: []string{"http://localhost/file"}})[0]
	now := time.Now()
	for i := 0; i < 3; i++ {
		_, cancel := context.WithCancel(context.Background())
		cancel()
		m.running[id] = &flight{gid: "gid", cancel: cancel}
		if e := m.poll(now); e != nil {
			t.Fatal(e)
		}
		j := m.q.Jobs[0]
		if i < 2 && (j.State != core.Retrying || j.RetryAt.Sub(now) != time.Duration(2<<i)*time.Second) {
			t.Fatalf("backoff %+v", j)
		}
		if i == 2 && j.State != core.Failed {
			t.Fatal("retry budget exceeded")
		}
	}
}
func TestPublication(t *testing.T) {
	j := &core.Job{ID: "job", Path: filepath.Join(t.TempDir(), "file"), Total: 4}
	if e := os.Mkdir(j.Stage(), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(j.Payload(), []byte("data"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := publish(j); e != nil {
		t.Fatal(e)
	}
	if e := publish(j); e != nil {
		t.Fatal("crash recovery", e)
	}
	if e := os.Remove(j.Path); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(j.Path, []byte("safe"), 0600); e != nil {
		t.Fatal(e)
	}
	if publish(j) == nil || deleteFiles(j) == nil {
		t.Fatal("replaced unrelated file")
	}
}

type pauseEngine struct {
	engine.Engine
	paused, resumed, removed string
}

func (p *pauseEngine) Pause(gid string) error  { p.paused = gid; return nil }
func (p *pauseEngine) Resume(gid string) error { p.resumed = gid; return nil }
func (p *pauseEngine) Remove(gid string) error { p.removed = gid; return nil }
func (p *pauseEngine) Forget(string) error     { return nil }
func (p *pauseEngine) Poll(ids []string) ([]engine.Status, error) {
	return []engine.Status{{GID: ids[0], Status: "paused", Done: 100, Total: 200}}, nil
}

func TestPausedTransferRetainsEngineID(t *testing.T) {
	m := testManager(t)
	m.reset()
	defer m.reset()
	m.cfg.Downloads.Max = 1
	eng := new(pauseEngine)
	m.eng = eng
	ids := must(t, m, core.Request{Op: "add", URLs: []string{"http://127.0.0.1:1/first", "http://127.0.0.1:1/next"}})
	first, next := ids[0], ids[1]
	m.q.Jobs[0].State = core.Active
	m.running[first] = &flight{gid: "original", cancel: func() {}}
	must(t, m, core.Request{Op: "pause", IDs: []string{first}})
	now := time.Now()
	if e := m.dispatch(now); e != nil {
		t.Fatal(e)
	}
	if eng.paused != "original" || m.running[next] != nil {
		t.Fatal("released before checkpoint")
	}
	if e := m.poll(now); e != nil {
		t.Fatal(e)
	}
	if e := m.dispatch(now); e != nil {
		t.Fatal(e)
	}
	if m.parked[first] != "original" || m.running[next] == nil || eng.removed != "" {
		t.Fatal("paused download retained slot or lost engine ID")
	}
	must(t, m, core.Request{Op: "resume", IDs: []string{first}})
	if e := m.dispatch(now); e != nil {
		t.Fatal(e)
	}
	if m.running[first] != nil {
		t.Fatal("ignored global concurrency limit")
	}
	<-m.probes
	m.running[next].cancel()
	delete(m.running, next)
	must(t, m, core.Request{Op: "pause", IDs: []string{next}})
	if e := m.dispatch(now); e != nil {
		t.Fatal(e)
	}
	probe := <-m.probes
	// Simulate successful source validation without contacting a remote server.
	probe.err = nil
	if e := m.ready(probe); e != nil {
		t.Fatal(e)
	}
	if eng.resumed != "original" || m.running[first].gid != "original" || len(m.parked) > 0 || m.q.Jobs[0].Done != 100 {
		t.Fatal("resume lost state")
	}
	if e := m.poll(now); e != nil {
		t.Fatal(e)
	}
	must(t, m, core.Request{Op: "cancel", IDs: []string{first}})
	if eng.removed != "original" || len(m.parked) > 0 {
		t.Fatal("cancel left a parked GID")
	}
}

func TestBatchResolution(t *testing.T) {
	m := testManager(t)
	m.q.Jobs = []*core.Job{{ID: "aa01", State: core.Queued}, {ID: "aa02", State: core.Queued}, {ID: "bb03", State: core.Queued}}
	r := core.Request{Op: "pause", Batch: true, IDs: []string{"bb", "aa"}}
	if res := m.command(r); res.Error == "" || m.q.Jobs[2].Manual {
		t.Fatalf("ambiguous request changed queue: %+v", res)
	}
	r.IDs = []string{"bb", "bb03", "aa01", "aa01", "dead"}
	res := m.command(r)
	if res.Error != "" || len(res.Results) != 3 || res.Results[0].ID != "bb03" || res.Results[1].ID != "aa01" ||
		res.Results[2].Status != core.Failed || !m.q.Jobs[0].Manual || m.q.Jobs[1].Manual || !m.q.Jobs[2].Manual {
		t.Fatalf("wrong resolution: %+v", res)
	}
	r.ExactIDs = true
	r.IDs = []string{"aa0", "aa02", "bb03"}
	res = m.command(r)
	if len(res.Results) != 3 || res.Results[0].Status != core.Failed || res.Results[1].Status != core.Applied ||
		res.Results[2].Status != core.Skipped || res.Results[2].Reason == "" {
		t.Fatalf("wrong mixed results: %+v", res)
	}
}

type refusingEngine struct{ pauseEngine }

func (e *refusingEngine) Remove(gid string) error {
	if gid == "busy" {
		return engine.ErrRejected
	}
	return e.pauseEngine.Remove(gid)
}

func TestBatchReleaseFailure(t *testing.T) {
	m := testManager(t)
	ids := must(t, m, core.Request{Op: "add", URLs: []string{"http://localhost/a", "http://localhost/b", "http://localhost/c"}})
	eng := new(refusingEngine)
	m.eng = eng
	m.parked = map[string]string{ids[0]: "busy", ids[1]: "safe"}
	m.q.Jobs[2].State = core.Active
	r := core.Request{Op: "remove", IDs: ids, Batch: true, ExactIDs: true}
	res := m.command(r)
	if res.Error != "" || len(res.Results) != 3 || res.Results[0].Status != core.Failed || res.Results[0].Reason == "" ||
		res.Results[1].Status != core.Applied || res.Results[2].Status != core.Skipped {
		t.Fatalf("wrong outcomes %+v", res)
	}
	if eng.removed != "safe" || m.parked[ids[0]] != "busy" || len(m.q.Jobs) != 2 || m.q.Jobs[0].ID != ids[0] || m.q.Jobs[1].ID != ids[2] {
		t.Fatal("failed/skipped records were not preserved")
	}
	db, q, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	defer db.db.Close()
	if len(q.Jobs) != 2 || q.Jobs[0].ID != ids[0] || q.Jobs[1].ID != ids[2] {
		t.Fatal("wrong persisted jobs")
	}
}

func TestQuickBatchRechecksIntent(t *testing.T) {
	m := testManager(t)
	ids := must(t, m, core.Request{Op: "add", URLs: []string{"http://localhost/a", "http://localhost/b"}})
	must(t, m, core.Request{Op: "pause", IDs: ids})
	must(t, m, core.Request{Op: "cancel", IDs: ids[:1]})
	res := m.command(core.Request{Op: "resume", IDs: ids, Batch: true, ExactIDs: true, Quick: true})
	if len(res.Results) != 2 || res.Results[0].Status != core.Skipped || m.q.Jobs[0].State != core.Cancelled || m.q.Jobs[1].Manual {
		t.Fatalf("stale quick resume overrode stop: %+v", res)
	}
}

func TestBatchSaveFailure(t *testing.T) {
	m := testManager(t)
	ids := must(t, m, core.Request{Op: "add", URLs: []string{"http://localhost/a"}})
	if err := m.store.db.Close(); err != nil {
		t.Fatal(err)
	}
	res := m.command(core.Request{Op: "pause", Batch: true, IDs: []string{ids[0], "https://localhost/file?token=secret"}})
	if len(res.Results) != 2 || res.Counts().Failed != 2 || m.q.Jobs[0].Manual ||
		res.Results[0].Reason != "could not save queue change" || res.Results[1].ID != "argument 2" {
		t.Fatal("rollback reported success or reflected non-ID input")
	}
}

func TestPausingBeforeCheckpoint(t *testing.T) {
	m := testManager(t)
	m.reset()
	m.eng = new(pauseEngine)
	id := must(t, m, core.Request{Op: "add", URLs: []string{"http://localhost/one"}})[0]
	j := m.q.Jobs[0]
	j.State = core.Active
	m.running[id] = &flight{gid: "x", cancel: func() {}}
	must(t, m, core.Request{Op: "pause", IDs: []string{id}})
	now := time.Now()
	if err := m.dispatch(now); err != nil {
		t.Fatal(err)
	}
	j = m.q.Jobs[0]
	if j.State != core.Active || j.Phase != "pausing" || !j.Manual {
		t.Fatal("pause intent reported as finished")
	}
	if err := m.poll(now); err != nil {
		t.Fatal(err)
	}
	if err := m.dispatch(now); err != nil {
		t.Fatal(err)
	}
	if j.State != core.Paused || j.Phase != "" || !strings.Contains(j.Explain(nil, now), "manual") {
		t.Fatal("missing confirmed manual hold")
	}
}

func TestClockJumpsAndRapidIntent(t *testing.T) {
	m := testManager(t)
	m.reset()
	defer m.reset()
	m.eng = new(pauseEngine)
	s, err := core.ParseSchedule("mon 23:00-06:00")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 1, 5, 23, 30, 0, 0, time.Local)
	ids := must(t, m, core.Request{Op: "add", URLs: []string{"http://localhost/file"}, Schedule: s})
	id := ids[0]
	m.q.Jobs[0].State = core.Active
	m.running[id] = &flight{gid: "original", cancel: func() {}}
	for _, op := range []string{"pause", "resume", "pause"} {
		must(t, m, core.Request{Op: op, IDs: ids})
		if err := m.dispatch(start); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.poll(start); err != nil {
		t.Fatal(err)
	}
	for _, jump := range []time.Duration{11 * time.Hour, -time.Hour, 168 * time.Hour, 2 * time.Hour} {
		if err := m.dispatch(start.Add(jump)); err != nil {
			t.Fatal(err)
		}
		if len(m.running) != 0 || !m.q.Jobs[0].Manual || m.parked[id] != "original" {
			t.Fatal("manual hold lost across time jump")
		}
	}
	must(t, m, core.Request{Op: "resume", IDs: ids})
	if err := m.dispatch(start.Add(11 * time.Hour)); err != nil || m.q.Jobs[0].State != core.Scheduled {
		t.Fatal("sleep across window", err)
	}
}

func TestLazyEngineAndDelta(t *testing.T) {
	m := testManager(t)
	now := time.Now()
	if m.needsEngine(now) {
		t.Fatal("empty queue started engine")
	}
	ids := must(t, m, core.Request{Op: "add", URLs: []string{"http://localhost/a", "http://localhost/b"}})
	untouched := m.q.Jobs[1]
	updates := make(chan []byte, 2)
	m.clients = map[chan []byte]bool{updates: true}
	must(t, m, core.Request{Op: "pause", IDs: ids[:1]})
	if m.q.Jobs[1] != untouched || !m.needsEngine(now) {
		t.Fatal("unexpected job copy or missing engine")
	}
	var res core.Response
	if err := json.Unmarshal(<-updates, &res); err != nil || res.Queue != nil || len(res.Changes) != 1 || res.Changes[0].ID != ids[0] {
		t.Fatal("expected one delta", err)
	}
	must(t, m, core.Request{Op: "pause", IDs: ids[1:]})
	if m.needsEngine(now) {
		t.Fatal("manual holds started engine")
	}
}
