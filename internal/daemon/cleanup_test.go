package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"haul/internal/core"
)

func mediaAttempt(t *testing.T, m *manager) {
	t.Helper()
	if err := m.dispatch(time.Now()); err != nil {
		t.Fatal(err)
	}
	finishMedia(t, m, false)
}

func TestAutomaticMediaCleanup(t *testing.T) {
	for _, change := range []bool{false, true} {
		m := mediaFixture(t)
		tool := filepath.Join(os.Getenv("PATH"), "yt-dlp")
		if err := os.WriteFile(tool, []byte("#!/bin/sh\necho partial >media.f398.mp4.part\nexit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
		ids := must(t, m, core.Request{Op: "add-media", URLs: []string{"https://example.org/clip"}, Media: &core.Media{}})
		mediaAttempt(t, m)
		j := m.q.Jobs[0]
		paths, _ := filepath.Glob(filepath.Join(filepath.Dir(j.Path), ".haul-media-*", "media.f398.mp4.part"))
		if j.State != core.Failed || len(paths) != 1 {
			t.Fatal("lost failed workspace")
		}
		if change {
			if err := os.WriteFile(paths[0], []byte("user data"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		s, q, err := openStore()
		if err != nil {
			t.Fatal(err)
		}
		defer s.db.Close()
		m.q = q
		must(t, m, core.Request{Op: "restart", IDs: ids})
		if err := os.WriteFile(tool, []byte("#!/bin/sh\necho verified >media.mkv\necho 'HAUL_DONE mkv'\n"), 0700); err != nil {
			t.Fatal(err)
		}
		mediaAttempt(t, m)
		if m.q.Jobs[0].State != core.Completed {
			t.Fatal(m.q.Jobs[0].Problem)
		}
		if data, err := os.ReadFile(paths[0]); change && string(data) != "user data" || !change && !os.IsNotExist(err) {
			t.Fatal("unexpected leftover", change, err)
		}
		if data, err := os.ReadFile(j.Path); err != nil || string(data) != "verified\n" {
			t.Fatal("lost output")
		}
	}
}

func TestManualCleanup(t *testing.T) {
	for _, kind := range []string{"legacy", "failed", "changed", "symlink", "hardlink", "extra", "expired", "output", "active", "foreign"} {
		t.Run(kind, func(t *testing.T) {
			m := mediaFixture(t)
			ids := must(t, m, core.Request{Op: "add-media", URLs: []string{"https://page/clip"}, Media: &core.Media{}})
			j := m.q.Jobs[0]
			dir, err := os.MkdirTemp(filepath.Dir(j.Path), ".haul-media-"+ids[0]+"-")
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, "media.f251-20.webm.part")
			if err := os.WriteFile(file, []byte("partial"), 0600); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "symlink":
				err = os.Symlink(file, filepath.Join(dir, "media.mp4"))
			case "hardlink":
				err = os.Link(file, filepath.Join(dir, "media.mp4"))
			case "extra":
				err = os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("keep"), 0600)
			case "foreign":
				err = os.Rename(dir, dir+"-copy")
			}
			if err != nil {
				t.Fatal(err)
			}
			mediaAttempt(t, m)
			if j.State != core.Completed {
				t.Fatal(j.State, j.Problem)
			}
			if kind == "failed" {
				j.State = core.Failed
			}
			if kind == "active" {
				m.running[j.ID] = &flight{media: true}
			}
			p := m.previewCleanup().Preview
			switch kind {
			case "failed", "symlink", "hardlink", "extra", "active", "foreign":
				if p.Key != "" || len(p.Items) != 0 {
					t.Fatal("offered unsafe cleanup", p)
				}
				return
			}
			if p.Key == "" || len(p.Items) != 1 || p.Items[0].Done != 7 || p.Items[0].Path != file {
				t.Fatal(p)
			}
			if m.commitCleanup("invalid").Error == "" {
				t.Fatal("accepted invalid key")
			}
			switch kind {
			case "changed":
				err = os.WriteFile(file, []byte("changed"), 0600)
			case "expired":
				m.cleanup.expires = time.Now().Add(-time.Second)
			case "output":
				err = os.WriteFile(j.Path, []byte("new"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			res := m.commitCleanup(p.Key)
			if m.commitCleanup(p.Key).Error == "" {
				t.Fatal("accepted replay")
			}
			_, err = os.Stat(file)
			if kind == "legacy" {
				if !os.IsNotExist(err) || res.Counts().Applied != 1 {
					t.Fatal(res, err)
				}
				if _, err = os.Stat(dir); !os.IsNotExist(err) {
					t.Fatal("workspace remains")
				}
			} else if err != nil || res.Counts().Applied != 0 {
				t.Fatal("removed changed files", res, err)
			}
			if _, err = os.Stat(j.Path); err != nil || len(m.q.Jobs) != 1 {
				t.Fatal("lost file or history")
			}
		})
	}
}
