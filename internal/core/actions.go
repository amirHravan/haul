package core

import "fmt"

type ActionCounts struct {
	Applied, Skipped, Failed int
}

func (r Response) Counts() ActionCounts {
	var c ActionCounts
	for _, result := range r.Results {
		switch result.Status {
		case Applied:
			c.Applied++
		case Skipped:
			c.Skipped++
		default:
			c.Failed++
		}
	}
	return c
}

func (c ActionCounts) String() string {
	return fmt.Sprintf("%d applied, %d skipped, %d failed", c.Applied, c.Skipped, c.Failed)
}

// ActionBlock reports why a file action is unavailable. The daemon also
// checks for writers still checkpointing after a stop.
func (j *Job) ActionBlock(op string) string {
	if j.Media != nil && (op == "pause" && j.State == Active || op == "resume" && j.State == Cancelled || op == "retry" && j.State == Failed) {
		return "media cannot resume, use stop or explicit restart"
	}
	switch op {
	case "pause":
		if j.Terminal() || j.Manual {
			return "select an unfinished download without a manual pause"
		}
	case "resume":
		if j.State != Cancelled && (j.Terminal() || !j.Manual) {
			return "select a manually paused or stopped download"
		}
	case "cancel":
		if j.Terminal() && j.State != Failed {
			return "select an unfinished download that is not stopped"
		}
	case "retry":
		if j.State != Failed {
			return "select a failed download"
		}
	case "restart":
		if j.State == Completed || j.State == Publishing || j.State == Active {
			return "pause the unfinished download first"
		}
	case "remove", "delete":
		if j.State == Publishing {
			return "pause before removing a download"
		}
	default:
		return "unknown file action"
	}
	return ""
}

// QuickEligible restricts Space and tray actions to running, ready or manually held jobs.
func (j *Job) QuickEligible(op string) bool {
	if op == "pause" {
		return j.State == Active || j.State == Queued
	}
	return op == "resume" && j.State != Cancelled
}

// Lines is shared by both confirmation interfaces. Quoting paths makes
// whitespace, terminal control sequences and embedded newlines unambiguous.
func (p RemovalPreview) Lines() []string {
	if p.Cleanup {
		var total int64
		for _, item := range p.Items {
			total += item.Done
		}
		lines := []string{"Clean temporary media", fmt.Sprintf("%s reclaimable (%d files)", Bytes(total), len(p.Items)), "Keep completed files and history"}
		for _, item := range p.Items {
			lines = append(lines, fmt.Sprintf("%s  %q", Bytes(item.Done), item.Path))
		}
		return lines
	}
	title, stage := "Remove records, keep data", "Keep stage"
	if p.Delete {
		title, stage = "Delete data and records", "Delete stage"
	}
	var n int
	var done int64
	for _, item := range p.Items {
		if item.Reason == "" {
			n++
			done += item.Done
		}
	}
	lines := []string{title, fmt.Sprintf("%d of %d selected · %d known bytes", n, len(p.Items), done)}
	for _, item := range p.Items {
		size := fmt.Sprintf("%d bytes saved", item.Done)
		if item.Total > 0 {
			size = fmt.Sprintf("%d of %d bytes saved", item.Done, item.Total)
		}
		lines = append(lines, fmt.Sprintf("%s  %s  %s", item.ID, item.State, size))
		if item.Path != "" {
			lines = append(lines, fmt.Sprintf("Destination %q", item.Path))
		}
		if item.Reason != "" {
			lines = append(lines, "Skip · "+Clean(item.Reason))
		} else if item.Stage != "" {
			lines = append(lines, fmt.Sprintf("%s %q", stage, item.Stage))
		}
	}
	return lines
}
