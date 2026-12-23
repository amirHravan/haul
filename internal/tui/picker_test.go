package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"haul/internal/core"
)

func typePicker(m *model, s string) {
	for _, r := range s {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func TestLivePicker(t *testing.T) {
	m := setup(t)
	m.current().URL = "https://example.org/file?signature=secretvalue"
	m.q.Jobs = append(m.q.Jobs, &core.Job{ID: "three", Path: "/test/ScNd 東京.zip", State: core.Paused})
	m.refresh()
	m.action("v")
	m.action("/")
	typePicker(m, "scnd")
	if m.current() == nil || m.current().ID != "three" || len(m.rows) != 2 {
		t.Fatal(m.search, m.rows)
	}
	m.dialog(nil, "ctrl+n")
	if m.current().ID != "two" {
		t.Fatal("navigation")
	}
	m.Update(event{res: core.Response{Changes: []*core.Job{{ID: "two", Path: "/test/second.zip", State: core.Paused, Playlist: "music", Total: 42}}}})
	if m.current().ID != "two" || !strings.Contains(ansi.Strip(m.View().Content), "42 B") {
		t.Fatal(m.View().Content)
	}
	m.dialog(nil, "esc")
	if m.current().ID != "one" || m.search != "" || !m.selected["one"] {
		t.Fatal("lost selection")
	}
	m.action("/")
	typePicker(m, "secretvalue")
	if len(m.rows) != 0 {
		t.Fatal("signed query matched")
	}
	m.dialog(nil, "ctrl+u")
	typePicker(m, "東京")
	for _, size := range [][2]int{{32, 8}, {80, 24}, {256, 53}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		if !strings.Contains(ansi.Strip(m.View().Content), "東京") {
			t.Fatal(m.View().Content)
		}
	}
	m.dialog(nil, "enter")
	if m.current().ID != "three" || m.mode != "" || len(m.ids()) != 0 {
		t.Fatal("hidden mark became a target")
	}
}

func TestFilterPicker(t *testing.T) {
	m := setup(t)
	m.action("f")
	typePicker(m, "pau")
	if len(m.rows) != 1 || m.current().ID != "two" {
		t.Fatal(m.filter)
	}
	m.dialog(nil, "tab")
	typePicker(m, ".z")
	m.dialog(nil, "tab")
	typePicker(m, "@mu")
	if m.filter != "paused .zip @music" || len(m.rows) != 1 {
		t.Fatal(m.filter, m.input.Value())
	}
	m.dialog(nil, "ctrl+f")
	typePicker(m, "scnd")
	m.dialog(nil, "enter")
	if m.current() == nil || m.current().ID != "two" || m.search != "scnd" {
		t.Fatal(m.search, m.filter)
	}
	m.action("f")
	m.dialog(nil, "ctrl+u")
	m.dialog(nil, "esc")
	if m.filter != "paused .zip @music" {
		t.Fatal(m.filter)
	}
}

func TestNetworkVerificationPrompt(t *testing.T) {
	m := setup(t)
	j := m.current()
	j.State, j.VerifyBytes = core.Failed, 300<<20
	if cmd := m.action("r"); cmd != nil || m.mode != "confirm" || !strings.Contains(m.View().Content, core.Bytes(j.VerifyBytes)) {
		t.Fatal(m.View().Content)
	}
	if cmd := m.dialog(nil, "esc"); cmd != nil || m.mode != "" {
		t.Fatal("cancelled check submitted")
	}
	m.action("r")
	if m.dialog(nil, "y") == nil || !m.pending.AllowVerification || len(m.pending.IDs) != 1 {
		t.Fatal("confirmation lost")
	}
}

func TestPickerLayout(t *testing.T) {
	for _, solid := range []bool{false, true} {
		m := setup(t)
		m.cfg.UI.TransparentBackground = !solid
		m.cfg.UI.ASCII = solid
		m.current().Path = "/test/" + strings.Repeat("東京", 24) + "S03E02.zip"
		m.action("/")
		typePicker(m, "s03")
		for _, size := range [][2]int{{32, 8}, {80, 24}, {256, 53}} {
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			content := m.View().Content
			lines := strings.Split(content, "\n")
			if len(lines) != size[1] || !strings.Contains(ansi.Strip(content), "S03E02.zip") {
				t.Fatal("hidden match", ansi.Strip(content))
			}
			for _, line := range lines {
				if ansi.StringWidth(line) != size[0] {
					t.Fatal(size, ansi.StringWidth(line), line)
				}
			}
		}
	}
}
