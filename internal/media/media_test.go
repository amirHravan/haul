package media

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"haul/internal/core"
)

func TestLocalMedia(t *testing.T) {
	if err := Available(); err != nil {
		t.Skip(err)
	}
	root := t.TempDir()
	t.Setenv("HOME", root)
	name := filepath.Join(root, "tone.mp3")
	if err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=1", name).Run(); err != nil {
		t.Fatal(err)
	}
	cookies := filepath.Join(root, "cookies")
	if err := os.WriteFile(cookies, []byte("# Netscape HTTP Cookie File\n127.0.0.1\tFALSE\t/\tFALSE\t2147483647\tsession\tfixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HAUL_MEDIA_COOKIES", cookies)
	files := http.FileServer(http.Dir(root))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("session"); err != nil || c.Value != "fixture" {
			w.WriteHeader(403)
			return
		}
		files.ServeHTTP(w, r)
	}))
	defer server.Close()
	j := core.Job{ID: "local", URL: server.URL + "/tone.mp3", Path: filepath.Join(root, "out.mp3"), Media: &core.Media{Audio: true, Cookies: true}}
	if err := os.Mkdir(j.Stage(), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	info, err := Preview(ctx, j.URL, *j.Media, false)
	if err != nil || len(info.Formats) == 0 {
		t.Fatal(info, err)
	}
	var downloaded bool
	if err := Download(ctx, j, t.TempDir(), func(p Progress) {
		if p.Done > 0 {
			downloaded = true
		}
	}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(j.Payload())
	want, _ := os.ReadFile(name)
	if err != nil || string(got) != string(want) || !downloaded {
		t.Fatal(err, len(got), len(want), downloaded)
	}
}
