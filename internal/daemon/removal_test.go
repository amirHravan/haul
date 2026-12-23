package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"haul/internal/core"
)

func TestRefuseUnsafeStage(t *testing.T) {
	for _, kind := range []string{"symlink", "extra", "directory", "foreign"} {
		t.Run(kind, func(t *testing.T) {
			j := &core.Job{ID: "abc", Path: filepath.Join(t.TempDir(), "file"), State: core.Paused}
			if err := os.Mkdir(j.Stage(), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(j.Payload()+".aria2", []byte("control"), 0600); err != nil {
				t.Fatal(err)
			}
			var err error
			switch kind {
			case "symlink":
				err = os.Symlink(j.Path, j.Payload())
			case "directory":
				err = os.Mkdir(j.Payload(), 0700)
			case "extra":
				err = os.WriteFile(filepath.Join(j.Stage(), "extra"), nil, 0600)
			case "foreign":
				err = os.WriteFile(j.Payload(), []byte("unowned"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if deleteFiles(j) == nil {
				t.Fatal("accepted unsafe stage")
			}
			if _, err := os.Lstat(j.Payload() + ".aria2"); err != nil {
				t.Fatal("changed checkpoint before validation", err)
			}
		})
	}
}

func stagedJob(t *testing.T, m *manager, name string) *core.Job {
	t.Helper()
	j := &core.Job{ID: core.ID(), Path: filepath.Join(m.cfg.Downloads.Directory, name), State: core.Paused, Manual: true, Done: 4, Total: 8}
	owned, err := prepareStage(*j)
	if err != nil {
		t.Fatal(err)
	}
	j.Owned = owned
	for _, p := range []string{j.Payload(), j.Payload() + ".aria2"} {
		if err := os.WriteFile(p, []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	checkpointOwnership(j)
	m.q.Jobs = append(m.q.Jobs, j)
	if err := m.persist(j); err != nil {
		t.Fatal(err)
	}
	return j
}

func removalRequest(t *testing.T, m *manager, ids ...string) core.Request {
	t.Helper()
	r := core.Request{Op: "preview-remove", IDs: ids, Delete: true, ExactIDs: true}
	p := m.previewRemoval(r).Preview
	if p == nil || p.Key == "" {
		t.Fatalf("preview refused %+v", p)
	}
	r.Op, r.Confirmation = "commit-remove", p.Key
	return r
}

func commitRemoval(t *testing.T, m *manager, r core.Request) core.Response {
	t.Helper()
	reply := make(chan []byte, 1)
	m.beginRemoval(request{msg: r, reply: reply})
	if err := m.advanceRemoval(time.Now()); err != nil {
		t.Fatal(err)
	}
	var res core.Response
	if err := json.Unmarshal(<-reply, &res); err != nil {
		t.Fatal(err)
	}
	return res
}

func TestRemovalConfirmation(t *testing.T) {
	m := testManager(t)
	a, b := stagedJob(t, m, "a"), stagedJob(t, m, "b")
	r := removalRequest(t, m, a.ID, b.ID)
	if res := commitRemoval(t, m, r); res.Error == "" {
		t.Fatal("missing multi-delete confirmation accepted")
	}
	r.DeleteMany = true
	wrong := r
	wrong.IDs = []string{a.ID}
	if res := commitRemoval(t, m, wrong); res.Error == "" {
		t.Fatal("changed selection accepted")
	}
	if err := os.Rename(a.Payload(), a.Payload()+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.Payload(), []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(a.Payload() + ".old"); err != nil {
		t.Fatal(err)
	}
	res := commitRemoval(t, m, r)
	if res.Counts().Applied != 1 || res.Counts().Skipped != 1 || len(m.q.Jobs) != 1 || m.q.Jobs[0] != a {
		t.Fatalf("replaced partial %+v", res)
	}
	if data, err := os.ReadFile(a.Payload()); err != nil || string(data) != "safe" {
		t.Fatal("replacement damaged", err)
	}
	if res := commitRemoval(t, m, r); res.Error == "" {
		t.Fatal("confirmation replay")
	}
}

func TestRemovalFinishAndReplacement(t *testing.T) {
	m := testManager(t)
	m.reset()
	j := stagedJob(t, m, "finish")
	j.State, j.Total, j.Manual = core.Active, 4, false
	m.running[j.ID] = &flight{gid: "live", cancel: func() {}}
	r := removalRequest(t, m, j.ID)
	reply := make(chan []byte, 1)
	m.beginRemoval(request{msg: r, reply: reply})
	if !m.held(j.ID) {
		t.Fatal("missing dispatch hold")
	}
	if err := m.advanceRemoval(time.Now()); err != nil || len(reply) != 0 {
		t.Fatal("did not wait for writer", err)
	}
	delete(m.running, j.ID)
	if err := os.Remove(j.Payload() + ".aria2"); err != nil {
		t.Fatal(err)
	}
	if err := m.finish(j); err != nil {
		t.Fatal(err)
	}
	if err := m.advanceRemoval(time.Now()); err != nil {
		t.Fatal(err)
	}
	var res core.Response
	if err := json.Unmarshal(<-reply, &res); err != nil || res.Counts().Skipped != 1 {
		t.Fatal("finish was not skipped", err, res)
	}
	r = removalRequest(t, m, j.ID)
	if err := os.Rename(j.Path, j.Path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(j.Path, []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	if res := commitRemoval(t, m, r); res.Counts().Skipped != 1 {
		t.Fatalf("replacement %+v", res)
	}
	if data, err := os.ReadFile(j.Path); err != nil || string(data) != "safe" {
		t.Fatal("replacement damaged", err)
	}
}

func TestRemovalRecovery(t *testing.T) {
	m := testManager(t)
	for _, name := range []string{"before", "moved", "unlinked", "replacement"} {
		j := stagedJob(t, m, name)
		j.Removal = filepath.Join(filepath.Dir(j.Path), ".haul-delete-"+core.ID())
		if err := m.persist(j); err != nil {
			t.Fatal(err)
		}
		switch name {
		case "moved":
			if err := moveExclusive(j.Stage(), j.Removal); err != nil {
				t.Fatal(err)
			}
		case "unlinked", "replacement":
			if err := deleteFiles(j); err != nil {
				t.Fatal(err)
			}
			if name == "replacement" {
				if err := os.WriteFile(j.Stage(), []byte("safe"), 0600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	s, q, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	restarted := &manager{store: s, q: q}
	if err := restarted.recoverRemovals(); err != nil {
		t.Fatal(err)
	}
	if len(restarted.q.Jobs) != 3 {
		t.Fatal("wrong recovery count")
	}
	for _, j := range restarted.q.Jobs {
		if j.Problem == "" || !j.Manual {
			t.Fatal("interrupted job released")
		}
		path := j.Payload()
		want := "data"
		if j.Removal != "" {
			path = filepath.Join(j.Removal, "payload")
		}
		if j.Name() == "replacement" {
			path, want = j.Stage(), "safe"
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatal("recovery lost data", err)
		}
	}
}

func TestFailedUnlinkRetainsRecord(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory write permissions")
	}
	m := testManager(t)
	j := stagedJob(t, m, "readonly")
	if err := os.Chmod(j.Stage(), 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		os.Chmod(j.Stage(), 0700)
		if j.Removal != "" {
			os.Chmod(j.Removal, 0700)
		}
	})
	checkpointOwnership(j)
	res := commitRemoval(t, m, removalRequest(t, m, j.ID))
	if res.Counts().Failed != 1 || len(m.q.Jobs) != 1 || j.Problem == "" {
		t.Fatalf("failed unlink %+v", res)
	}
	path := j.Stage()
	if j.Removal != "" {
		path = j.Removal
	}
	if data, err := os.ReadFile(filepath.Join(path, "payload")); err != nil || string(data) != "data" {
		t.Fatal("failed unlink lost data", err)
	}
}

func TestLegacyRemovalRefusesUnverifiedFile(t *testing.T) {
	m := testManager(t)
	var j core.Job
	if err := json.Unmarshal([]byte(`{"ID":"abc","State":"completed","Done":4}`), &j); err != nil {
		t.Fatal(err)
	}
	j.Path = filepath.Join(t.TempDir(), "legacy")
	if err := os.WriteFile(j.Path, []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Lstat(j.Path)
	if err != nil {
		t.Fatal(err)
	}
	rememberFile(&j, f)
	m.q.Jobs = []*core.Job{&j}
	r := core.Request{Op: "remove", IDs: []string{j.ID}, Delete: true}
	if m.command(r).Error == "" {
		t.Fatal("unconfirmed deletion accepted")
	}
	if p := m.previewRemoval(r).Preview; p.Key != "" || p.Items[0].Reason == "" {
		t.Fatal("legacy ownership silently assumed")
	}
}
