package daemon

import (
	"net/url"
	"strings"

	"haul/internal/core"
)

func sourceHost(j *core.Job) string {
	raw := j.URL
	if j.Candidate != "" {
		raw = j.Candidate
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

type allocation struct {
	remaining, perHost int
	hosts              map[string]int
}

func newAllocation(c core.Config) allocation {
	d := c.Downloads
	return allocation{remaining: d.Budget, perHost: d.PerHost, hosts: map[string]int{}}
}
func (a *allocation) reserve(j *core.Job, n int) {
	a.remaining -= n
	a.hosts[sourceHost(j)] += n
}
func (a *allocation) available(j *core.Job) int {
	return max(0, min(a.remaining, a.perHost-a.hosts[sourceHost(j)]))
}

// Reserve before probing. Paused GIDs retain their original aria2 options.
func (m *manager) allocate(j *core.Job, a *allocation, waiting int) int {
	free := a.available(j)
	if m.parked[j.ID] != "" && j.Allocated > 0 {
		if j.Allocated > free {
			return 0
		}
		return j.Allocated
	}
	n := m.cfg.Downloads.Connections
	if j.MaxConnections > 0 {
		n = j.MaxConnections
	}
	if j.Retries > 0 {
		n = max(1, n>>min(4, j.Retries))
	}
	share := max(1, a.remaining/max(1, waiting))
	return min(free, n, share)
}
