package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestGraphRange(t *testing.T) {
	m := setup(t)
	m.cfg.UI.ASCII = true
	const mb = 1 << 20
	m.history[""] = []int64{12 * mb, mb, mb, mb, mb}
	graph := func(n int) string { return ansi.Strip(m.graph("", n)) }
	if !strings.Contains(graph(40), "12 MiB/s") {
		t.Fatal(graph(40))
	}
	m.history[""] = append(m.history[""], mb)
	if !strings.Contains(graph(40), "1 MiB/s") || !strings.Contains(graph(15), "^") {
		t.Fatal(graph(40), graph(15))
	}
	m.history[""] = append(m.history[""], 2*mb)
	if !strings.Contains(graph(40), "2 MiB/s") {
		t.Fatal(graph(40))
	}
	m.graphLimit = mb
	m.history[""] = []int64{0, -1, 2 * mb}
	if !strings.Contains(graph(40), ". ^") {
		t.Fatal(graph(40))
	}
}
func TestGraphIdle(t *testing.T) {
	m := setup(t)
	m.q.Jobs = nil
	m.sample()
	if len(m.history) != 0 {
		t.Fatal(m.history)
	}
}
