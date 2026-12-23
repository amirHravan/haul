package daemon

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"

	"haul/internal/core"
)

type store struct {
	db   *sql.DB
	emit func(notice)
}

func openStore() (store, core.Queue, error) {
	var q core.Queue
	db, e := sql.Open("sqlite", filepath.Join(core.Dir("DATA"), "haul.db"))
	s := store{db: db}
	if e != nil {
		return s, q, e
	}
	db.SetMaxOpenConns(1)
	_, e = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL;
 CREATE TABLE IF NOT EXISTS bandwidth(id INTEGER PRIMARY KEY CHECK(id=1),rate INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS runs(group_id TEXT,job TEXT,outcome TEXT,PRIMARY KEY(group_id,job));
 CREATE INDEX IF NOT EXISTS runs_job ON runs(job);
 CREATE TABLE IF NOT EXISTS checkpoints(id TEXT PRIMARY KEY,data BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS jobs(id TEXT PRIMARY KEY, position INTEGER, data BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS playlists(name TEXT PRIMARY KEY,data BLOB NOT NULL);`)
	if e != nil {
		return s, q, e
	}
	var saved int64
	if err := db.QueryRow("SELECT rate FROM bandwidth WHERE id=1").Scan(&saved); err == nil {
		if !validRate(saved) {
			return s, q, fmt.Errorf("invalid saved speed limit")
		}
		q.Bandwidth.Saved = &saved
	} else if err != sql.ErrNoRows {
		return s, q, err
	}
	load := func(query string, read func([]byte) error) error {
		rows, e := db.Query(query)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var raw []byte
			if e = rows.Scan(&raw); e != nil {
				return e
			}
			if e = read(raw); e != nil {
				return e
			}
		}
		return rows.Err()
	}
	e = load("SELECT data FROM jobs ORDER BY position", func(b []byte) error {
		j := new(core.Job)
		if e := json.Unmarshal(b, j); e != nil {
			return e
		}
		q.Jobs = append(q.Jobs, j)
		return nil
	})
	if e == nil {
		e = load("SELECT data FROM playlists ORDER BY rowid", func(b []byte) error {
			p := new(core.Playlist)
			if e := json.Unmarshal(b, p); e != nil {
				return e
			}
			q.Lists = append(q.Lists, p)
			return nil
		})
	}
	return s, q, e
}

// save only writes changed jobs. Positions are updated on structural edits.
func (s store) save(q core.Queue, changed map[string]bool, structure bool) error {
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	events := settlement{tx: tx, groups: map[string]bool{}}
	for i, j := range q.Jobs {
		if !changed[j.ID] {
			if structure {
				if _, e = tx.Exec("UPDATE jobs SET position=? WHERE id=?", i, j.ID); e != nil {
					return e
				}
			}
			continue
		}
		if err := events.track(j); err != nil {
			return err
		}
		b, e := json.Marshal(j)
		if e != nil {
			return e
		}
		if _, e = tx.Exec("INSERT OR REPLACE INTO jobs VALUES(?,?,?)", j.ID, i, b); e != nil {
			return e
		}
		if j.State == core.Completed || j.Owned == nil && j.Done == 0 {
			if _, err := tx.Exec("DELETE FROM checkpoints WHERE id=?", j.ID); err != nil {
				return err
			}
		}
		delete(changed, j.ID)
	}
	for id := range changed {
		if err := events.remove(id); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM checkpoints WHERE id=?", id); err != nil {
			return err
		}
		if _, e = tx.Exec("DELETE FROM jobs WHERE id=?", id); e != nil {
			return e
		}
	}
	if structure {
		if _, e = tx.Exec("DELETE FROM playlists"); e != nil {
			return e
		}
		for _, p := range q.Lists {
			b, e := json.Marshal(p)
			if e != nil {
				return e
			}
			if _, e = tx.Exec("INSERT INTO playlists VALUES(?,?)", p.Name, b); e != nil {
				return e
			}
		}
	}
	if err := events.finish(); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.emit != nil {
		for _, item := range events.items {
			s.emit(item)
		}
	}
	return nil
}

// Private staging directories keep a completed file invisible until publication.
// Link never replaces a destination. A persisted publishing state makes this
// operation repeatable across a crash between linking and committing completion.
func publish(j *core.Job) error {
	f, e := os.Lstat(j.Payload())
	if e != nil {
		return e
	}
	if !f.Mode().IsRegular() || j.Total > 0 && f.Size() != j.Total {
		return fmt.Errorf("download size mismatch")
	}
	if e = syncPath(j.Payload()); e != nil {
		return fmt.Errorf("sync payload before publication: %w", e)
	}
	if e = syncPath(j.Stage()); e != nil {
		return fmt.Errorf("sync checkpoint directory: %w", e)
	}
	if e = os.Link(j.Payload(), j.Path); e != nil {
		dest, err := os.Lstat(j.Path)
		if err != nil || !os.SameFile(f, dest) {
			return e
		}
	}
	dest, err := os.Lstat(j.Path)
	if err != nil || !os.SameFile(f, dest) {
		return fmt.Errorf("destination changed during publication")
	}
	if err := syncPath(filepath.Dir(j.Path)); err != nil {
		return fmt.Errorf("sync destination directory: %w", err)
	}
	j.Done = f.Size()
	j.Total = f.Size()
	j.State = core.Completed
	rememberFile(j, f)
	return nil
}
