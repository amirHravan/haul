package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"haul/internal/core"
	"haul/internal/media"
)

func mediaFixture(t *testing.T) *manager {
	m := testManager(t)
	root := t.TempDir()
	t.Setenv("PATH", root)
	t.Setenv("HAUL_MEDIA_COOKIES", filepath.Join(root, "private"))
	for file, data := range map[string]string{
		"private": "cookie", "ffmpeg": "#!/bin/sh\nexit 0", "ffprobe": "#!/bin/sh\necho video",
		"yt-dlp": `#!/bin/sh
read -r page
case "$*" in *secret*|*private*) exit 42;; esac
case "$*" in
 *--flat-playlist*) echo '{"entries":[{"webpage_url":"https://page/one","url":"https://expired/secret"},{"url":"https://page/two"}]}' ; exit 0;;
esac
case "$page" in
 https://page/expired*) echo "secret" >&2; exit 1;;
 https://page/interrupt*) echo 'HAUL {"Phase":"processing"}'; /bin/sleep 30 & wait; exit 2;;
 https://page/unsupported*) exit 1;;
 https://page/unconfirmed*) echo data > media.mkv; exit 0;;
esac
echo 'HAUL {"Done":2,"Total":4,"Speed":1,"Phase":"downloading"}'
printf data >media.mkv
echo 'HAUL_DONE mkv'
`} {
		mode := os.FileMode(0700)
		if file == "private" {
			mode = 0600
		}
		if err := os.WriteFile(filepath.Join(root, file), []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	m.mediaEvents = make(chan mediaEvent, 64)
	ctx, cancel := context.WithCancel(context.Background())
	m.workerCtx = ctx
	t.Cleanup(func() { cancel(); m.workers.Wait() })
	return m
}

func finishMedia(t *testing.T, m *manager, stop bool) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for len(m.running) > 0 {
		select {
		case event := <-m.mediaEvents:
			if err := m.updateMedia(event); err != nil {
				t.Fatal(err)
			}
			if stop && event.sample != nil && event.sample.Phase == "processing" {
				must(t, m, core.Request{Op: "cancel", IDs: []string{event.id}})
				if err := m.dispatch(time.Now()); err != nil {
					t.Fatal(err)
				}
			}
		case <-timeout:
			t.Fatal("media worker did not stop")
		}
	}
}

func TestMediaJobs(t *testing.T) {
	m := mediaFixture(t)
	opt := core.Media{Height: 720, Language: "en", Cookies: true}
	info, err := media.Preview(m.workerCtx, "https://page/list?secret", opt, true)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := info.Pages()
	if err != nil || strings.Join(pages, ",") != "https://page/one,https://page/two" {
		t.Fatal(err, pages)
	}
	must(t, m, core.Request{Op: "playlist-create", Playlist: "course", Parallel: 1})
	ids := must(t, m, core.Request{Op: "add-media", Playlist: "course", URLs: pages, Media: &opt})
	for _, id := range ids {
		if err := m.dispatch(time.Now()); err != nil || len(m.running) != 1 || m.running[id] == nil {
			t.Fatal(err, m.running)
		}
		finishMedia(t, m, false)
	}
	for _, j := range m.q.Jobs {
		data, err := os.ReadFile(j.Path)
		if err != nil || string(data) != "data" || j.State != core.Completed || j.Total != 4 {
			t.Fatal(j.State, err, j.Problem)
		}
	}
}

func TestMediaFailures(t *testing.T) {
	for _, name := range []string{"expired", "unsupported", "unconfirmed", "interrupt", "missing"} {
		t.Run(name, func(t *testing.T) {
			m := mediaFixture(t)
			if name == "missing" {
				t.Setenv("PATH", t.TempDir())
			}
			must(t, m, core.Request{Op: "add-media", URLs: []string{"https://page/" + name + "?secret"}, Media: &core.Media{Format: "720"}})
			if err := m.dispatch(time.Now()); err != nil {
				t.Fatal(err)
			}
			finishMedia(t, m, name == "interrupt")
			j := m.q.Jobs[0]
			state := core.Failed
			if name == "interrupt" {
				state = core.Cancelled
			}
			if _, err := os.Lstat(j.Path); !os.IsNotExist(err) || j.State != state || strings.Contains(j.Problem, "secret") || j.ActionBlock("resume") == "" || j.ActionBlock("retry") == "" {
				t.Fatal(err, j.State, j.Problem)
			}
		})
	}
}

func TestZenPlaylist(t *testing.T) {
	m := mediaFixture(t)
	r := core.Request{Op: "add-zen", Media: &core.Media{Zen: true}, URLs: []string{"https://www.youtube.com/watch?v=jGwO_UgTS7I", "https://example.org/watch?v=test"}, MediaTitles: []string{"Intro / ML", "Two"}}
	if m.command(r).Error == "" || len(m.q.Jobs) > 0 {
		t.Fatal("accepted mixed targets")
	}
	r.URLs[1] = "https://www.youtube.com/watch?v=4b4MUYve_U8"
	must(t, m, r)
	if m.q.Jobs[0].Name() != "01 - Intro - ML.mkv" || !m.q.Jobs[1].Media.Zen {
		t.Fatal(m.q.Jobs[0].Name())
	}
}
