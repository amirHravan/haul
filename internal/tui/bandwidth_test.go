package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"haul/internal/core"
)

func TestBandwidthSettings(t *testing.T) {
	m := setup(t)
	m.current().Playlist = "music"
	m.q.Lists = []*core.Playlist{{Name: "music", SpeedLimit: 2 << 20}}
	m.selected["one"] = true
	m.action(",")
	m.dialog(nil, "b")
	if m.mode != "bandwidth" {
		t.Fatal(m.mode)
	}
	for _, solid := range []bool{true, false} {
		m.cfg.UI.TransparentBackground = !solid
		m.cfg.UI.ASCII = solid
		for _, size := range [][2]int{{32, 8}, {80, 24}, {256, 53}} {
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			view := ansi.Strip(m.View().Content)
			if !strings.Contains(view, "Bandwidth") || size[0] >= 80 && (!strings.Contains(view, "Limit per file") || !strings.Contains(view, "first.tar") || !strings.Contains(view, "2.0 MiB/s")) {
				t.Fatal(view)
			}
		}
	}
	for range 2 {
		m.dialog(nil, "down")
	}
	m.Update(tea.WindowSizeMsg{Width: 32, Height: 8})
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "music") || !strings.Contains(v, "10 B/s") {
		t.Fatal(v)
	}
	m.dialog(nil, "enter")
	m.input.SetValue("no")
	if m.dialog(nil, "enter") != nil || m.mode != "rate" || m.notice == "" {
		t.Fatal("invalid rate accepted")
	}
	m.input.SetValue("8 Mbps")
	if m.dialog(nil, "enter") == nil || m.rateRequest.Playlist != "music" || m.rateRequest.SpeedLimit != 1000000 {
		t.Fatal(m.rateRequest)
	}
	m.dialog(nil, "down")
	m.dialog(nil, "enter")
	m.q.Jobs = m.q.Jobs[1:]
	m.refresh()
	m.input.SetValue("2MiB")
	if m.dialog(nil, "enter") != nil || m.mode != "rate" {
		t.Fatal("retargeted missing file")
	}
	m.dialog(nil, "esc")
	m.dialog(nil, "down")
	m.dialog(nil, "enter")
	m.input.SetValue("2MiB")
	m.dialog(nil, "enter")
	if m.graphLimit != 2<<20 || m.mode != "bandwidth" {
		t.Fatal(m.mode, m.graphLimit)
	}
	m.dialog(nil, "esc")
	m.dialog(nil, "esc")
	if m.mode != "" {
		t.Fatal(m.mode)
	}
}
