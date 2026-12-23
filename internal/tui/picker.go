package tui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	lip "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"haul/internal/core"
)

// Prefer contiguous filename matches, then compact subsequences. Never search
// signed query strings, even though the private queue contains the full URL.
func fuzzyScore(text, query string) int {
	if i := strings.Index(text, query); i >= 0 {
		return 1000 - min(i, 300)
	}
	rest := query
	start, last := -1, -1
	for i, r := range text {
		if rest == "" {
			break
		}
		want, n := utf8.DecodeRuneInString(rest)
		if r != want {
			continue
		}
		if start < 0 {
			start = i
		}
		last = i
		rest = rest[n:]
	}
	if rest != "" {
		return 0
	}
	return 600 - min(599, last-start+start/2)
}

func searchScore(j *core.Job, terms []string) int {
	name := strings.ToLower(j.Name())
	var other string
	total := 0
	for _, term := range terms {
		n := fuzzyScore(name, term)
		if n == 0 {
			if other == "" {
				raw, _, _ := strings.Cut(j.URL, "?")
				raw, _, _ = strings.Cut(raw, "#")
				other = strings.ToLower(j.Playlist + " " + j.ID + " " + raw)
			}
			n = fuzzyScore(other, term)
			if n == 0 {
				return 0
			}
		} else {
			n += 1100
		}
		total += n
	}
	return total
}

type pickerState struct {
	search, filter, id string
	sidebar            bool
	suggestions        []string
	suggestion         int
}

func (m *model) openPicker(mode string) tea.Cmd {
	m.picker = pickerState{search: m.search, filter: m.filter, sidebar: m.sidebar}
	if j := m.current(); j != nil {
		m.picker.id = j.ID
	}
	return m.pickerPrompt(mode)
}

func (m *model) pickerPrompt(mode string) tea.Cmd {
	value := m.search
	if mode == "filter" {
		value = m.filter
	}
	cmd := m.prompt(mode, value)
	m.input.Prompt = m.symbol("  ❯ ", "  > ")
	if mode == "filter" {
		m.input.Placeholder = "paused .zip @music >10MiB"
	} else {
		m.input.Placeholder = "Filename, playlist, host or ID"
	}
	m.input.CursorEnd()
	m.updateSuggestions()
	return cmd
}

func filterPrefix(value string) (string, string) {
	i := strings.LastIndexFunc(value, unicode.IsSpace)
	if i < 0 {
		return "", value
	}
	_, size := utf8.DecodeRuneInString(value[i:])
	return value[:i+size], value[i+size:]
}

func (m *model) updateSuggestions() {
	m.picker.suggestions = nil
	m.picker.suggestion = 0
	if m.mode != "filter" {
		return
	}
	before, part := filterPrefix(strings.ToLower(m.input.Value()))
	used := strings.Fields(before)
	seen := map[string]bool{}
	add := func(value string) {
		if value == "" || seen[value] || slices.Contains(used, value) || !strings.HasPrefix(value, part) {
			return
		}
		seen[value] = true
		m.picker.suggestions = append(m.picker.suggestions, value)
	}
	terms := strings.Fields(strings.ToLower(m.search))
	p := m.list()
	available := map[string]bool{}
	var facets []string
	for _, j := range m.q.Jobs {
		if p != nil && j.Playlist != p.Name || p == nil && m.section > 0 && j.State != states[m.section] {
			continue
		}
		if before != "" && !matches(j, before) || len(terms) > 0 && searchScore(j, terms) == 0 {
			continue
		}
		available[j.State] = true
		for _, value := range []string{filepath.Ext(j.Name()), "@" + j.Playlist} {
			if value == "" || value == "@" || strings.ContainsAny(value, " \t") {
				continue
			}
			value = strings.ToLower(value)
			if !available[value] {
				facets = append(facets, value)
				available[value] = true
			}
		}
	}
	for _, state := range states[1:] {
		if available[state] {
			add(state)
		}
	}
	for _, facet := range facets {
		add(facet)
	}
	for _, size := range []string{">10MiB", ">100MiB", ">1GiB", "<10MiB"} {
		add(strings.ToLower(size))
	}
}

func (m *model) previewQuery() {
	value := strings.TrimSpace(m.input.Value())
	if m.mode == "filter" {
		before, part := filterPrefix(m.input.Value())
		if part != "" && len(m.picker.suggestions) > 0 && (m.picker.suggestion > 0 || !slices.Contains(m.picker.suggestions, strings.ToLower(part))) {
			value = before + m.picker.suggestions[m.picker.suggestion]
		}
		m.filter = value
	} else {
		m.search = value
	}
	m.refresh()
	m.cursor = 0
}

func (m *model) pickerInput(msg tea.Msg, k string) tea.Cmd {
	switch k {
	case "esc":
		m.mode = ""
		m.search, m.filter, m.sidebar = m.picker.search, m.picker.filter, m.picker.sidebar
		m.refresh()
		for i, j := range m.rows {
			if j.ID == m.picker.id {
				m.cursor = i
				break
			}
		}
	case "enter":
		if len(m.rows) == 0 {
			m.notice = "No matches. Edit the query or press Esc"
			return nil
		}
		m.mode = ""
		m.sidebar = false
	case "ctrl+f":
		if m.mode == "search" {
			return m.pickerPrompt("filter")
		}
		return m.pickerPrompt("search")
	case "up", "ctrl+p":
		m.cursor = max(0, m.cursor-1)
	case "down", "ctrl+n":
		m.cursor = max(0, min(len(m.rows)-1, m.cursor+1))
	case "ctrl+u":
		m.input.Reset()
		m.updateSuggestions()
		m.previewQuery()
	case "tab", "shift+tab", "ctrl+j", "ctrl+k":
		if m.mode != "filter" || len(m.picker.suggestions) == 0 {
			return nil
		}
		if k == "tab" {
			before, _ := filterPrefix(m.input.Value())
			m.input.SetValue(before + m.picker.suggestions[m.picker.suggestion] + " ")
			m.input.CursorEnd()
			m.updateSuggestions()
		} else {
			delta := -1
			if k == "ctrl+j" {
				delta = 1
			}
			n := len(m.picker.suggestions)
			m.picker.suggestion = (m.picker.suggestion + n + delta) % n
		}
		m.previewQuery()
	default:
		old := m.input.Value()
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		if old != m.input.Value() {
			m.updateSuggestions()
			m.previewQuery()
		}
		return cmd
	}
	return nil
}

func (m *model) pickerView(w, h int) []string {
	label, other := "Find downloads", m.filter
	if m.mode == "filter" {
		label, other = "Filter downloads", m.search
	}
	n := m.cursor + 1
	if len(m.rows) == 0 {
		n = 0
	}
	title := fmt.Sprintf("  %s   %d/%d", label, n, len(m.rows))
	if other != "" {
		title += "   " + other
	}
	lines := []string{m.accent(title), m.input.View()}
	if m.mode == "filter" && h >= 5 {
		hint := "  State  .ext  @playlist  >10MiB"
		if opts := m.picker.suggestions; len(opts) > 0 {
			i := m.picker.suggestion
			hint = "  Tab " + m.accent(opts[i]) + "   " + m.muted(strings.Join(opts[i+1:min(len(opts), i+5)], "   "))
		}
		lines = append(lines, hint)
	}
	if len(m.rows) == 0 {
		return append(lines, "  No matches", m.muted("  Ctrl+U clears the query"))
	}
	split := w >= 78 && h >= 9
	left := w
	if split {
		left = w * 55 / 100
	}
	if h >= 7 {
		header := m.muted(fit("  Results  "+strings.Repeat(m.symbol("─", "-"), max(0, left-13)), left))
		if split {
			header += m.muted("   Preview  " + strings.Repeat(m.symbol("─", "-"), max(0, w-left-14)))
		}
		lines = append(lines, header)
	}
	room := h - len(lines)
	start := max(0, min(m.cursor-room/2, len(m.rows)-room))
	var preview []string
	if split {
		j := m.current()
		text := ansi.Hardwrap(core.Clean(j.Name()), w-left-4, true)
		preview = []string{m.accent(j.Status() + "   " + j.Percent()), ""}
		for _, part := range strings.Split(text, "\n") {
			preview = append(preview, part)
		}
		size := "?"
		if j.Total > 0 {
			size = core.Bytes(j.Total)
		}
		preview = append(preview, "", core.Bytes(j.Done)+" / "+size, core.Bytes(j.Speed)+"/s   ETA "+j.ETA())
		if j.Playlist != "" {
			preview = append(preview, "Playlist  "+j.Playlist)
		}
		preview = append(preview, m.muted(core.Clean(filepath.Dir(j.Path))), m.muted(j.ID))
	}
	for i := 0; i < room; i++ {
		line := ""
		if a := start + i; a < len(m.rows) {
			j := m.rows[a]
			prefix := "  "
			if a == m.cursor {
				prefix = m.symbol("› ", "> ")
			}
			if m.selected[j.ID] {
				prefix = m.symbol("◆ ", "* ")
			}
			tail := fmt.Sprintf(" %4s ", j.Percent())
			if left >= 54 {
				tail = fmt.Sprintf(" %-11s", j.Status()) + tail
			}
			chosen := a == m.cursor
			name := m.highlightName(core.Clean(j.Name()), left-2-lip.Width(tail), chosen)
			line = m.paint(prefix, m.colors.Active, true, chosen) + name + m.paint(tail, m.color(j.State), false, chosen)
		}
		if split {
			line = fit(line, left) + m.muted(m.symbol(" │ ", " | "))
			if i < len(preview) {
				line += preview[i]
			}
		}
		lines = append(lines, line)
	}
	return lines
}

// Only style visible rows. Keep a late match in view when filenames share a
// long prefix, and use display cells for clipping wide characters.
func (m *model) highlightName(name string, width int, chosen bool) string {
	terms := strings.Fields(strings.ToLower(m.search))
	if len(terms) == 0 {
		return m.paint(fit(name, width), m.colors.Text, chosen, chosen)
	}
	text := []rune(name)
	lower := strings.ToLower(name)
	hits := make([]bool, len(text))
	for _, term := range terms {
		if at := strings.Index(lower, term); at >= 0 {
			start := utf8.RuneCountInString(lower[:at])
			for i := start; i < start+utf8.RuneCountInString(term); i++ {
				hits[i] = true
			}
			continue
		}
		if fuzzyScore(lower, term) == 0 {
			continue
		}
		rest := term
		for i, r := range text {
			if rest == "" {
				break
			}
			next, n := utf8.DecodeRuneInString(rest)
			if unicode.ToLower(r) == next {
				hits[i] = true
				rest = rest[n:]
			}
		}
	}
	var out strings.Builder
	start := 0
	if first := slices.Index(hits, true); first >= 0 && lip.Width(string(text[:first])) >= width-6 {
		start = max(0, first-4)
		out.WriteString(m.paint(m.symbol("…", "..."), m.colors.Muted, false, chosen))
	}
	for start < len(text) {
		end := start + 1
		for end < len(text) && hits[start] == hits[end] {
			end++
		}
		color := m.colors.Text
		if hits[start] {
			color = m.colors.Active
		}
		out.WriteString(m.paint(string(text[start:end]), color, hits[start], chosen))
		start = end
	}
	return fit(out.String(), width)
}
