package tui

import (
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"

	"haul/internal/core"
)

func (m *model) commands() []string {
	if m.mode == "settings" {
		u := m.cfg.UI
		return []string{"Theme  " + u.Theme, "Layout  " + u.Layout, fmt.Sprint("Transparent  ", u.TransparentBackground), fmt.Sprint("Reduced motion  ", u.ReducedMotion), fmt.Sprint("ASCII  ", u.ASCII), fmt.Sprint("Mouse  ", u.Mouse), fmt.Sprint("Speed graph  ", u.Graph), fmt.Sprint("Pieces  ", u.Pieces), "Bandwidth  [b]", "Clean temporary media  [c]"}
	}
	var names []string
	for _, name := range m.keys {
		if name != "commands" && strings.Contains(commandLabel(name), strings.ToLower(m.input.Value())) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func commandLabel(action string) string {
	if action == "cancel" {
		return "stop downloads (cancel)"
	}
	return strings.ReplaceAll(action, "_", " ")
}

func (m *model) commandInput(msg tea.Msg, k string) tea.Cmd {
	if m.mode == "settings" && k == "c" {
		m.index = 9
		k = "enter"
	}
	if m.mode == "settings" && k == "b" {
		m.index = 8
		k = "enter"
	}
	names := m.commands()
	switch k {
	case "up":
		m.index = max(0, m.index-1)
	case "down":
		m.index = max(0, min(len(names)-1, m.index+1))
	case "enter":
		if m.index >= len(names) {
			return nil
		}
		if m.mode == "commands" {
			m.mode = ""
			return m.action(m.key(names[m.index]))
		}
		u := &m.cfg.UI
		switch m.index {
		case 0:
			return m.action(m.key("theme"))
		case 1:
			if u.Layout == "compact" {
				u.Layout = "spacious"
			} else {
				u.Layout = "compact"
			}
		case 2:
			u.TransparentBackground = !u.TransparentBackground
		case 3:
			u.ReducedMotion = !u.ReducedMotion
		case 4:
			u.ASCII = !u.ASCII
		case 5:
			u.Mouse = !u.Mouse
		case 6:
			u.Graph = !u.Graph
		case 7:
			u.Pieces = !u.Pieces
		case 9:
			m.pendingSkipped = 0
			return m.requestPreview(core.Request{Op: "preview-cleanup"})
		case 8:
			m.mode = "bandwidth"
			m.index = 0
		}
	default:
		if m.mode == "commands" {
			old := m.input.Value()
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			if old != m.input.Value() {
				m.index = 0
			}
			return cmd
		}
	}
	return nil
}
func (m *model) commandView(h int) []string {
	lines := []string{m.accent("  Settings   [b] Bandwidth  [c] Cleanup")}
	if m.mode == "commands" {
		lines = []string{m.accent("  Find command"), m.input.View()}
	}
	names := m.commands()
	if len(names) == 0 {
		return append(lines, "  No matches")
	}
	for i := max(0, m.index-h+len(lines)+1); i < len(names) && len(lines) < h; i++ {
		label := names[i]
		if m.mode == "commands" {
			label = fit(m.key(label), 10) + commandLabel(label)
		}
		prefix := "  "
		if i == m.index {
			prefix = "> "
		}
		lines = append(lines, m.paint(prefix+label, m.colors.Text, i == m.index, i == m.index))
	}
	return lines
}
