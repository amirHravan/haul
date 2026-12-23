package daemon

import (
	"haul/internal/core"
	"testing"
)

func TestConnectionBudget(t *testing.T) {
	m := testManager(t)
	m.cfg.Downloads.Budget, m.cfg.Downloads.PerHost = 8, 5
	a := newAllocation(m.cfg)
	j := &core.Job{ID: "one", URL: "http://EXAMPLE.com:9000/file"}
	if n := m.allocate(j, &a, 2); n != 4 {
		t.Fatal("unfair share", n)
	}
	a.reserve(j, 4)
	j.URL = "https://example.com/other"
	if n := m.allocate(j, &a, 1); n != 1 {
		t.Fatal("host limit", n)
	}
	m.parked = map[string]string{"one": "parked"}
	j.Allocated = 4
	if n := m.allocate(j, &a, 1); n != 0 {
		t.Fatal("oversubscribed parked GID")
	}
	j.URL = "https://second.example/other"
	if n := m.allocate(j, &a, 1); n != 4 {
		t.Fatal("other host blocked")
	}
	for size, want := range map[int64]int{-1: 1, 0: 1, 1 << 20: 4, 9 << 20: 6, 80 << 20: 8, 1 << 30: 16} {
		if n := core.SuggestedConnections(size, "advertised"); n != want {
			t.Fatal(size, n)
		}
	}
}
