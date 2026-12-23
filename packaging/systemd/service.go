package systemd

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"haul/internal/client"
	"haul/internal/core"
)

//go:embed haul.service
var unit string

func Run(action string) error {
	ctl := func(args ...string) error {
		cmd := exec.Command("systemctl", append([]string{"--user", "--no-pager"}, args...)...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}
	path := client.Unit()
	switch action {
	case "install":
		exe, e := os.Executable()
		if e != nil {
			return e
		}
		if strings.ContainsAny(exe, "\n\"%$\\") {
			return errors.New("install haul to a simple path like ~/.local/bin/haul")
		}
		if e = os.MkdirAll(filepath.Dir(path), 0755); e != nil {
			return e
		}
		b, e := os.ReadFile(path)
		if e == nil && !strings.Contains(string(b), "Description=Haul download manager") {
			return errors.New("existing user unit belongs to another application")
		}
		if e = os.WriteFile(path, []byte(strings.ReplaceAll(unit, "@HAUL@", exe)), 0644); e != nil {
			return e
		}
		if e = ctl("daemon-reload"); e != nil {
			return e
		}
		if e = ctl("enable", "haul.service"); e != nil {
			return e
		}
		// Relinquish the standalone daemon lock before starting the service.
		if _, e := client.Call(core.Request{Op: "shutdown"}); e == nil {
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				if _, e = os.Stat(core.Socket()); os.IsNotExist(e) {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
		return ctl("restart", "haul.service")
	case "status":
		return ctl("status", "haul.service")
	case "uninstall":
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		if !strings.Contains(string(b), "Description=Haul download manager") {
			return errors.New("not a Haul service")
		}
		if e = ctl("disable", "--now", "haul.service"); e != nil {
			return e
		}
		if e = os.Remove(path); e != nil {
			return e
		}
		return ctl("daemon-reload")
	default:
		return fmt.Errorf("use haul service install|status|uninstall")
	}
}
