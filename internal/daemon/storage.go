package daemon

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"haul/internal/core"
)

func requireSpace(available, block uint64, need int64) error {
	if need > 0 && (block == 0 || uint64(need-1)/block >= available) {
		return errors.New("not enough free space, free space and retry")
	}
	return nil
}

// Run before handing a transfer to aria2. Probe using our own temporary
// file so a capability check cannot modify the payload or a destination.
func checkStorage(j core.Job, source core.Source) error {
	parent := filepath.Dir(j.Path)
	var stat unix.Statfs_t
	if err := unix.Statfs(parent, &stat); err != nil {
		return errors.New("cannot inspect destination, check mount and permissions")
	}
	if err := requireSpace(stat.Bavail, uint64(stat.Bsize), max(j.Total, source.SourceSize)-j.Done); err != nil {
		return err
	}
	f, err := os.CreateTemp(parent, ".haul-test-")
	if err != nil {
		return errors.New("cannot write to destination, check permissions and space")
	}
	defer os.Remove(f.Name())
	if err = f.Close(); err != nil {
		return err
	}
	link := f.Name() + ".link"
	if err = os.Link(f.Name(), link); err != nil {
		return errors.New("destination must support hard links and have free space")
	}
	return os.Remove(link)
}

func syncPath(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
