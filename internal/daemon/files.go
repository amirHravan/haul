package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"

	"haul/internal/core"
)

var errOwnership = errors.New("file changed or ownership unknown, keeping data")

func stamp(info os.FileInfo) core.FileStamp {
	st := info.Sys().(*syscall.Stat_t)
	return core.FileStamp{Device: uint64(st.Dev), Inode: st.Ino, Size: info.Size(), Changed: st.Ctim.Nano(), Modified: st.Mtim.Nano()}
}

func sameObject(a, b core.FileStamp) bool {
	return a.Inode != 0 && a.Inode == b.Inode && a.Device == b.Device
}

// Inspect the entire stage before touching either half of a checkpoint.
func inspectStage(path string) (core.Ownership, error) {
	var files core.Ownership
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return files, nil
	}
	if err != nil || !info.IsDir() {
		return files, errOwnership
	}
	files.Stage = stamp(info)
	entries, err := os.ReadDir(path)
	if err != nil {
		return files, err
	}
	for _, entry := range entries {
		f, err := entry.Info()
		if err != nil || !f.Mode().IsRegular() {
			return files, errOwnership
		}
		switch entry.Name() {
		case "payload":
			files.Payload = stamp(f)
		case "payload.aria2":
			files.Control = stamp(f)
		default:
			return files, errOwnership
		}
	}
	return files, nil
}

// Only a directory created for this job can establish ownership. Old jobs
// without evidence may still resume, but deletion fails closed.
func prepareStage(j core.Job) (*core.Ownership, error) {
	if err := os.MkdirAll(filepath.Dir(j.Path), 0700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(j.Stage(), 0700); err == nil {
		files, err := inspectStage(j.Stage())
		if err != nil || files.Payload.Inode != 0 || files.Control.Inode != 0 {
			return nil, errOwnership
		}
		return &files, nil
	} else if !os.IsExist(err) {
		return nil, err
	}
	files, err := inspectStage(j.Stage())
	if err != nil {
		return nil, err
	}
	if j.Owned != nil && !stageMatches(*j.Owned, files, j.Owned.Writing) {
		return nil, errOwnership
	}
	return j.Owned, nil
}

// aria2 rewrites the control file and grows the payload while running.
func stageMatches(want, got core.Ownership, live bool) bool {
	if !sameObject(want.Stage, got.Stage) {
		return false
	}
	if live {
		return want.Payload.Inode == 0 || sameObject(want.Payload, got.Payload)
	}
	return want == got
}

func checkpointOwnership(j *core.Job) {
	if j.Owned == nil {
		return
	}
	files, err := inspectStage(j.Stage())
	if err == nil && stageMatches(*j.Owned, files, true) {
		j.Owned = &files
	}
}

func stageSafe(j *core.Job, live bool) (core.Ownership, error) {
	files, err := inspectStage(j.Stage())
	if err != nil {
		return files, err
	}
	if files.Stage.Inode == 0 {
		if j.Done > 0 || j.Owned != nil && j.Owned.Stage.Inode != 0 {
			return files, errOwnership
		}
		return files, nil
	}
	if j.Owned == nil || !stageMatches(*j.Owned, files, live) {
		return files, errOwnership
	}
	return files, nil
}

func removeStage(path string, files core.Ownership) error {
	if files.Stage.Inode == 0 {
		return nil
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	dir, err := root.Stat(".")
	if err != nil || !sameObject(files.Stage, stamp(dir)) {
		return errOwnership
	}
	for _, name := range []string{"payload.aria2", "payload"} {
		want := files.Payload
		if name == "payload.aria2" {
			want = files.Control
		}
		if want.Inode == 0 {
			continue
		}
		f, err := root.Lstat(name)
		if err != nil || !f.Mode().IsRegular() || stamp(f) != want {
			return errOwnership
		}
		if err := root.Remove(name); err != nil {
			return err
		}
	}
	if f, err := os.Lstat(path); err != nil || !f.IsDir() || !sameObject(files.Stage, stamp(f)) {
		return errOwnership
	}
	return unix.Rmdir(path)
}

func cleanStage(j *core.Job) error {
	// An explicitly confirmed restart may have no checkpoint left to remove.
	if _, err := os.Lstat(j.Stage()); os.IsNotExist(err) {
		return nil
	}
	files, err := stageSafe(j, false)
	if err != nil {
		return err
	}
	return removeStage(j.Stage(), files)
}

func ownedFiles(j *core.Job, live bool) (core.Ownership, error) {
	if j.State != core.Completed {
		return stageSafe(j, live)
	}
	f, err := os.Lstat(j.Path)
	if err != nil || !f.Mode().IsRegular() || j.Owned == nil || j.Owned.Published != stamp(f) || j.Owned.Published.Device != j.Device || j.Owned.Published.Inode != j.Inode || j.Done != f.Size() {
		return core.Ownership{}, errOwnership
	}
	if _, err := os.Lstat(j.Stage()); !os.IsNotExist(err) {
		return core.Ownership{}, errOwnership
	}
	return *j.Owned, nil
}

func removalSource(j *core.Job) string {
	if j.State == core.Completed {
		return j.Path
	}
	return j.Stage()
}

func moveExclusive(src, dst string) error {
	return unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
}

// Removal is persisted before this call. Isolate the object under a fresh
// name and check what actually moved before unlinking anything.
func deleteFiles(j *core.Job) error {
	files, err := ownedFiles(j, false)
	if err != nil {
		return err
	}
	if j.Removal == "" {
		return errors.New("missing removal intent")
	}
	if files.Stage.Inode == 0 && files.Published.Inode == 0 {
		return nil
	}
	if err := moveExclusive(removalSource(j), j.Removal); err != nil {
		return err
	}
	if j.State == core.Completed {
		f, err := os.Lstat(j.Removal)
		if err != nil || !f.Mode().IsRegular() {
			return errOwnership
		}
		got := stamp(f)
		got.Changed = files.Published.Changed // rename changes ctime
		if got != files.Published {
			return errOwnership
		}
		return unix.Unlink(j.Removal)
	}
	got, err := inspectStage(j.Removal)
	got.Stage.Changed = files.Stage.Changed
	if err != nil || files != got {
		return errOwnership
	}
	return removeStage(j.Removal, files)
}
