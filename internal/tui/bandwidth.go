package tui

import (
	tea "charm.land/bubbletea/v2"

	"haul/internal/client"
	"haul/internal/core"
)

func limitLabel(n int64) string {
	if n == 0 {
		return "Unlimited"
	}
	return core.Bytes(n) + "/s"
}

type rateRow struct {
	op, label, value, target string
	disabled                 bool
}

// Resolve the captured identities on every snapshot. Queue progress can
// change which download is under the cursor while an editor is open.
func (m *model) rateRows() ([]rateRow, string) {
	b := m.q.Bandwidth
	saved, source := b.Configured, "config"
	if b.Saved != nil {
		saved, source = *b.Saved, "saved"
	}
	live := source
	if b.Temporary {
		live = "temporary"
	}
	playlist := rateRow{"limit-playlist", "Limit per file", "-", "Select a playlist", true}
	file := rateRow{"limit-file", "File", "-", "Select a download", true}
	p := m.q.List(m.ratePlaylist)
	if p != nil {
		playlist = rateRow{"limit-playlist", "Limit per file", limitLabel(p.SpeedLimit), "Playlist  " + core.Clean(p.Name), false}
	}
	note := "Select a download to see its effective limit"
	for _, j := range m.q.Jobs {
		if j.ID != m.rateJob {
			continue
		}
		file = rateRow{"limit-file", "File", limitLabel(j.SpeedLimit), core.Clean(j.Name()), false}
		if j.Media != nil {
			file.value = "Unsupported"
			file.disabled = true
			note = "Media requires unlimited bandwidth"
			break
		}
		n := j.Limit(p)
		reason := ""
		if n > 0 {
			reason = " (file)"
			if p != nil && p.SpeedLimit == n {
				reason = " (playlist)"
			}
		}
		if b.Global > 0 && (n == 0 || b.Global <= n) {
			n = b.Global
			reason = " (global, shared)"
		}
		note = "File ceiling  " + limitLabel(n) + reason
		break
	}
	scale := "Auto"
	if m.graphLimit > 0 {
		scale = limitLabel(m.graphLimit)
	}
	return []rateRow{
		{"limit", "Global now", limitLabel(b.Global), live, false},
		{"limit-save", "Global default", limitLabel(saved), source, false},
		playlist, file,
		{"scale", "Graph scale", scale, "session only", false},
		{"limit-config", "Restore config", limitLabel(b.Configured), "remove saved and temporary limits", false},
	}, note
}

func (m *model) bandwidthInput(msg tea.Msg, k string) tea.Cmd {
	if m.mode == "rate" && k != "enter" {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return cmd
	}
	rows, _ := m.rateRows()
	switch k {
	case "up", "k":
		m.index = max(0, m.index-1)
	case "down", "j":
		m.index = min(len(rows)-1, m.index+1)
	case "enter":
		row := rows[m.index]
		if row.disabled {
			m.notice = "Target unavailable or unsupported"
			return nil
		}
		if m.mode == "bandwidth" {
			m.rateRequest = core.Request{Op: row.op}
			if row.op == "limit-file" {
				m.rateRequest.IDs = []string{m.rateJob}
				m.rateRequest.ExactIDs = true
			}
			if row.op == "limit-playlist" {
				m.rateRequest.Playlist = m.ratePlaylist
			}
			return m.prompt("rate", "")
		}
		if row.op != "limit-config" {
			n, err := core.ParseRate(m.input.Value())
			if err != nil {
				m.notice = err.Error()
				return nil
			}
			m.rateRequest.SpeedLimit = n
		}
		m.mode = "bandwidth"
		if row.op == "scale" {
			m.graphLimit = m.rateRequest.SpeedLimit
			return nil
		}
		r := m.rateRequest
		return func() tea.Msg {
			_, err := client.Call(r)
			return result{err: err, msg: "Bandwidth updated"}
		}
	}
	return nil
}

func (m *model) bandwidthView(w, h int) []string {
	rows, note := m.rateRows()
	row := rows[m.index]
	if m.mode == "rate" {
		title := m.accent("  " + row.label + "  " + row.target)
		if row.op == "limit-config" {
			return []string{title, "  Restore " + row.value + " globally?", "  Enter to apply   Esc back"}
		}
		hint := map[string]string{
			"limit":          "Until daemon restart",
			"limit-save":     "Apply now and after restart",
			"limit-file":     "Saved with this file",
			"limit-playlist": "Each file gets this limit",
			"scale":          "Session only, 0 for auto",
		}[row.op]
		return []string{title, m.input.View(), "  2MiB/s  500KiB/s  8Mbps  0", "  " + hint, "  Current  " + row.value, "  0 clears the limit"}
	}
	lines := []string{m.accent("  Bandwidth")}
	if w < 52 {
		lines = append(lines, "  "+row.target, m.muted("  "+note))
	} else if h >= 9 {
		lines = append(lines, m.muted("  "+note), "")
	}
	start := max(0, m.index-h+len(lines)+1)
	for i := start; i < len(rows) && len(lines) < h; i++ {
		r := rows[i]
		prefix := "  "
		if i == m.index {
			prefix = "> "
		}
		label := prefix + fit(r.label, 16) + fit(r.value, 15) + r.target
		if r.disabled {
			lines = append(lines, m.muted(label))
		} else {
			lines = append(lines, m.paint(label, m.colors.Text, i == m.index, i == m.index))
		}
	}
	if h > len(lines)+2 {
		lines = append(lines, "", m.muted("  Global bandwidth is shared. The lower file or playlist limit wins."), m.muted("  Enter a new rate or 0 to clear. Graph scale affects display only."))
	}
	return lines
}
