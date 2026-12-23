package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"haul/internal/core"
)

func TestCommittedNotifications(t *testing.T) {
	m := testManager(t)
	var sent []notice
	m.store.emit = func(n notice) { sent = append(sent, n) }
	ids := must(t, m, core.Request{Op: "add", URLs: []string{"http://localhost/a?token=hidden", "http://localhost/b", "http://localhost/c"}})
	j := m.q.Jobs[0]
	if j.BatchID == "" || j.BatchID != m.q.Jobs[1].BatchID {
		t.Fatal("missing batch")
	}
	j.State = core.Completed
	for range 2 {
		if err := m.persist(j); err != nil {
			t.Fatal(err)
		}
	}
	if len(sent) != 1 || strings.Contains(sent[0].body, "hidden") {
		t.Fatal("duplicate or secret")
	}
	s, q, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	s.emit = m.store.emit
	m.store, m.q = s, q
	must(t, m, core.Request{Op: "cancel", IDs: ids[1:2]})
	must(t, m, core.Request{Op: "remove", IDs: ids[2:]})
	if len(sent) != 2 || sent[1].body != "1 completed, 0 failed, 1 cancelled, 1 skipped" {
		t.Fatal(sent)
	}
}

func TestPlaylistRuns(t *testing.T) {
	m := testManager(t)
	summaries := 0
	m.store.emit = func(n notice) {
		if n.kind == "summary" {
			summaries++
		}
	}
	must(t, m, core.Request{Op: "playlist-create", Playlist: "music"})
	add := func(name string) string {
		return must(t, m, core.Request{Op: "add", URLs: []string{"http://localhost/" + name}, Playlist: "music"})[0]
	}
	first := add("one")
	second := add("two")
	must(t, m, core.Request{Op: "pause", IDs: []string{second}})
	m.q.Jobs[0].State = core.Failed
	if err := m.persist(m.q.Jobs[0]); err != nil {
		t.Fatal(err)
	}
	third := add("three")
	must(t, m, core.Request{Op: "cancel", IDs: []string{second}})
	if summaries != 0 {
		t.Fatal("settled while pending")
	}
	must(t, m, core.Request{Op: "cancel", IDs: []string{third}})
	if summaries != 1 {
		t.Fatal("missing summary")
	}
	must(t, m, core.Request{Op: "retry", IDs: []string{first}})
	must(t, m, core.Request{Op: "cancel", IDs: []string{first}})
	if summaries != 2 {
		t.Fatal("retry did not start a new run")
	}
}

func TestNoNoticeOnRollback(t *testing.T) {
	m := testManager(t)
	must(t, m, core.Request{Op: "add", URLs: []string{"http://localhost/a"}})
	m.store.emit = func(n notice) { t.Fatal("notification before commit") }
	if _, err := m.store.db.Exec("CREATE TRIGGER reject_update BEFORE INSERT ON jobs BEGIN SELECT RAISE(ABORT,'rejected'); END"); err != nil {
		t.Fatal(err)
	}
	m.q.Jobs[0].State = core.Failed
	if err := m.persist(m.q.Jobs[0]); err == nil {
		t.Fatal("expected rollback")
	}
}

func TestNoticePreferences(t *testing.T) {
	m := testManager(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sent := make(chan notice, 8)
	send := func(_ context.Context, n notice) { sent <- n }
	if notifier(ctx, m.cfg, time.Now, send) != nil {
		t.Fatal("master switch")
	}
	m.cfg.Desktop.Notifications = true
	m.cfg.Desktop.Quiet = "23:00-07:00"
	hour := 1
	emit := notifier(ctx, m.cfg, func() time.Time { return time.Date(2026, 1, 1, hour, 0, 0, 0, time.Local) }, send)
	emit(notice{kind: core.Completed})
	hour = 12
	emit(notice{kind: core.Completed, count: 10})
	emit(notice{kind: "summary", body: "ten"})
	select {
	case n := <-sent:
		if n.body != "ten" {
			t.Fatal(n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout")
	}
	emit(notice{kind: core.Failed})
	emit(notice{kind: core.Completed})
	select {
	case n := <-sent:
		if n.kind != "burst" {
			t.Fatal(n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout")
	}
}

func TestDesktopTimeout(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	desktopSender()(context.Background(), notice{})
	m := testManager(t)
	m.cfg.Desktop.Notifications = true
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan struct{}, 1)
	emit := notifier(ctx, m.cfg, time.Now, func(ctx context.Context, n notice) { <-ctx.Done(); finished <- struct{}{} })
	for range 200 {
		emit(notice{kind: "summary"})
	}
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("unbounded desktop work")
	}
}

func TestNotificationIcon(t *testing.T) {
	root := t.TempDir()
	icon := filepath.Join(root, "share/icons/hicolor/64x64/apps/haul-notification.png")
	if err := os.MkdirAll(filepath.Dir(icon), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(icon, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if notificationIcon(filepath.Join(root, "bin/haul")) != icon {
		t.Fatal("custom installation prefix ignored")
	}
	t.Setenv("PATH", root)
	t.Setenv("OUTPUT", filepath.Join(root, "args"))
	fake := `#!/bin/sh
if [ "$1" = --help ]; then echo "$FLAGS"; exit 0; fi
printf '%s\n' "$@" > "$OUTPUT"
`
	if err := os.WriteFile(filepath.Join(root, "notify-send"), []byte(fake), 0700); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--icon", "--app-icon"} {
		t.Setenv("FLAGS", flag)
		desktopSender()(context.Background(), notice{title: "Haul", body: "--test"})
		got, err := os.ReadFile(os.Getenv("OUTPUT"))
		exe, _ := os.Executable()
		want := "--app-name=Haul\n" + flag + "=" + notificationIcon(exe) + "\n--\nHaul\n--test\n"
		if err != nil || string(got) != want {
			t.Fatalf("%s: %q %v", flag, got, err)
		}
	}
}
