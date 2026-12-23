// Package tui implements Haul's keyboard-driven Bubble Tea interface.
package tui

import (
	"context"
	"fmt"
	"iter"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/dustin/go-humanize"

	"haul/internal/client"
	"haul/internal/core"
	"haul/internal/engine"
)

var states = []string{"All downloads", core.Active, core.Queued, core.Paused, core.Scheduled, core.Retrying, core.Completed, core.Failed, core.Cancelled}
var sorts = []string{"Queue", "Filename", "Largest", "Fastest", "Newest"}
var defaults = map[string]string{
	"media": "m", "commands": "ctrl+p", "settings": ",", "add": "a", "bulk_add": "A", "pause_resume": "space", "search": "/", "filter": "f", "sort": "s", "schedule": "S", "select_all": "V", "actions": "b",
	"playlist": "p", "edit_playlist": "P", "retry": "r", "restart": "R", "remove": "d", "delete": "D", "select": "v", "help": "?", "quit": "q",
	"theme": "t", "reload": "ctrl+r", "details": "enter", "up": "k", "down": "j", "left": "h", "right": "l", "switch": "tab", "first": "g", "last": "G", "move_up": "K", "move_down": "J", "cancel": "x",
}

type inspected struct{ url, text string }
type option struct {
	report     string
	url, issue string
	selected   bool
}
type event struct {
	res core.Response
	err error
}
type removalReady struct {
	seq     int
	preview *core.RemovalPreview
	err     error
}
type result struct {
	err error
	msg string
	ids []string
}
type model struct {
	rateRequest                  core.Request
	rateJob, ratePlaylist        string
	picker                       pickerState
	cancelPreview                context.CancelFunc
	mediaTitle                   string
	formats                      []mediaChoice
	cfg                          core.Config
	colors                       palette
	keys                         map[string]string
	stream                       *client.Stream
	q                            core.Queue
	rows                         []*core.Job
	width, height                int
	sidebar, details, offline    bool
	section, cursor, sort        int
	selected                     map[string]bool
	search, filter, notice, mode string
	input                        textarea.Model
	pending                      core.Request
	pendingSkipped               int
	verifyCost                   int64
	previewSeq                   int
	removal                      *core.RemovalPreview
	choices                      []actionChoice
	preview                      []option
	index                        int
	events                       map[string][]string
	graphLimit                   int64
	history                      map[string][]int64
	second                       int64
}

func newModel(c core.Config) (*model, error) {
	m := &model{stream: new(client.Stream), details: true, selected: map[string]bool{}, events: map[string][]string{}, history: map[string][]int64{}, width: 90, height: 24}
	return m, m.configure(c)
}
func (m *model) configure(c core.Config) error {
	p, e := theme(c.UI.Theme)
	if e != nil {
		return e
	}
	keys := map[string]string{}
	for name, k := range defaults {
		if v := c.Keybindings[name]; v != "" {
			k = v
		} else if name == "select_all" || name == "actions" || name == "commands" || name == "settings" || name == "media" {
			continue
		}
		if keys[k] != "" {
			return fmt.Errorf("shortcut %q used twice", k)
		}
		keys[k] = name
	}
	// Older configs may already use these keys for another action.
	for _, name := range []string{"select_all", "actions", "commands", "settings", "media"} {
		if k := defaults[name]; c.Keybindings[name] == "" && keys[k] == "" {
			keys[k] = name
		}
	}
	for name := range c.Keybindings {
		if defaults[name] == "" {
			return fmt.Errorf("unknown action %s", name)
		}
	}
	m.cfg = c
	m.colors = p
	m.keys = keys
	return nil
}
func Run(c core.Config) error {
	m, e := newModel(c)
	if e != nil {
		return e
	}
	_, e = tea.NewProgram(m).Run()
	return e
}
func (m *model) listen() tea.Msg {
	r, e := m.stream.Next()
	if e != nil {
		time.Sleep(time.Second)
		client.Ensure()
	}
	return event{r, e}
}
func (m *model) Init() tea.Cmd { return m.listen }
func send(r core.Request) tea.Cmd {
	return sendSelection(r, 0)
}

func sendSelection(r core.Request, skipped int) tea.Cmd {
	if len(r.IDs) > 0 {
		r.Batch, r.ExactIDs = true, true
	}
	return func() tea.Msg {
		res, e := client.Call(r)
		if e == nil && len(res.Results) > 0 {
			out := selectionResult(res, skipped)
			if r.Op == "commit-cleanup" {
				out.ids = nil
				if res.Counts().Applied == len(res.Results) {
					out.msg = "Temporary media cleaned"
				}
			}
			return out
		}
		msg := "Updated"
		if len(res.IDs) > 0 {
			msg = fmt.Sprintf("Added %d download(s)", len(res.IDs))
		}
		return result{err: e, msg: msg, ids: r.IDs}
	}
}

func selectionResult(res core.Response, skipped int) result {
	counts := res.Counts()
	counts.Skipped += skipped
	out := result{msg: counts.String()}
	var reason string
	for _, item := range res.Results {
		if item.Status == core.Applied {
			out.ids = append(out.ids, item.ID)
		} else if reason == "" || item.Status == core.Failed {
			reason = item.Reason
		}
	}
	if reason != "" {
		out.msg += " · " + reason
	}
	return out
}
func (m *model) list() *core.Playlist {
	if m.section >= len(states) && m.section < len(states)+len(m.q.Lists) {
		return m.q.Lists[m.section-len(states)]
	}
	return nil
}
func (m *model) current() *core.Job {
	if len(m.rows) == 0 {
		return nil
	}
	return m.rows[m.cursor]
}
func (m *model) targets() iter.Seq[*core.Job] {
	return func(yield func(*core.Job) bool) {
		if len(m.selected) == 0 {
			if j := m.current(); j != nil {
				yield(j)
			}
			return
		}
		for _, j := range m.rows {
			if m.selected[j.ID] && !yield(j) {
				return
			}
		}
	}
}

func (m *model) ids() []string {
	var ids []string
	for j := range m.targets() {
		ids = append(ids, j.ID)
	}
	return ids
}

func (m *model) visibleMarks() int {
	n := 0
	for _, j := range m.rows {
		if m.selected[j.ID] {
			n++
		}
	}
	return n
}

func matches(j *core.Job, filter string) bool {
	for _, s := range strings.Fields(strings.ToLower(filter)) {
		switch {
		case s[0] == '>' || s[0] == '<':
			v, e := humanize.ParseBytes(s[1:])
			if e != nil || j.Total == 0 || s[0] == '>' && uint64(j.Total) <= v || s[0] == '<' && uint64(j.Total) >= v {
				return false
			}
		case s[0] == '.':
			if !strings.EqualFold(filepath.Ext(j.Name()), s) {
				return false
			}
		case strings.HasPrefix(s, "@"):
			if !strings.EqualFold(j.Playlist, s[1:]) {
				return false
			}
		default:
			if j.State != s {
				return false
			}
		}
	}
	return true
}
func (m *model) refresh() {
	old := m.current()
	clear(m.rows)
	m.rows = m.rows[:0]
	p := m.list()
	terms := strings.Fields(strings.ToLower(m.search))
	var scores map[string]int
	if len(terms) > 0 {
		scores = make(map[string]int)
	}
	// Check membership against the whole queue before applying any filters.
	for id := range m.selected {
		m.selected[id] = false
	}
	for _, j := range m.q.Jobs {
		if _, marked := m.selected[j.ID]; marked {
			m.selected[j.ID] = true
		}
		if p != nil && j.Playlist != p.Name || p == nil && m.section > 0 && j.State != states[m.section] {
			continue
		}
		if m.filter != "" && !matches(j, m.filter) {
			continue
		}
		if len(terms) > 0 {
			score := searchScore(j, terms)
			if score == 0 {
				continue
			}
			scores[j.ID] = score
		}
		m.rows = append(m.rows, j)
	}
	for id, present := range m.selected {
		if !present {
			delete(m.selected, id)
		}
	}
	if m.sort != 0 || scores != nil {
		sort.SliceStable(m.rows, func(a, b int) bool {
			x, y := m.rows[a], m.rows[b]
			switch m.sort {
			case 0:
				return scores[x.ID] > scores[y.ID]
			case 1:
				return strings.ToLower(x.Name()) < strings.ToLower(y.Name())
			case 2:
				return x.Total > y.Total
			case 3:
				return x.Speed > y.Speed
			default:
				return x.Created.After(y.Created)
			}
		})
	}
	m.cursor = max(0, min(m.cursor, len(m.rows)-1))
	if old != nil {
		for i, j := range m.rows {
			if j.ID == old.ID {
				m.cursor = i
				break
			}
		}
	}
}
func (m *model) sample() {
	stamp := time.Now()
	if j := m.current(); j != nil {
		events := m.events[j.ID]
		if len(events) == 0 || !strings.HasSuffix(events[len(events)-1], " "+j.Status()) {
			events = append(events, stamp.Format("15:04:05")+" "+j.Status())
			m.events[j.ID] = events[max(0, len(events)-3):]
		}
	}
	if !slices.ContainsFunc(m.q.Jobs, func(j *core.Job) bool { return j.State == core.Active }) {
		clear(m.history)
		m.second = 0
		return
	}
	now := stamp.Unix()
	if m.second == now {
		return
	}
	gap := min(60, max(1, now-m.second))
	if m.second == 0 {
		gap = 1
	}
	m.second = now
	rates := map[string]int64{"": 0}
	for _, j := range m.q.Jobs {
		if j.State == core.Active {
			rates[j.ID] = j.Speed
			rates[""] += j.Speed
		}
	}
	for id := range m.history {
		if _, ok := rates[id]; !ok {
			delete(m.history, id)
		}
	}
	for id, v := range rates {
		h := m.history[id]
		for i := int64(1); i < gap; i++ {
			h = append(h, -1)
		}
		h = append(h, v)
		m.history[id] = h[max(0, len(h)-60):]
	}
}
func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = v.Width
		m.height = v.Height
		switch m.mode {
		case "", "extract", "formats", "settings", "bandwidth", "help", "confirm", "actions", "review":
			// These views have no text input.
		default:
			m.input.SetWidth(max(8, m.width-8))
		}
	case event:
		m.offline = v.err != nil
		if v.err == nil {
			client.Apply(&m.q, v.res)
			m.section = min(m.section, len(states)+len(m.q.Lists)-1)
			m.refresh()
			m.sample()
		}
		return m, m.listen
	case mediaReady:
		m.showFormats(v)
	case inspected:
		if m.mode == "review" {
			for i, o := range m.preview {
				if o.url == v.url {
					m.preview[i].report = v.text
				}
			}
		}
	case removalReady:
		if m.mode != "confirm" || !m.previewing() || m.previewSeq != v.seq {
			return m, nil
		}
		if v.err != nil || v.preview == nil {
			m.mode = ""
			m.notice = "Cannot preview removal"
			if v.err != nil {
				m.notice = v.err.Error()
			}
			return m, nil
		}
		m.removal = v.preview
	case result:
		if v.err != nil {
			m.notice = v.err.Error()
		} else {
			m.notice = v.msg
			for _, id := range v.ids {
				delete(m.selected, id)
			}
		}
	case tea.MouseWheelMsg:
		if m.mode == "" {
			if v.Button == tea.MouseWheelUp {
				m.move(-1)
			} else {
				m.move(1)
			}
		}
	case tea.KeyPressMsg:
		k := v.String()
		if k == "ctrl+c" {
			return m, tea.Quit
		}
		m.notice = ""
		if m.mode != "" {
			return m, m.dialog(msg, k)
		}
		return m, m.action(k)
	default:
		if m.mode != "" {
			return m, m.dialog(msg, "")
		}
	}
	return m, nil
}
func (m *model) move(n int) {
	if m.sidebar {
		m.section = max(0, min(m.section+n, len(states)+len(m.q.Lists)-1))
		m.cursor = 0
		m.rows = nil
		m.refresh()
	} else {
		m.cursor = max(0, min(m.cursor+n, len(m.rows)-1))
	}
}
func (m *model) prompt(mode, value string) tea.Cmd {
	m.mode = mode
	m.input = textarea.New()
	if m.cfg.UI.TransparentBackground {
		styles := m.input.Styles()
		styles.Focused.CursorLine = styles.Focused.CursorLine.UnsetBackground()
		m.input.SetStyles(styles)
	}
	m.input.ShowLineNumbers = false
	m.input.Prompt = "  "
	m.input.MaxHeight = 1
	m.input.SetHeight(1)
	if mode == "bulk" {
		m.input.MaxHeight = 0
		m.input.SetHeight(max(2, min(12, m.height-9)))
	}
	m.input.SetWidth(max(8, m.width-8))
	m.input.SetValue(value)
	return m.input.Focus()
}
func (m *model) action(k string) tea.Cmd {
	a := m.keys[k]
	switch k {
	case " ":
		a = m.keys["space"]
	case "up":
		a = "up"
	case "down":
		a = "down"
	case "left":
		a = "left"
	case "right":
		a = "right"
	case "esc":
		if len(m.selected) > 0 {
			clear(m.selected)
			return nil
		}
		m.search = ""
		m.filter = ""
		m.refresh()
		return nil
	}
	p := m.list()
	switch a {
	case "commands":
		m.index = 0
		return m.prompt("commands", "")
	case "settings":
		m.rateJob, m.ratePlaylist = "", ""
		if j := m.current(); j != nil {
			m.rateJob, m.ratePlaylist = j.ID, j.Playlist
		}
		if p := m.list(); p != nil {
			m.ratePlaylist = p.Name
		}
		m.mode = "settings"
		m.index = 0
	case "quit":
		return tea.Quit
	case "switch":
		m.sidebar = !m.sidebar
	case "left":
		m.sidebar = true
	case "right":
		m.sidebar = false
	case "up":
		m.move(-1)
	case "down":
		m.move(1)
	case "first":
		m.move(-len(m.q.Jobs) - len(m.q.Lists) - len(states))
	case "last":
		m.move(len(m.q.Jobs) + len(m.q.Lists) + len(states))
	case "details":
		if m.sidebar {
			m.sidebar = false
		} else {
			m.details = !m.details
		}
	case "help":
		m.mode = "help"
		m.index = 0
	case "theme":
		names := []string{"dark", "light", "catppuccin", "mono"}
		m.cfg.UI.Theme = names[(slices.Index(names, m.cfg.UI.Theme)+1)%len(names)]
		m.colors, _ = theme(m.cfg.UI.Theme)
		m.notice = "Previewing " + m.cfg.UI.Theme + "   ctrl+r restores config"
	case "reload":
		c, e := core.Load()
		if e == nil {
			e = m.configure(c)
		}
		if e != nil {
			m.notice = e.Error()
		} else {
			m.notice = "UI configuration reloaded"
		}
	case "media":
		m.pending = core.Request{Op: "add-media"}
		if p != nil {
			m.pending.Playlist = p.Name
		}
		return m.prompt("media", "")
	case "add", "bulk_add":
		m.pending = core.Request{Op: "add"}
		if p != nil {
			m.pending.Playlist = p.Name
		}
		if a == "add" {
			return m.prompt("url", "")
		}
		return m.prompt("bulk", "")
	case "search", "filter":
		return m.openPicker(a)
	case "sort":
		m.sort = (m.sort + 1) % len(sorts)
		m.refresh()
	case "playlist":
		return m.prompt("playlist", "")
	case "edit_playlist":
		if p != nil {
			return m.prompt("edit", fmt.Sprintf("%s | %d | %s", p.Name, p.Parallel, p.Directory))
		}
		m.notice = "Select a playlist first"
	case "select", "select_all":
		if m.sidebar || m.current() == nil {
			return nil
		}
		rows := m.rows
		if a == "select" {
			rows = rows[m.cursor : m.cursor+1]
		}
		mark := slices.ContainsFunc(rows, func(j *core.Job) bool { return !m.selected[j.ID] })
		for _, j := range rows {
			if mark {
				m.selected[j.ID] = true
			} else {
				delete(m.selected, j.ID)
			}
		}
	case "actions", "pause_resume", "retry", "schedule", "remove", "delete", "move_up", "move_down", "cancel", "restart":
		if m.sidebar && p != nil {
			r := core.Request{Playlist: p.Name}
			switch a {
			case "pause_resume":
				r.Op = "playlist-pause"
				if p.Paused {
					r.Op = "playlist-resume"
				}
			case "retry":
				r.Op = "playlist-retry"
			case "schedule":
				r.Op = "playlist-schedule"
				m.pending = r
				return m.prompt("schedule", p.Schedule.String())
			default:
				return nil
			}
			return send(r)
		}
		if m.sidebar {
			return nil
		}
		r := core.Request{IDs: m.ids(), Op: a}
		if len(r.IDs) == 0 {
			if len(m.selected) > 0 {
				m.notice = "All marks hidden. Esc clears marks"
			}
			return nil
		}
		switch a {
		case "actions":
			m.choices = nil
			for _, op := range fileActions {
				m.choices = append(m.choices, m.choice(op, false))
			}
			m.mode, m.index = "actions", 0
			return nil
		case "pause_resume":
			return m.runChoice(m.choice(m.spaceOp(), true))
		case "retry", "delete", "restart", "remove", "cancel":
			return m.runChoice(m.choice(a, false))
		case "schedule":
			m.pending = r
			for j := range m.targets() {
				return m.prompt("schedule", j.Schedule.String())
			}
		case "move_up", "move_down":
			if len(r.IDs) != 1 {
				m.notice = "Select one download at a time"
				return nil
			}
			r.Op = strings.TrimPrefix(a, "move_")
			m.sort = 0
		}
		return send(r)
	}
	return nil
}

func (m *model) review(value string) {
	seen := map[string]bool{}
	for _, j := range m.q.Jobs {
		if !j.Terminal() {
			seen[j.URL] = true
		}
	}
	m.preview = nil
	m.index = 0
	for _, line := range strings.Split(value, "\n") {
		u := strings.TrimSpace(line)
		if u == "" {
			continue
		}
		opt := option{url: u, selected: true}
		if _, e := core.Filename(u); e != nil {
			opt.issue = "Invalid"
		} else if seen[u] {
			opt.issue = "Duplicate"
		}
		if opt.issue != "" {
			opt.selected = false
		}
		seen[u] = true
		m.preview = append(m.preview, opt)
	}
	if len(m.preview) == 0 {
		m.notice = "Enter at least one URL"
		return
	}
	m.mode = "review"
}
func (m *model) dialog(msg tea.Msg, k string) tea.Cmd {
	if m.mode == "search" || m.mode == "filter" {
		return m.pickerInput(msg, k)
	}
	if k == "esc" {
		if m.mode == "extract" {
			m.cancelPreview()
		}
		m.choices = nil
		switch m.mode {
		case "rate":
			m.mode = "bandwidth"
		case "bandwidth":
			m.mode = "settings"
			m.index = 8
		case "dir", "choose", "when":
			m.mode = "review"
		default:
			m.mode = ""
		}
		return nil
	}
	switch m.mode {
	case "extract":
		return nil
	case "formats":
		switch k {
		case "up", "k":
			m.index = max(0, m.index-1)
		case "down", "j":
			m.index = min(len(m.formats)-1, m.index+1)
		case "enter":
			opt := m.formats[m.index].opt
			opt.Zen = m.pending.Op == "add-zen"
			m.pending.Media = &opt
			m.mode = ""
			return send(m.pending)
		}
		return nil
	case "bandwidth", "rate":
		return m.bandwidthInput(msg, k)
	case "commands", "settings":
		return m.commandInput(msg, k)
	case "actions":
		switch k {
		case "j", "down":
			m.index = min(m.index+1, len(m.choices)-1)
		case "k", "up":
			m.index = max(0, m.index-1)
		case "enter":
			return m.runChoice(m.choices[m.index])
		}
		return nil
	case "help":
		switch k {
		case "j", "down":
			m.index++
		case "k", "up":
			m.index = max(0, m.index-1)
		case "q", "?", "enter":
			m.mode = ""
		}
		return nil
	case "confirm":
		if m.previewing() && k != "n" {
			if m.removal == nil {
				return nil
			}
			switch k {
			case "j", "down":
				m.index = min(m.index+1, max(0, len(m.removalLines(m.width))-m.height+4))
			case "k", "up":
				m.index = max(0, m.index-1)
			case "y":
				if m.removal.Key == "" {
					m.notice = "No eligible downloads"
					if m.removal.Cleanup {
						m.notice = "No temporary files to clean"
					}
					return nil
				}
				if m.pending.Op == "preview-cleanup" {
					m.pending.Op = "commit-cleanup"
				} else {
					m.pending.Op = "commit-remove"
				}
				m.pending.Confirmation = m.removal.Key
				m.pending.DeleteMany = m.pending.Delete && len(m.removal.Items) > 1
			}
		}
		if k == "y" {
			m.mode = ""
			return sendSelection(m.pending, m.pendingSkipped)
		}
		if k == "n" {
			m.mode = ""
		}
		return nil
	case "review":
		switch k {
		case "up", "k":
			m.index = max(0, m.index-1)
		case "down", "j":
			m.index = min(len(m.preview)-1, m.index+1)
		case " ", "space":
			o := &m.preview[m.index]
			if o.issue == "" {
				o.selected = !o.selected
			}
		case "i":
			o := &m.preview[m.index]
			if o.issue != "" || o.report == "Checking…" {
				return nil
			}
			raw := o.url
			network := m.cfg.Network
			o.report = "Checking…"
			return func() tea.Msg {
				text, err := engine.Inspect(context.Background(), raw, network)
				if err != nil {
					text = err.Error()
				}
				return inspected{raw, text}
			}
		case "d":
			return m.prompt("dir", m.pending.Directory)
		case "p":
			return m.prompt("choose", m.pending.Playlist)
		case "S":
			return m.prompt("when", m.pending.Schedule.String())
		case "enter":
			for _, o := range m.preview {
				if o.selected {
					m.pending.URLs = append(m.pending.URLs, o.url)
				}
			}
			if len(m.pending.URLs) == 0 {
				m.notice = "Select a valid URL"
				return nil
			}
			m.mode = ""
			return send(m.pending)
		}
		return nil
	}
	if m.mode == "media" && k == "ctrl+y" {
		if m.pending.Op == "add-zen" {
			m.pending.Op = "add-media"
		} else {
			m.pending.Op = "add-zen"
		}
		return nil
	}
	submit := k == "enter"
	if m.mode == "bulk" {
		submit = k == "ctrl+s"
	}
	if !submit {
		var c tea.Cmd
		m.input, c = m.input.Update(msg)
		return c
	}
	v := strings.TrimSpace(m.input.Value())
	switch m.mode {
	case "media":
		return m.loadFormats(v)
	case "url", "bulk":
		m.review(v)
		return nil
	case "dir":
		if v != "" {
			path, e := filepath.Abs(core.Expand(v))
			if e != nil {
				m.notice = e.Error()
				return nil
			}
			v = path
		}
		m.pending.Directory = v
		m.mode = "review"
		return nil
	case "choose":
		if v != "" && m.q.List(v) == nil {
			m.notice = "Unknown playlist"
			return nil
		}
		m.pending.Playlist = v
		m.mode = "review"
		return nil
	case "playlist", "edit":
		parts := strings.SplitN(v, "|", 3)
		r := core.Request{Op: "playlist-create", Playlist: strings.TrimSpace(parts[0])}
		if m.mode == "edit" {
			r.Op = "playlist-set"
		}
		if len(parts) > 1 {
			n, e := strconv.Atoi(strings.TrimSpace(parts[1]))
			if e != nil || n < 1 {
				m.notice = "Parallelism must be positive"
				return nil
			}
			r.Parallel = n
		}
		if len(parts) > 2 {
			r.Directory = core.Expand(strings.TrimSpace(parts[2]))
		}
		m.mode = ""
		return send(r)
	case "schedule", "when":
		s, e := core.ParseSchedule(v)
		if e != nil {
			m.notice = e.Error()
			return nil
		}
		m.pending.Schedule = s
		if m.mode == "when" {
			m.mode = "review"
			return nil
		}
		m.mode = ""
		return send(m.pending)
	}
	m.mode = ""
	return nil
}
