package core

import (
	"fmt"
	"strings"
	"time"
)

// Phase refines State while a worker is busy. Intent can change before a
// checkpoint arrives, so a pending pause never implies a free slot.
func (j Job) Status() string {
	if j.Phase != "" {
		return j.Phase
	}
	return j.State
}

func (j Job) Explain(p *Playlist, now time.Time) string {
	if j.Removal != "" {
		return "removal pending"
	}
	if j.Phase == "pausing" {
		return "waiting for checkpoint"
	}
	if j.Phase == "stopping" {
		return "stopping after checkpoint"
	}
	if j.Terminal() {
		return ""
	}
	var reasons []string
	if j.Manual {
		reasons = append(reasons, "manual pause")
	}
	if p != nil && p.Paused {
		reasons = append(reasons, "playlist paused")
	}
	if !j.Schedule.Allows(now) {
		reasons = append(reasons, "file schedule "+j.Schedule.String())
	}
	if p != nil && !p.Schedule.Allows(now) {
		reasons = append(reasons, "playlist schedule "+p.Schedule.String())
	}
	if d := j.RetryAt.Sub(now); d > 0 {
		reasons = append(reasons, fmt.Sprintf("retry in %s", d.Truncate(time.Second)+time.Second))
	}
	if j.Hold != "" && j.State == Queued {
		reasons = append(reasons, j.Hold)
	}
	return strings.Join(reasons, ", ")
}

func (j Job) ResumeInfo() string {
	if j.Media != nil {
		return "Media cannot resume, restart extracts the page again"
	}
	method := "compare saved ranges"
	switch {
	case j.Checksum != "":
		method = "SHA-256"
	case j.ETag != "":
		method = "strong ETag"
	case j.LastModified != "":
		method = "date + saved ranges"
	}
	ranges := j.RangeStatus
	if ranges == "" {
		ranges = "unknown"
	}
	return "Ranges " + ranges + " · " + method
}

func (j Job) CheckInfo() string {
	if j.Check.Elapsed == 0 {
		return ""
	}
	return fmt.Sprintf("Checked %s in %s · received %s", Bytes(j.Check.Bytes), j.Check.Elapsed.Round(time.Millisecond), Bytes(j.Check.Received))
}

// SuggestedConnections is an opt-in starting point. aria2 also applies its
// minimum split size and the server's actual range behavior.
func SuggestedConnections(size int64, ranges string) int {
	switch {
	case ranges == "unsupported" || size < 1<<20:
		return 1
	case size < 8<<20:
		return 4
	case size < 64<<20:
		return 6
	case size <= 512<<20:
		return 8
	default:
		return 16
	}
}
