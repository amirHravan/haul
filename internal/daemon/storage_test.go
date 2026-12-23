package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"haul/internal/core"
)

func TestStorageChecks(t *testing.T) {
	if requireSpace(1, 4096, 4096) != nil || requireSpace(0, 4096, 1) == nil || requireSpace(2, 4096, 8193) == nil {
		t.Fatal("free-space boundary")
	}
	root := t.TempDir()
	j := core.Job{Path: filepath.Join(root, "missing", "file")}
	if checkStorage(j, core.Source{}) == nil {
		t.Fatal("accepted missing directory")
	}
	j.Path = filepath.Join(root, "file")
	if err := checkStorage(j, core.Source{}); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatal("leaked capability probe")
	}
	if os.Geteuid() != 0 {
		if err := os.Chmod(root, 0500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(root, 0700)
		if checkStorage(j, core.Source{}) == nil {
			t.Fatal("accepted unwritable directory")
		}
	}
}

func TestPublicationCrashBoundaries(t *testing.T) {
	for _, linked := range []bool{false, true} {
		m := testManager(t)
		j := stagedJob(t, m, "out")
		j.State, j.Total = core.Publishing, 4
		if err := os.Remove(j.Payload() + ".aria2"); err != nil {
			t.Fatal(err)
		}
		if err := m.persist(j); err != nil {
			t.Fatal(err)
		}
		if linked {
			if err := publish(j); err != nil {
				t.Fatal(err)
			}
		}
		s, q, err := openStore()
		if err != nil {
			t.Fatal(err)
		}
		defer s.db.Close()
		m.store, m.q = s, q
		if err := m.finish(q.Jobs[0]); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(j.Path)
		if err != nil || string(b) != "data" || q.Jobs[0].State != core.Completed {
			t.Fatal("publication recovery", err)
		}
	}
}

func TestOldSQLiteJob(t *testing.T) {
	m := testManager(t)
	if _, err := m.store.db.Exec(`INSERT INTO jobs VALUES('old',0,'{"ID":"old","State":"paused","Manual":true,"ETag":"tag","Done":10}')`); err != nil {
		t.Fatal(err)
	}
	s, q, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	if len(q.Jobs) != 1 || !q.Jobs[0].Manual || q.Jobs[0].ETag != "tag" || q.Jobs[0].Done != 10 || q.Jobs[0].Owned != nil {
		t.Fatal("changed legacy job")
	}
}
