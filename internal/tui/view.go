package tui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	lip "charm.land/lipgloss/v2"
	"github.com/BurntSushi/toml"
	"github.com/charmbracelet/x/ansi"

	"haul/internal/core"
)

type palette struct{ Active, Paused, Completed, Failed, Selected, Muted, Text, Background string }

func theme(name string) (palette, error) {
	presets := map[string]palette{
		"dark":       {"#49dfc1", "#f5c177", "#a6da95", "#ff838f", "#20364c", "#8699b3", "#dce8f8", "#111924"},
		"light":      {"#00695e", "#8a5200", "#2c6c14", "#aa2233", "#cce5f5", "#51647a", "#14243b", "#f5f8fc"},
		"catppuccin": {"#89dceb", "#fab387", "#a6e3a1", "#f38ba8", "#45475a", "#a6adc8", "#cdd6f4", "#1e1e2e"},
		"mono":       {},
	}
	if p, ok := presets[name]; ok {
		return p, nil
	}
	p := presets["dark"]
	if filepath.Base(name) != name {
		return p, fmt.Errorf("theme must be a name")
	}
	_, e := toml.DecodeFile(filepath.Join(core.Dir("CONFIG"), "themes", name+".toml"), &p)
	return p, e
}
func fit(s string, w int) string {
	if w < 1 {
		return ""
	}
	s = ansi.Truncate(s, w, "")
	return s + strings.Repeat(" ", max(0, w-lip.Width(s)))
}
func center(s string, w int) string { return strings.Repeat(" ", max(0, (w-lip.Width(s))/2)) + s }
func (m *model) paint(s, fg string, bold, selected bool) string {
	st := lip.NewStyle().Bold(bold)
	if fg != "" {
		st = st.Foreground(lip.Color(fg))
	}
	if selected {
		if m.colors.Selected != "" {
			st = st.Background(lip.Color(m.colors.Selected))
		} else {
			st = st.Reverse(true)
		}
	}
	return st.Render(s)
}
func (m *model) accent(s string) string { return m.paint(s, m.colors.Active, true, false) }
func (m *model) muted(s string) string  { return m.paint(s, m.colors.Muted, false, false) }
func (m *model) key(action string) string {
	for k, a := range m.keys {
		if a == action {
			return k
		}
	}
	return "unbound"
}
func (m *model) symbol(u, a string) string {
	if m.cfg.UI.ASCII {
		return a
	}
	return u
}
func (m *model) rule(w int) string { return m.muted(strings.Repeat(m.symbol("─", "-"), max(w, 0))) }
func (m *model) color(state string) string {
	switch state {
	case core.Active:
		return m.colors.Active
	case core.Paused, core.Retrying:
		return m.colors.Paused
	case core.Completed:
		return m.colors.Completed
	case core.Failed:
		return m.colors.Failed
	}
	return m.colors.Text
}
func (m *model) graph(id string, n int) string {
	h := m.history[id]
	if len(h) == 0 || n < 1 {
		return ""
	}
	top := m.graphLimit
	if top == 0 {
		top = max(1, slices.Max(h[max(0, len(h)-5):]))
	}
	label := strings.Replace(core.Bytes(top), ".0 ", " ", 1) + "/s "
	if len(label)+6 < n {
		label = "scale " + label
	}
	if len(label) >= n {
		label = ""
	}
	cols := min(n-len(label), len(h))
	chars := []rune(m.symbol("▁▂▃▄▅▆▇█", "._-+=*#@"))
	var b strings.Builder
	// Bucket the full window. Preserve spikes when columns are scarce.
	for i := range cols {
		v := slices.Max(h[i*len(h)/cols : (i+1)*len(h)/cols])
		switch {
		case v < 0:
			b.WriteByte(' ')
		case v > top:
			b.WriteString(m.symbol("↑", "^"))
		default:
			b.WriteRune(chars[int(float64(v)/float64(top)*7)])
		}
	}
	return m.muted(label) + m.accent(b.String())
}
func (m *model) bar(j *core.Job, n int) string {
	filled := 0
	if j.Total > 0 {
		filled = min(n, int(float64(n)*float64(j.Done)/float64(j.Total)))
	}
	if j.State == core.Completed {
		filled = n
	}
	return strings.Repeat(m.symbol("━", "#"), filled) + strings.Repeat(m.symbol("╌", "."), n-filled)
}
func (m *model) pieces(j *core.Job, w int) string {
	chars := []rune(m.symbol("·░▒▓█", ".:=+#"))
	var b strings.Builder
	for _, v := range j.Pieces {
		if v >= '0' && v <= '4' {
			b.WriteRune(chars[v-'0'])
		}
	}
	if b.Len() == 0 {
		return "Waiting for piece data"
	}
	// Keep the complete file visible even at narrow widths.
	data := []rune(b.String())
	if len(data) <= w {
		return string(data)
	}
	var small strings.Builder
	for i := 0; i < w; i++ {
		small.WriteRune(data[i*len(data)/w])
	}
	return small.String()
}
func (m *model) side(w, h int) []string {
	p := m.colors
	counts := map[string]int{}
	for _, j := range m.q.Jobs {
		counts[j.State]++
		counts["@"+j.Playlist]++
	}
	title := func(s string) string { return m.muted("  " + s) }
	lines := []string{title("LIBRARY")}
	focus := 1
	for i := 0; i < len(states)+len(m.q.Lists); i++ {
		var name string
		var count int
		if i < len(states) {
			name = states[i]
			count = counts[name]
			if i == 0 {
				count = len(m.q.Jobs)
			} else {
				name = strings.ToUpper(name[:1]) + name[1:]
			}
		} else {
			if i == len(states) {
				lines = append(lines, "", title("PLAYLISTS"))
			}
			list := m.q.Lists[i-len(states)]
			name = list.Name
			count = counts["@"+name]
			if list.Paused {
				name = "|| " + name
			}
		}
		prefix := "  "
		fg := p.Text
		if i == m.section {
			prefix = m.symbol("› ", "> ")
			focus = len(lines)
			fg = p.Active
		}
		row := prefix + fit(name, w-7) + fmt.Sprintf("%4d", count)
		lines = append(lines, m.paint(fit(row, w), fg, i == m.section, m.sidebar && i == m.section))
	}
	if len(m.q.Lists) == 0 {
		lines = append(lines, "", title("PLAYLISTS"), m.muted("  "+m.key("playlist")+"  New playlist"))
	}
	start := max(0, focus-h+1)
	return lines[start:]
}
func (m *model) row(j *core.Job, w int, chosen bool) string {
	name, progress, status, speed, eta := "FILE", "DONE", "STATUS", "SPEED", "ETA"
	lead := "  "
	color := m.colors.Muted
	bar := ""
	if j != nil {
		name = j.Name()
		progress = j.Percent()
		status = j.Status()
		speed = "--"
		eta = j.ETA()
		color = m.color(status)
		if j.Speed > 0 {
			speed = core.Bytes(j.Speed) + "/s"
		}
		if m.selected[j.ID] {
			lead = m.symbol("◆ ", "* ")
		} else if chosen {
			lead = m.symbol("› ", "> ")
		}
	}
	tail := fmt.Sprintf("  %4s  %-11s", progress, status)
	if w >= 54 {
		tail += fmt.Sprintf(" %13s", speed)
	}
	if w >= 68 {
		tail += fmt.Sprintf(" %7s", eta)
	}
	if w >= 76 {
		if j != nil {
			bar = m.bar(j, 12)
		}
		tail = fit(bar, 12) + tail
	}
	line := lead + fit(name, w-3-lip.Width(tail)) + tail + " "
	return m.paint(fit(line, w), color, chosen, chosen && !m.sidebar)
}
func (m *model) detail(j *core.Job, w int) []string {
	left := "?"
	if j.Total > 0 {
		left = core.Bytes(max(0, j.Total-j.Done))
	}
	total := "?"
	if j.Total > 0 || j.State == core.Completed {
		total = core.Bytes(j.Total)
	}
	info := fmt.Sprintf("  %s / %s    %s left    ETA %s", core.Bytes(j.Done), total, left, j.ETA())
	allocated := j.Allocated
	if allocated == 0 {
		allocated = m.cfg.Downloads.Connections
	}
	controls := fmt.Sprintf("  Connections %d/%d    Retries %d/%d    Total %s/s", j.Connections, allocated, j.Retries, m.cfg.Retry.Attempts, core.Bytes(j.Speed))
	lines := []string{m.rule(w), m.accent("  "+core.Clean(j.Name())) + m.muted("   "+j.ID), info, m.muted(controls)}
	lines = append(lines, "  Destination  "+core.Clean(j.Path))
	if reason := j.Explain(m.q.List(j.Playlist), time.Now()); reason != "" {
		lines = append(lines, m.muted("  "+reason))
	}
	if j.State == core.Retrying {
		lines = append(lines, m.muted("  Next attempt   "+j.RetryAt.Local().Format("15:04:05")))
	}
	if j.Problem != "" {
		problem := core.Clean(j.Problem)
		if strings.ContainsAny(problem, "?@") || strings.Contains(problem, "://") {
			problem = "Transfer failed"
		}
		hint := recoveryHint(problem)
		if strings.Contains(problem, "missing partial data or checkpoint") {
			hint = "Press " + m.key("retry") + " to check saved data. Restart discards it."
		}
		if j.VerifyBytes > 0 {
			hint = "Press " + m.key("retry") + " to review network cost. Esc keeps the data."
		}
		if j.Media != nil {
			hint = "Check the page and format before restarting."
		}
		lines = append(lines, m.paint("  "+problem, m.color(j.State), false, false), "  "+hint)
	}
	if v := j.CheckInfo(); v != "" {
		lines = append(lines, "  "+v)
	}
	lines = append(lines, m.muted("  Resume   "+j.ResumeInfo()))
	if h := m.history[j.ID]; len(h) > 0 {
		var sum, count int64
		for _, s := range h {
			if s >= 0 {
				sum += s
				count++
			}
		}
		lines = append(lines, fmt.Sprintf("  Average %s/s   Peak %s/s   (%ds)", core.Bytes(sum/max(1, count)), core.Bytes(slices.Max(h)), len(h)))
	}
	if events := m.events[j.ID]; len(events) > 0 {
		lines = append(lines, "  Events  "+strings.Join(events[max(0, len(events)-2):], " > "))
	}
	if j.State == core.Active && len(j.Rates) > 0 {
		lines = append(lines, rateLines(j.Rates, w)...)
	}
	if j.Schedule.String() != "" {
		lines = append(lines, "  Schedule   "+j.Schedule.String())
	}
	if m.cfg.UI.Pieces && j.Pieces != "" {
		lines = append(lines, m.muted("  Pieces     ")+m.accent(m.pieces(j, w-15)))
	}
	if m.cfg.UI.Graph && !m.cfg.UI.ReducedMotion && j.State == core.Active {
		lines = append(lines, m.muted("  Speed history  ")+m.graph(j.ID, w-18))
	}
	return lines
}
func (m *model) mainPane(w, h int) []string {
	name := ""
	if p := m.list(); p != nil {
		name = fmt.Sprintf("%s   parallel %d   %s", p.Name, p.Parallel, p.Schedule)
	} else {
		name = states[m.section]
	}
	title := "  " + name + fmt.Sprintf("  (%d)", len(m.rows))
	lines := []string{m.accent(title) + m.muted("    "+sorts[m.sort])}
	if m.search != "" || m.filter != "" {
		lines = append(lines, m.muted("  / "+m.search+"    filter "+m.filter+"   esc clear"))
	}
	lines = append(lines, "", m.row(nil, w, false))
	if len(m.rows) == 0 {
		label := "No matching downloads"
		hint := "Esc clears search and filters"
		if len(m.q.Jobs) == 0 {
			label = "Your queue is empty"
			hint = m.key("add") + "  Add URL      " + m.key("bulk_add") + "  Bulk import"
		}
		for len(lines) < h/2-1 {
			lines = append(lines, "")
		}
		lines = append(lines, center(m.accent(label), w), "", center(m.muted(hint), w))
		return lines
	}
	var details []string
	if m.details && h >= 12 && w >= 42 {
		details = m.detail(m.current(), w)
		details = details[:min(len(details), h-len(lines)-2)]
	}
	room := max(1, h-len(lines)-len(details))
	spacious := m.cfg.UI.Layout == "spacious" && room >= 3
	if spacious {
		room = (room + 1) / 2
	}
	start := max(0, min(m.cursor-room+1, len(m.rows)-room))
	for i := start; i < min(len(m.rows), start+room); i++ {
		if spacious && i != start {
			lines = append(lines, "")
		}
		lines = append(lines, m.row(m.rows[i], w, i == m.cursor))
	}
	for len(lines)+len(details) < h {
		lines = append(lines, "")
	}
	return append(lines, details...)
}
func (m *model) dashboard(w, h int) []string {
	left := 0
	if w >= 82 {
		left = 22
	}
	if left == 0 && m.sidebar {
		return m.side(w, h)
	}
	lines := m.mainPane(w-left, h)
	if left == 0 {
		return lines
	}
	side := m.side(left-2, h)
	var rows []string
	for i := 0; i < h; i++ {
		a, b := "", ""
		if i < len(side) {
			a = side[i]
		}
		if i < len(lines) {
			b = lines[i]
		}
		rows = append(rows, fit(a, left-2)+m.muted(m.symbol(" │", " |"))+b)
	}
	return rows
}
func (m *model) removalLines(w int) []string {
	var lines []string
	for _, line := range m.removal.Lines() {
		lines = append(lines, strings.Split(ansi.Hardwrap(line, max(1, w-2), true), "\n")...)
	}
	return lines
}

func (m *model) dialogView(w, h int) []string {
	var lines []string
	switch m.mode {
	case "search", "filter":
		return m.pickerView(w, h)
	case "extract":
		return []string{"  Checking formats..."}
	case "formats":
		return m.formatView(h)
	case "rate", "bandwidth":
		return m.bandwidthView(w, h)
	case "commands", "settings":
		return m.commandView(h)
	case "help":
		lines = []string{m.accent("  Keyboard shortcuts"), ""}
		actions := []string{"commands", "settings", "media", "add", "bulk_add", "actions", "pause_resume", "search", "filter", "sort", "schedule", "playlist", "edit_playlist", "retry", "restart", "cancel", "remove", "delete", "select", "select_all", "details", "move_up", "move_down", "theme", "reload", "switch", "left", "right", "up", "down", "first", "last", "quit"}
		offset := min(m.index, max(0, len(actions)-h+2))
		for _, a := range actions[offset:] {
			lines = append(lines, "   "+m.accent(fit(m.key(a), 11))+strings.ReplaceAll(a, "_", " "))
		}
	case "actions":
		lines = []string{m.accent("  Action        Eligible Skipped")}
		for i := max(0, m.index-h+2); i < len(m.choices); i++ {
			c := m.choices[i]
			prefix := "  "
			if i == m.index {
				prefix = "> "
			}
			row := fmt.Sprintf("%s%-13s %7d %7d", prefix, actionLabels[c.op], len(c.ids), c.skipped)
			lines = append(lines, m.paint(row, m.colors.Text, i == m.index, i == m.index))
		}
	case "confirm":
		if m.previewing() {
			if m.removal == nil {
				return []string{m.muted("  Checking files…")}
			}
			rows := m.removalLines(w)
			lines = []string{m.accent("  " + rows[0])}
			rows = rows[1:]
			start := min(m.index, max(0, len(rows)-h+1))
			for _, row := range rows[start:min(len(rows), start+h-1)] {
				lines = append(lines, "  "+row)
			}
			return lines
		}
		if m.pending.AllowVerification {
			return []string{m.accent("  Download " + core.Bytes(m.verifyCost) + " again?"), "  Compare saved data online, then continue.", "  Esc keeps this job stopped."}
		}
		action := map[string]string{"restart": "Discard partial data and start over", "cancel": "Stop and keep partial data"}[m.pending.Op]
		lines = []string{"", m.accent("  " + action + "?"), "", fmt.Sprintf("  %d selected    y confirm    n back", len(m.pending.IDs))}
	case "review":
		n := 0
		for _, o := range m.preview {
			if o.selected {
				n++
			}
		}
		dir := m.pending.Directory
		if dir == "" {
			dir = m.cfg.Downloads.Directory
			if p := m.q.List(m.pending.Playlist); p != nil && p.Directory != "" {
				dir = p.Directory
			}
		}
		lines = []string{m.accent(fmt.Sprintf("  Review downloads   %d / %d selected", n, len(m.preview))), "  d  " + core.Clean(dir), "  p  Playlist  " + m.pending.Playlist + "     S  Schedule  " + m.pending.Schedule.String(), "", m.muted("  Space skip/include  j/k move  i probe  Enter enqueue")}
		if len(m.preview) > 0 && m.preview[m.index].report != "" {
			lines = append(lines, strings.Split(ansi.Hardwrap(m.preview[m.index].report, w, true), "\n")...)
		}
		if len(lines) >= h {
			lines = lines[len(lines)-h+1:]
		}
		start := max(0, m.index-h+len(lines)+1)
		for i := start; i < len(m.preview) && len(lines) < h; i++ {
			o := m.preview[i]
			label := "[ ]"
			if o.selected {
				label = "[x]"
			}
			if o.issue != "" {
				label = o.issue
			}
			lines = append(lines, m.paint(fit("  "+label+"  "+reviewName(o.url), w), m.colors.Text, false, i == m.index))
		}
	default:
		titles := map[string]string{"media": "Media page", "url": "Add URL", "bulk": "Bulk import", "schedule": "Schedule", "when": "Schedule downloads", "playlist": "Create playlist", "edit": "Edit playlist", "choose": "Choose playlist", "dir": "Destination"}
		hints := map[string]string{"media": "Ctrl+Y Zen off   Paste a media or YouTube playlist URL", "url": "Paste an HTTP or HTTPS URL", "bulk": "One URL per line    ctrl+s review", "schedule": "YYYY-MM-DD HH:MM  /  mon,tue 23:00-06:00  /  02:00-07:00  /  off", "playlist": "Name | parallel downloads | directory   (last two optional)", "dir": "Absolute path or ~/Downloads"}
		hints["edit"] = hints["playlist"]
		hints["when"] = hints["schedule"]
		var names []string
		for _, p := range m.q.Lists {
			names = append(names, p.Name)
		}
		if m.mode == "media" && m.pending.Op == "add-zen" {
			hints["media"] = "Ctrl+Y Zen on   YouTube only"
		}
		hints["choose"] = "Enter a name or leave blank    " + strings.Join(names, ", ")
		lines = []string{"", m.accent("  " + titles[m.mode]), m.muted("  " + hints[m.mode]), ""}
		lines = append(lines, strings.Split(m.input.View(), "\n")...)
	}
	return lines
}
func (m *model) View() tea.View {
	w, h := m.width, m.height
	if w < 32 || h < 8 {
		v := tea.NewView(fit("Resize terminal to 32 x 8", w))
		v.AltScreen = true
		return v
	}
	var speed int64
	active, queued := 0, 0
	for _, j := range m.q.Jobs {
		switch j.State {
		case core.Active:
			speed += j.Speed
			active++
		case core.Queued:
			queued++
		}
	}
	head := m.accent(m.symbol("  ↓ HAUL", "  > HAUL")) + "    " + m.accent(core.Bytes(speed)+"/s") + m.muted(fmt.Sprintf("    %d active    %d queued", active, queued))
	if len(m.selected) > 0 && m.mode != "bandwidth" && m.mode != "rate" {
		n := m.visibleMarks()
		head = m.accent(fmt.Sprintf("  Marks %d visible %d hidden", n, len(m.selected)-n)) + "  " + head
	} else if m.cfg.UI.Graph && !m.cfg.UI.ReducedMotion && w > 60 && (active > 0 || slices.ContainsFunc(m.history[""], func(n int64) bool { return n > 0 })) {
		graph := m.graph("", min(w-55, 44))
		head = fit(head, w-lip.Width(graph)-2) + graph
	}
	foot := "  "
	body := h - 4
	var rows []string
	if m.mode != "" {
		rows = m.dialogView(w, body)
		foot = m.muted("  Esc back    Enter accept")
		if m.mode == "search" {
			foot = m.muted("  Enter select  Esc cancel  Ctrl+N/P move  Ctrl+F filter  Ctrl+U clear")
		}
		if m.mode == "filter" {
			foot = m.muted("  Tab add  Enter apply  Esc back  Ctrl+J/K suggest  Up/Down move  Ctrl+F find")
		}
		if m.mode == "commands" || m.mode == "settings" || m.mode == "bandwidth" {
			foot = m.muted("  Up/Down  Enter  Esc back")
		}
		if m.mode == "review" {
			foot = m.muted("  Space skip  Enter add  Esc back")
		}
		if m.mode == "actions" {
			foot = m.muted("  j/k move  Enter act  Esc back")
		}
		if m.mode == "help" {
			foot = m.muted("  j/k scroll    Esc back")
		}
		if m.mode == "confirm" {
			foot = m.muted("  y confirm    n cancel")
			if m.previewing() {
				foot = m.muted("  j/k scroll  Esc back")
				if m.removal != nil && m.removal.Key != "" {
					foot = m.muted("  y confirm  n back  j/k scroll")
				}
			}
		}
		if m.mode == "bulk" {
			foot = m.muted("  ctrl+s review    Esc back")
		}
	} else {
		rows = m.dashboard(w, body)
		labels := map[string]string{"commands": "Commands", "cancel": "Stop", "add": "Add", "bulk_add": "Bulk", "actions": "Actions", "pause_resume": actionLabels[m.spaceOp()], "search": "Search", "filter": "Filter", "help": "Help", "quit": "Quit"}
		for _, a := range []string{"pause_resume", "commands", "actions", "cancel", "add", "bulk_add", "search", "filter", "help", "quit"} {
			if m.key(a) == "unbound" || m.sidebar && (a == "actions" || a == "cancel") || a == "cancel" && len(m.selected) == 0 {
				continue
			}
			foot += m.accent(m.key(a)) + " " + labels[a] + "   "
		}
	}
	if m.notice != "" {
		foot = m.accent("  " + core.Clean(m.notice))
	}
	if m.offline {
		foot = m.paint("  Daemon unavailable, reconnecting...", m.colors.Failed, true, false)
	}
	lines := []string{fit(head, w), m.rule(w)}
	for i := 0; i < body; i++ {
		s := ""
		if i < len(rows) {
			s = rows[i]
		}
		lines = append(lines, fit(s, w))
	}
	lines = append(lines, m.rule(w), fit(foot, w))
	out := strings.Join(lines, "\n")
	style := ansi.Style{}
	if !m.cfg.UI.TransparentBackground && m.colors.Background != "" {
		style = style.BackgroundColor(lip.Color(m.colors.Background))
	}
	if m.colors.Text != "" {
		style = style.ForegroundColor(lip.Color(m.colors.Text))
	}
	if len(style) > 0 {
		// Each Lip Gloss span ends with a full SGR reset. Restore the theme
		// for the unstyled padding and text between spans, including blank rows.
		base := style.String()
		restore := ansi.ResetStyle + base
		out = base + strings.NewReplacer(ansi.ResetStyle, restore, "\x1b[0m", restore).Replace(out) + ansi.ResetStyle
	}
	v := tea.NewView(out)
	v.AltScreen = true
	if m.cfg.UI.Mouse {
		v.MouseMode = tea.MouseModeCellMotion
	}
	return v
}

func reviewName(raw string) string {
	name, err := core.Filename(raw)
	if err != nil {
		return "invalid URL"
	}
	return name
}

func recoveryHint(problem string) string {
	switch {
	case strings.Contains(problem, "space"):
		return "Free disk space, then retry."
	case strings.Contains(problem, "signature"):
		return "Check the signer and signature before retrying."
	case strings.Contains(problem, "changed") || strings.Contains(problem, "checksum"):
		return "Verify the source before restarting. Keep the partial."
	default:
		return "Check source and destination before retrying."
	}
}

func rateLines(rates []core.ServerRate, w int) []string {
	totals := map[int]int64{}
	var connections, sources []string
	for i, r := range rates {
		totals[r.Source] += r.Speed
		connections = append(connections, fmt.Sprintf("#%d/S%d %s/s", i+1, r.Source, core.Bytes(r.Speed)))
	}
	for i := 1; i <= len(totals); i++ {
		sources = append(sources, fmt.Sprintf("S%d %s/s", i, core.Bytes(totals[i])))
	}
	compact := func(label string, values []string) string {
		line := "  " + label
		for i, v := range values {
			if len(line)+len(v)+6 > w {
				return fmt.Sprintf("%s +%d", line, len(values)-i)
			}
			line += "  " + v
		}
		return line
	}
	return []string{compact("Sources", sources), compact("Connections", connections)}
}
