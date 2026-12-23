package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	lip "charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"haul/internal/core"
	"haul/internal/media"
)

func setup(t testing.TB) *model {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c, e := core.Load()
	if e != nil {
		t.Fatal(e)
	}
	m, e := newModel(c)
	if e != nil {
		t.Fatal(e)
	}
	m.q.Jobs = []*core.Job{{ID: "one", Path: "/test/first.tar", State: core.Active, Done: 250, Total: 500, Speed: 10, Pieces: "041231"}, {ID: "two", Path: "/test/second.zip", State: core.Paused, Playlist: "music", Total: 10 << 20}}
	m.refresh()
	m.sample()
	return m
}
func TestHiddenSelection(t *testing.T) {
	m := setup(t)
	m.action("v")
	m.filter = ".zip"
	m.refresh()
	if len(m.rows) != 1 || m.current().ID != "two" {
		t.Fatal("expected only two")
	}
	if ids := m.ids(); len(ids) != 0 {
		t.Errorf("hidden selection targeted %v", ids)
	}
	if cmd := m.action("D"); cmd != nil || m.mode != "" || !strings.Contains(m.notice, "hidden") {
		t.Fatalf("delete with hidden marks entered %q, notice %q", m.mode, m.notice)
	}
	m.action("esc")
	m.action("D")
	if m.mode != "confirm" || len(m.pending.IDs) != 1 || m.pending.IDs[0] != "two" {
		t.Fatal("expected cursor deletion after clearing marks")
	}
}

func TestFilteredMarks(t *testing.T) {
	m := setup(t)
	m.Update(tea.WindowSizeMsg{Width: 32, Height: 8})
	m.action("v")
	for i := range 50 {
		m.q.Jobs = append(m.q.Jobs, &core.Job{ID: fmt.Sprint(i), Path: fmt.Sprintf("/test/%d.zip", i)})
	}
	m.filter = ".zip"
	m.refresh()
	m.Update(tea.KeyPressMsg{Code: 'V', Text: "V"})
	m.action("s")
	m.action("G")
	if len(m.ids()) != 51 || !m.selected["49"] || !m.selected["two"] {
		t.Fatal("missing off-screen marks")
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "51 visible 1 hidden") {
		t.Fatal("missing mark counts")
	}
	m.action("V")
	if len(m.selected) != 1 || !m.selected["one"] {
		t.Fatal("toggle should preserve hidden marks")
	}
	m.action("v")
	m.action("g")
	m.action("d")
	if m.mode != "confirm" || len(m.pending.IDs) != 1 || m.pending.IDs[0] == m.current().ID {
		t.Fatal("expected only the visible mark")
	}
	m.dialog(nil, "esc")
	if len(m.selected) != 2 || m.mode != "" {
		t.Fatal("cancel changed marks")
	}
	m.Update(result{ids: m.pending.IDs})
	if len(m.selected) != 1 || !m.selected["one"] {
		t.Fatal("success cleared hidden mark")
	}
	m.search = "absent"
	m.refresh()
	for _, key := range []string{"D", "d", "S", "space", "r", "R", "x", "K", "J"} {
		m.notice = ""
		if m.action(key) != nil || m.mode != "" || !strings.Contains(m.notice, "hidden") {
			t.Fatalf("missing guard for %s", key)
		}
	}
	m.q.Lists = []*core.Playlist{{Name: "music"}}
	m.sidebar, m.section = true, len(states)
	m.action("S")
	if m.pending.Op != "playlist-schedule" || m.pending.Playlist != "music" {
		t.Fatal("marks interfered with sidebar")
	}
	m.dialog(nil, "esc")
	m.q.Jobs = m.q.Jobs[1:]
	m.refresh()
	if len(m.selected) != 0 {
		t.Fatal("vanished mark retained")
	}
	m.action("esc")
	if m.filter != "" || m.search != "" {
		t.Fatal("filters not cleared")
	}
}

func TestSelectAllBinding(t *testing.T) {
	m := setup(t)
	c := m.cfg
	c.Keybindings = map[string]string{"select": "V"}
	if err := m.configure(c); err != nil || m.keys["V"] != "select" {
		t.Fatal("existing V binding should take precedence", err)
	}
	c.Keybindings["select_all"] = "m"
	if err := m.configure(c); err != nil {
		t.Fatal(err)
	}
	m.action("V")
	m.action("m")
	if len(m.ids()) != 2 {
		t.Fatal("custom binding did not extend partial selection")
	}
}

func TestActionMenu(t *testing.T) {
	m := setup(t)
	m.q.Jobs[1].Manual = true
	m.q.Jobs = append(m.q.Jobs, &core.Job{ID: "three", State: core.Cancelled},
		&core.Job{ID: "four", State: core.Failed}, &core.Job{ID: "five", State: core.Completed})
	m.refresh()
	m.action("V")
	if !strings.Contains(ansi.Strip(m.View().Content), "space Pause") {
		t.Fatal("missing pause hint")
	}
	if c := m.choice(m.spaceOp(), true); len(c.ids) != 1 || c.ids[0] != "one" {
		t.Fatalf("unexpected Space targets %+v", c)
	}
	m.action("b")
	if m.mode != "actions" || len(m.choices) != 7 {
		t.Fatal("actions did not open")
	}
	for _, c := range m.choices {
		want := map[string]int{"pause": 1, "resume": 2, "cancel": 3, "retry": 1, "remove": 5, "delete": 5}
		if len(c.ids) != want[c.op] || c.skipped != 5-want[c.op] {
			t.Errorf("bad counts %+v", c)
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 32, Height: 8})
	for range 6 {
		m.dialog(nil, "down")
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "> Delete data") {
		t.Fatal("off-screen action")
	}
	if m.dialog(nil, "enter") == nil || m.mode != "confirm" || m.pending.Op != "preview-remove" || !m.pending.Delete || len(m.pending.IDs) != 5 {
		t.Fatal("missing batch preview")
	}
	if m.dialog(nil, "y") != nil || m.mode != "confirm" {
		t.Fatal("accepted before preview arrived")
	}
	m.Update(removalReady{seq: m.previewSeq, preview: &core.RemovalPreview{Key: "code", Delete: true, Items: []core.RemovalItem{{Path: "/test/first.tar", Done: 250}, {Path: "/test/second.zip"}}}})
	for range 9 {
		m.dialog(nil, "down")
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "second.zip") {
		t.Fatal("missing scrolled path")
	}

	m.dialog(nil, "esc")
	m.q.Jobs[0].State = core.Completed
	if c := m.choice(m.spaceOp(), true); c.op != "resume" || len(c.ids) != 1 || c.ids[0] != "two" {
		t.Fatalf("Space should only resume manual pauses %+v", c)
	}
	m.action("esc")
	m.action("j")
	m.action("b")
	m.q.Jobs = m.q.Jobs[2:]
	m.refresh()
	m.dialog(nil, "j")
	m.dialog(nil, "j")
	m.dialog(nil, "enter")
	if m.mode != "confirm" || m.pending.Op != "cancel" || len(m.pending.IDs) != 1 || m.pending.IDs[0] != "two" {
		t.Fatal("menu followed the cursor after refresh")
	}
}

func TestResize(t *testing.T) {
	m := setup(t)
	m.q.Jobs[0].Path = "/test/" + strings.Repeat("資料", 40) + ".bin"
	for _, w := range []int{32, 52, 80, 82, 98, 120, 195} {
		for _, h := range []int{8, 16, 24, 36} {
			m.Update(tea.WindowSizeMsg{Width: w, Height: h})
			v := m.View()
			if lip.Height(v.Content) != h || lip.Width(v.Content) != w {
				t.Fatalf("want %dx%d got %dx%d", w, h, lip.Width(v.Content), lip.Height(v.Content))
			}
		}
	}
}
func TestKeys(t *testing.T) {
	m := setup(t)
	m.action("j")
	m.action("v")
	m.action("s")
	if m.current().ID != "two" || !m.selected["two"] {
		t.Fatal("selection lost")
	}
	m.action("tab")
	m.action("j")
	m.action("l")
	if m.sidebar || len(m.rows) != 1 || m.current().ID != "one" {
		t.Fatal("keyboard navigation")
	}
	m.action("h")
	m.action("g")
	m.action("l")
	m.search = "second"
	m.filter = ".zip @music >1MiB"
	m.refresh()
	if len(m.rows) != 1 || m.current().ID != "two" {
		t.Fatal("combined filters")
	}
	m.action("A")
	m.Update(tea.PasteMsg{Content: "https://example.com/file\nhttps://example.com/file\ninvalid"})
	m.dialog(nil, "ctrl+s")
	if m.mode != "review" || len(m.preview) != 3 || m.preview[1].selected || m.preview[2].selected {
		t.Fatalf("bulk preview %+v", m.preview)
	}
}
func BenchmarkLargeQueue(b *testing.B) {
	m := setup(b)
	for i := 0; i < 10000; i++ {
		m.q.Jobs = append(m.q.Jobs, &core.Job{ID: fmt.Sprint(i), Path: "file", State: core.Completed})
	}
	b.ResetTimer()
	for b.Loop() {
		m.refresh()
		m.View()
	}
}

func TestSolidThemeCoversEveryCell(t *testing.T) {
	m := setup(t)
	m.cfg.UI.TransparentBackground = false
	m.width, m.height = 256, 53
	for _, name := range []string{"dark", "light", "catppuccin"} {
		m.colors, _ = theme(name)
		for _, mode := range []string{"queue", "empty", "url", "bulk", "help", "review"} {
			m.mode = ""
			m.rows = nil
			if mode == "queue" {
				m.refresh()
			} else if mode == "review" {
				m.review("https://example.org/file")
			} else if mode != "empty" {
				m.prompt(mode, "sample")
			}
			lines := uv.NewStyledString(m.View().Content).Lines(ansi.GraphemeWidth)
			if len(lines) != m.height {
				t.Fatalf("height %d", len(lines))
			}
			for y, line := range lines {
				if len(line) != m.width {
					t.Fatalf("row %d width %d", y, len(line))
				}
				for x, cell := range line {
					if cell.Width > 0 && cell.Style.Bg == nil {
						t.Fatalf("%s %s: transparent cell at %d,%d after %q", name, mode, x, y, line[:x].String())
					}
				}
			}
		}
	}
}

func TestTerminalBackgroundByDefault(t *testing.T) {
	m := setup(t)
	m.width, m.height = 256, 53
	for _, name := range []string{"dark", "light", "catppuccin"} {
		m.colors, _ = theme(name)
		for _, mode := range []string{"empty", "url", "bulk", "help", "queue", "review"} {
			m.mode = ""
			m.rows = nil
			switch mode {
			case "queue":
				m.refresh()
			case "review":
				m.review("https://example.org/file")
			case "empty":
			default:
				m.prompt(mode, "sample")
			}
			var paintedRows int
			for _, line := range uv.NewStyledString(m.View().Content).Lines(ansi.GraphemeWidth) {
				for _, cell := range line {
					if cell.Width > 0 && cell.Style.Bg != nil {
						paintedRows++
						break
					}
				}
			}
			want := 0
			if mode == "queue" || mode == "review" {
				want = 1
			}
			if paintedRows != want {
				t.Fatalf("%s %s: got %d rows with a background, want %d", name, mode, paintedRows, want)
			}
		}
	}
}

func TestBatchSelectionResult(t *testing.T) {
	m := setup(t)
	m.q.Jobs = append(m.q.Jobs, &core.Job{ID: "three", Path: "/test/next.zip"}, &core.Job{ID: "four", Path: "/test/last.zip"})
	m.refresh()
	m.action("V")
	m.filter = ".zip"
	m.refresh()
	m.Update(selectionResult(core.Response{Results: []core.ActionResult{
		{ID: "two", Status: core.Applied},
		{ID: "three", Status: core.Failed, Reason: "engine unavailable"},
		{ID: "four", Status: core.Skipped, Reason: "already stopped"},
	}}, 0))
	if len(m.selected) != 3 || !m.selected["one"] || !m.selected["three"] || !m.selected["four"] ||
		!strings.Contains(m.notice, "1 applied, 1 skipped, 1 failed") || !strings.Contains(m.notice, "engine unavailable") {
		t.Fatalf("marks %v notice %q", m.selected, m.notice)
	}
	if msg := selectionResult(core.Response{Results: []core.ActionResult{{ID: "three", Status: core.Applied}}}, 2).msg; !strings.Contains(msg, "2 skipped") {
		t.Fatal("lost menu skips", msg)
	}
}

func TestRemovalPreview(t *testing.T) {
	m := setup(t)
	m.action("V")
	m.action("D")
	first := m.previewSeq
	m.dialog(nil, "esc")
	m.action("d")
	p := &core.RemovalPreview{Key: "test", Items: []core.RemovalItem{
		{ID: "one", Path: "/test/first.tar", Done: 250, Stage: "/test/.haul-one"},
		{ID: "two", Path: "/test/second.zip", Stage: "/test/.haul-two"},
	}}
	m.Update(removalReady{seq: first, preview: p})
	if m.removal != nil || m.dialog(nil, "y") != nil {
		t.Fatal("accepted stale preview")
	}
	m.Update(removalReady{seq: m.previewSeq, preview: p})
	for _, transparent := range []bool{true, false} {
		m.cfg.UI.TransparentBackground = transparent
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		view := ansi.Strip(m.View().Content)
		for _, want := range []string{"Remove records, keep data", "250 known bytes", "/test/first.tar", "/test/second.zip", "/test/.haul-two"} {
			if !strings.Contains(view, want) {
				t.Fatal("missing preview detail", want)
			}
		}
	}
	if m.dialog(nil, "n") != nil || len(m.selected) != 2 {
		t.Fatal("cancel changed selection")
	}
	m.action("D")
	p.Delete = true
	m.Update(removalReady{seq: m.previewSeq, preview: p})
	if m.dialog(nil, "y") == nil || m.pending.Op != "commit-remove" || !m.pending.DeleteMany || m.pending.Confirmation != "test" {
		t.Fatal("confirmation missing")
	}
}

func BenchmarkLiveQueue(b *testing.B) {
	m := setup(b)
	for i := range 10000 {
		m.q.Jobs = append(m.q.Jobs, &core.Job{ID: fmt.Sprint(i), State: core.Completed, Path: "file"})
	}
	var done int64
	for b.Loop() {
		done++
		m.Update(event{res: core.Response{Changes: []*core.Job{{ID: "one", State: core.Active, Path: "test", Done: done}}}})
		m.View()
	}
}

func TestInspector(t *testing.T) {
	m := setup(t)
	m.width, m.height = 80, 24
	j := m.current()
	j.URL = "https://secret/?token=secret"
	j.ETag = "secret"
	j.Total = 0
	j.Speed = 1
	j.Rates = []core.ServerRate{{Source: 1, Speed: 1}}
	m.history[j.ID] = []int64{1, 3}
	m.action("v")
	for _, part := range []string{"Average 2", "Peak 3", "Speed history", "Events", "Destination", "strong ETag", "Sources", "Connections", "? left", "Pieces"} {
		s := ansi.Strip(m.View().Content)
		if strings.Contains(s, "secret") || !strings.Contains(s, part) {
			t.Fatalf("missing %s in %s", part, s)
		}
	}
	j.State = core.Failed
	j.Problem = "error https://host/?token=secret"
	m.sample()
	s := ansi.Strip(m.View().Content)
	if strings.Contains(s, "secret") || !strings.Contains(s, "before retrying") || !strings.Contains(s, "downloading > ") {
		t.Fatal(s)
	}
	m.action("enter")
	if m.current() != j || !m.selected[j.ID] || m.details || m.sidebar {
		t.Fatal("lost focus")
	}
}

func TestCommandSettings(t *testing.T) {
	m := setup(t)
	m.current().Path = "/tmp/" + strings.Repeat("東京", 100)
	m.action("v")
	m.action("ctrl+p")
	for _, r := range "settings" {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	for _, size := range [][2]int{{32, 8}, {80, 24}, {256, 53}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		if !strings.Contains(ansi.Strip(m.View().Content), "settings") {
			t.Fatal(m.View().Content)
		}
	}
	m.dialog(nil, "enter")
	if m.mode != "settings" {
		t.Fatal(m.mode)
	}
	for i := 0; i < 5; i++ {
		m.dialog(nil, "enter")
		m.dialog(nil, "down")
	}
	m.dialog(nil, "esc")
	if u := m.cfg.UI; u.Layout != "spacious" || u.Theme != "light" || !u.ReducedMotion || !u.ASCII || u.TransparentBackground {
		t.Fatal(u)
	}
	for _, size := range [][2]int{{32, 8}, {80, 24}, {256, 53}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		if !strings.Contains(ansi.Strip(m.View().Content), "東京") || !m.selected["one"] || m.current().ID != "one" {
			t.Fatal(m.View().Content)
		}
	}
}

func TestMediaPicker(t *testing.T) {
	m := setup(t)
	m.action("m")
	if m.mode != "media" {
		t.Fatal(m.mode)
	}
	m.input.SetValue("https://example.org/page?secret")
	m.dialog(nil, "enter")
	m.showFormats(mediaReady{seq: m.previewSeq, info: media.Info{Title: "Song", Formats: []media.Format{{ID: "140", VCodec: "none"}}}})
	m.cancelPreview()
	m.dialog(nil, "down")
	m.dialog(nil, "down")
	if strings.Contains(m.View().Content, "secret") || m.dialog(nil, "enter") == nil || m.pending.Op != "add-media" || !m.pending.Media.Audio || m.pending.Media.Format != "140" {
		t.Fatal(m.mode, m.pending.Media)
	}
}

func TestFailedRetryHint(t *testing.T) {
	m := setup(t)
	m.current().State = core.Failed
	m.current().Problem = "missing partial data or checkpoint, use restart"
	m.action("space")
	if !strings.Contains(m.notice, "r to retry") || !strings.Contains(m.View().Content, "r to check saved data") {
		t.Fatal(m.notice)
	}
}

func TestYouTubePicker(t *testing.T) {
	m := setup(t)
	m.action("m")
	m.dialog(nil, "ctrl+y")
	m.input.SetValue("https://www.youtube.com/playlist?list=PL123")
	m.dialog(nil, "enter")
	var info media.Info
	if err := json.Unmarshal([]byte(`{"title":"CS229","entries":[{"title":"Intro","url":"https://www.youtube.com/watch?v=jGwO_UgTS7I"}]}`), &info); err != nil {
		t.Fatal(err)
	}
	m.showFormats(mediaReady{seq: m.previewSeq, info: info})
	if m.mode != "formats" || !strings.Contains(m.View().Content, "720p") {
		t.Fatal(m.mode)
	}
	m.dialog(nil, "down")
	m.dialog(nil, "enter")
	if m.pending.Op != "add-zen" || !m.pending.Media.Zen || m.pending.Media.Height != 720 || len(m.pending.MediaTitles) != 1 || !strings.Contains(m.pending.URLs[0], "watch?v=") {
		t.Fatal("playlist or authentication lost")
	}
}

func TestCleanupSettings(t *testing.T) {
	m := setup(t)
	m.action(",")
	m.dialog(nil, "c")
	if m.mode != "confirm" || m.pending.Op != "preview-cleanup" {
		t.Fatal(m.mode)
	}
	if m.dialog(nil, "y") != nil {
		t.Fatal("confirmation before preview")
	}
	m.Update(removalReady{seq: m.previewSeq, preview: &core.RemovalPreview{Cleanup: true, Key: "key", Items: []core.RemovalItem{{Path: "temporary", Done: 5 << 20}}}})
	for _, size := range [][2]int{{32, 8}, {80, 24}, {256, 53}} {
		m.cfg.UI.TransparentBackground = size[0] != 80
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		if !strings.Contains(ansi.Strip(m.View().Content), "5.0 MiB") {
			t.Fatal(m.View().Content)
		}
	}
	if m.dialog(nil, "y") == nil || m.pending.Op != "commit-cleanup" || m.pending.Confirmation != "key" {
		t.Fatal("wrong operation")
	}
}
