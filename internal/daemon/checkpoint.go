package daemon

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"

	"haul/internal/core"
	"haul/internal/engine"
)

const maxBackup = 1 << 20

func (m *manager) backupCheckpoint(j *core.Job) error {
	if j.Owned == nil || j.Owned.Control.Size <= 0 || j.Owned.Control.Size > maxBackup || j.Done <= 0 {
		return nil
	}
	if _, _, err := engine.Checkpoint(*j); err != nil {
		return nil
	}
	control, err := os.ReadFile(j.Payload() + ".aria2")
	if err != nil || int64(len(control)) != j.Owned.Control.Size {
		return nil
	}
	if _, err := stageSafe(j, false); err != nil {
		return nil
	}
	_, err = m.store.db.Exec("INSERT OR REPLACE INTO checkpoints VALUES(?,?)", j.ID, control)
	return err
}

// Repair only replays a previously parsed control file for exactly the
// checkpointed payload. Never construct piece boundaries from file size.
func (m *manager) repair(j *core.Job) error {
	files, err := inspectStage(j.Stage())
	if err != nil || j.Owned == nil || j.Owned.Writing || !sameObject(files.Stage, j.Owned.Stage) || files.Payload != j.Owned.Payload || files.Payload.Inode == 0 {
		return errOwnership
	}
	var saved []byte
	if m.store.db.QueryRow("SELECT data FROM checkpoints WHERE id=?", j.ID).Scan(&saved) != nil || int64(len(saved)) != j.Owned.Control.Size || len(saved) == 0 {
		return errors.New("no matching checkpoint backup")
	}
	path := j.Payload() + ".aria2"
	if files.Control.Inode != 0 {
		if !sameObject(files.Control, j.Owned.Control) || files.Control.Size >= int64(len(saved)) {
			return errOwnership
		}
		data, err := os.ReadFile(path)
		if err != nil || !bytes.HasPrefix(saved, data) {
			return errOwnership
		}
	}
	if err := m.release(j.ID); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(j.Path), ".haul-repair-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(saved)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if current, err := inspectStage(j.Stage()); err != nil || current != files {
		return errOwnership
	}
	if files.Control.Inode != 0 {
		if err := moveExclusive(path, filepath.Join(filepath.Dir(j.Path), ".haul-damaged-"+j.ID+"-"+core.ID())); err != nil {
			return err
		}
	}
	if err := moveExclusive(f.Name(), path); err != nil {
		return err
	}
	checkpointOwnership(j)
	j.Recheck = true
	return nil
}
