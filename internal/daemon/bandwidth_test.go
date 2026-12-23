package daemon

import (
	"errors"
	"testing"
	"time"

	"haul/internal/core"
	"haul/internal/engine"
)

type rateEngine struct {
	engine.Engine
	rates  map[string]int64
	fail   string
	reject bool
}

func (e *rateEngine) SetJobLimit(gid string, rate int64) error {
	if gid == e.fail {
		if e.reject {
			return engine.ErrRejected
		}
		return errors.New("rpc")
	}
	e.rates[gid] = rate
	return nil
}
func TestBandwidth(t *testing.T) {
	m := testManager(t)
	must(t, m, core.Request{Op: "playlist-create", Playlist: "series"})
	ids := must(t, m, core.Request{Op: "add", Playlist: "series", URLs: []string{"https://example.com/a", "https://example.com/b"}})
	must(t, m, core.Request{Op: "pause", IDs: ids[1:]})
	eng := &rateEngine{rates: map[string]int64{}, fail: "b"}
	m.eng = eng
	m.running[ids[0]] = &flight{gid: "a"}
	m.parked = map[string]string{ids[1]: "b"}
	r := core.Request{Op: "limit-playlist", Playlist: "series", SpeedLimit: 200}
	if m.bandwidth(r) == nil || eng.rates["a"] != 0 || m.q.List("series").SpeedLimit != 0 {
		t.Fatal("missing rollback", eng.rates)
	}
	if !errors.Is(m.poll(time.Now()), errPoll) {
		t.Fatal("failed compensation must trigger reconciliation")
	}
	m.resetRates = false
	eng.reject = true
	if m.bandwidth(r) == nil || m.resetRates || eng.rates["a"] != 0 {
		t.Fatal("explicit rejection disrupted peers")
	}
	eng.fail = ""
	apply := func(r core.Request) {
		t.Helper()
		if err := m.bandwidth(r); err != nil {
			t.Fatal(err)
		}
	}
	apply(r)
	f := core.Request{Op: "limit-file", IDs: ids[:1], SpeedLimit: 500}
	apply(f)
	if eng.rates["a"] != 200 || eng.rates["b"] != 200 {
		t.Fatal(eng.rates)
	}
	f.SpeedLimit = 100
	apply(f)
	if eng.rates["a"] != 100 || eng.rates["b"] != 200 {
		t.Fatal(eng.rates)
	}
	f.SpeedLimit = 0
	apply(f)
	if eng.rates["a"] != 200 {
		t.Fatal(eng.rates)
	}
	f.SpeedLimit = 100
	apply(f)
	m.eng = nil
	apply(core.Request{Op: "limit-save", SpeedLimit: 800})
	apply(core.Request{Op: "limit", SpeedLimit: 600})
	if m.q.Bandwidth.Global != 600 || !m.q.Bandwidth.Temporary {
		t.Fatal(m.q.Bandwidth)
	}
	s, q, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	if *q.Bandwidth.Saved != 800 || q.List("series").SpeedLimit != 200 || q.Jobs[0].SpeedLimit != 100 || !q.Jobs[1].Manual {
		t.Fatal(q)
	}
	apply(core.Request{Op: "limit-config"})
	if m.q.Bandwidth.Saved != nil || m.q.Bandwidth.Temporary {
		t.Fatal(m.q.Bandwidth)
	}
	m.eng = eng
	m.store.db.Close()
	r.SpeedLimit = 50
	if m.bandwidth(r) == nil || eng.rates["a"] != 100 || eng.rates["b"] != 200 {
		t.Fatal("storage rollback", eng.rates)
	}
}

func TestBandwidthLegacyQueue(t *testing.T) {
	m := testManager(t)
	_, err := m.store.db.Exec(`DROP TABLE bandwidth;
 INSERT INTO playlists VALUES ('series','{"Name":"series","Parallel":2}');
 INSERT INTO jobs VALUES ('one',0,'{"ID":"one","Playlist":"series","SpeedLimit":512000,"Manual":true}');`)
	if err != nil {
		t.Fatal(err)
	}
	s, q, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	if q.Bandwidth.Saved != nil || q.List("series").SpeedLimit != 0 || q.Jobs[0].Limit(q.List("series")) != 512000 || !q.Jobs[0].Manual {
		t.Fatal(q)
	}
	m.q = q
	check := &engine.Check{JobBudget: &engine.Budget{Rate: 512000}}
	m.running["one"] = &flight{check: check}
	if err := m.bandwidth(core.Request{Op: "limit-playlist", Playlist: "series", SpeedLimit: 102400}); err != nil || check.JobBudget.Rate != 102400 {
		t.Fatal(err, check.JobBudget.Rate)
	}
	m.q.Jobs[0].Media = &core.Media{}
	if err := m.bandwidth(core.Request{Op: "limit-file", IDs: []string{"one"}, SpeedLimit: 10}); err == nil {
		t.Fatal("accepted media rate")
	}
}
