package tui

import (
	tea "charm.land/bubbletea/v2"

	"haul/internal/client"
	"haul/internal/core"
)

var fileActions = []string{"pause", "resume", "cancel", "retry", "restart", "remove", "delete"}
var actionLabels = map[string]string{
	"pause": "Pause", "resume": "Resume", "cancel": "Stop", "retry": "Retry",
	"restart": "Restart", "remove": "Remove record", "delete": "Delete data", "": "Unavailable",
}

type actionChoice struct {
	op, reason string
	ids        []string
	skipped    int
	quick      bool
}

func (m *model) spaceOp() string {
	if m.sidebar {
		if p := m.list(); p != nil {
			if p.Paused {
				return "resume"
			}
			return "pause"
		}
		return ""
	}
	op := ""
	for j := range m.targets() {
		if j.QuickEligible("pause") && j.ActionBlock("pause") == "" {
			return "pause"
		}
		if j.QuickEligible("resume") && j.ActionBlock("resume") == "" {
			op = "resume"
		}
	}
	return op
}

// Capture IDs at menu open so queue updates cannot add new targets.
func (m *model) choice(op string, space bool) actionChoice {
	c := actionChoice{op: op, quick: space}
	for j := range m.targets() {
		if reason := j.ActionBlock(op); reason != "" || space && !j.QuickEligible(op) {
			c.skipped++
			c.reason = reason
			continue
		}
		c.ids = append(c.ids, j.ID)
	}
	if op == "" {
		c.reason = "Nothing to pause or resume"
		for j := range m.targets() {
			if j.State == core.Failed && j.Media == nil {
				c.reason = "Failed download. Press " + m.key("retry") + " to retry without discarding staged data"
				break
			}
		}
	}
	if op == "restart" && len(c.ids)+c.skipped > 1 {
		c.reason = "Select one download at a time"
		c.skipped += len(c.ids)
		c.ids = nil
	}
	return c
}

func (m *model) runChoice(c actionChoice) tea.Cmd {
	if len(c.ids) == 0 {
		m.notice = c.reason
		return nil
	}
	m.mode, m.choices = "", nil
	r := core.Request{Op: c.op, IDs: c.ids, Quick: c.quick}
	if c.op == "retry" {
		for j := range m.targets() {
			if j.State == core.Failed && j.VerifyBytes > 0 {
				if len(c.ids) != 1 {
					m.notice = "Retry one download at a time for network verification"
					return nil
				}
				r.AllowVerification = true
				m.pending, m.mode, m.pendingSkipped = r, "confirm", c.skipped
				m.verifyCost = j.VerifyBytes
				return nil
			}
		}
	}
	switch c.op {
	case "delete", "restart", "remove", "cancel":
		m.mode, m.pendingSkipped, m.index = "confirm", c.skipped, 0
		m.removal = nil
		if c.op == "delete" || c.op == "remove" {
			r.Op, r.Delete, r.ExactIDs = "preview-remove", c.op == "delete", true
			return m.requestPreview(r)
		}
		m.pending = r
		return nil
	}
	return sendSelection(r, c.skipped)
}

func (m *model) requestPreview(r core.Request) tea.Cmd {
	m.removal = nil
	m.mode = "confirm"
	m.index = 0
	m.pending = r
	m.previewSeq++
	seq := m.previewSeq
	return func() tea.Msg {
		res, err := client.Call(r)
		return removalReady{seq, res.Preview, err}
	}
}

func (m *model) previewing() bool {
	return m.pending.Op == "preview-remove" || m.pending.Op == "preview-cleanup"
}
