package media

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"haul/internal/core"
)

func TestZen(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("XDG_DATA_HOME", root)
	if err := os.MkdirAll(core.Dir("CONFIG"), 0700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(root, "private profile")
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "cookies.sqlite"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(core.Dir("CONFIG"), "zen-profile"), []byte(profile+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	for _, tool := range []string{"node", "yt-dlp", "ffmpeg", "ffprobe"} {
		if err := os.WriteFile(filepath.Join(root, tool), []byte("#!/bin/sh\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	opt := core.Media{Zen: true}
	for _, page := range []string{"https://www.youtube.com.evil.test/watch?v=a", "http://www.youtube.com/watch?v=a", "https://www.youtube.com/redirect?q=bad", "https://other.test/"} {
		if _, _, err := command(context.Background(), page, opt); err == nil {
			t.Fatal(page)
		}
	}
	cmd, closeFiles, err := command(context.Background(), "https://www.youtube.com/watch?v=jGwO_UgTS7I", opt)
	if err != nil {
		t.Fatal(err)
	}
	defer closeFiles()
	args := strings.Join(cmd.Args, " ")
	if strings.Contains(args, profile) || !strings.Contains(args, "--cookies-from-browser firefox:/proc/self/fd/3::none") || len(cmd.ExtraFiles) != 1 {
		t.Fatal("unsafe browser arguments")
	}
	if (core.Media{Zen: true, Cookies: true}).Validate() == nil {
		t.Fatal("mixed cookies")
	}
}

func TestPrivateYouTubeTool(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	t.Setenv("XDG_DATA_HOME", root)
	folder := filepath.Join(core.Dir("DATA"), "youtube", "bin")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{filepath.Join(folder, "yt-dlp"), filepath.Join(root, "ffmpeg"), filepath.Join(root, "ffprobe")} {
		if err := os.WriteFile(name, []byte("#!/bin/sh\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"-0123456789", "_0123456789"} {
		page := "https://www.youtube.com/watch?v=" + id
		if !core.YouTube(page) {
			t.Error(id)
		}
		cmd, cleanup, err := command(context.Background(), page, core.Media{})
		if err != nil {
			t.Error(err)
			continue
		}
		cleanup()
		if cmd.Path != filepath.Join(folder, "yt-dlp") {
			t.Error("private tool missing")
		}
	}
}
