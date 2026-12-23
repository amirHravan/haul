// Package desktop runs the optional StatusNotifierItem in its own process.
package desktop

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"fyne.io/systray"
	"github.com/godbus/dbus/v5"

	"haul/internal/client"
	"haul/internal/core"
)

func available() bool {
	bus, e := dbus.SessionBus()
	if e != nil {
		return false
	}
	var ok bool
	bus.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, "org.kde.StatusNotifierWatcher").Store(&ok)
	return ok
}
func Auto() {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		return
	}
	exe, e := os.Executable()
	if e != nil {
		return
	}
	cmd := exec.Command(exe, "tray", "--auto")
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	cmd.Run()
}

//go:embed icons/haul-tray.png
var icon []byte

func Diagnose() string {
	if !available() {
		return "tray unavailable: enable AppIndicator support and check the session bus"
	}
	return "tray StatusNotifierWatcher available"
}

func Run(auto bool) error {
	if auto {
		for i := 0; i < 45 && !available(); i++ {
			time.Sleep(time.Second)
		}
	}
	if !available() {
		return fmt.Errorf("no StatusNotifierWatcher, check your desktop's AppIndicator support")
	}
	systray.Run(func() {
		systray.SetIcon(icon)
		systray.SetTooltip("Haul")
		summary := systray.AddMenuItem("Haul", "")
		summary.Disable()
		systray.AddSeparator()
		var rows []*systray.MenuItem
		open := systray.AddMenuItem("Open Haul", "")
		pause := systray.AddMenuItem("Pause active", "")
		resume := systray.AddMenuItem("Resume manually paused", "")
		quit := systray.AddMenuItem("Hide tray", "")
		var active, paused []string
		previous := ""
		refresh := func() bool {
			res, e := client.Call(core.Request{Op: "tray"})
			if e != nil {
				summary.SetTitle("Haul · offline")
				return false
			}
			var speed int64
			var held, failed int
			active = nil
			paused = nil
			for _, j := range res.Queue.Jobs {
				if j.State == core.Failed {
					failed++
				}
				if j.State == core.Paused {
					held++
				}
				if j.Manual && j.State != core.Cancelled && j.ActionBlock("resume") == "" {
					paused = append(paused, j.ID)
				}
				if j.State != core.Active || j.ActionBlock("pause") != "" {
					continue
				}
				i := len(active)
				active = append(active, j.ID)
				speed += j.Speed
				if i >= len(rows) {
					item := systray.AddMenuItem("", "")
					item.Disable()
					rows = append(rows, item)
				}
				rows[i].SetTitle(fmt.Sprintf("%s  %s  %s/s", j.Percent(), j.Name(), core.Bytes(j.Speed)))
				rows[i].Show()
			}
			for _, row := range rows[len(active):] {
				row.Hide()
			}
			label := fmt.Sprintf("Haul · %d active · %d paused · %d failed · %s/s", len(active), held, failed, core.Bytes(speed))
			if len(active)+held+failed == 0 {
				label = "Haul · idle"
			}
			if label != previous {
				summary.SetTitle(label)
				systray.SetTooltip(label)
				previous = label
			}
			return true
		}
		// systray blocks D-Bus GetLayout until the ready callback returns.
		// Keep all subsequent menu updates in a single worker.
		go func() {
			refresh()
			tick := time.NewTicker(2 * time.Second)
			defer tick.Stop()
			for {
				select {
				case <-open.ClickedCh:
					exe, _ := os.Executable()
					go exec.Command("x-terminal-emulator", "-e", exe).Run()
				case <-pause.ClickedCh:
					if len(active) > 0 {
						client.Call(core.Request{Op: "pause", IDs: active, Batch: true, ExactIDs: true, Quick: true})
					}
				case <-resume.ClickedCh:
					if len(paused) > 0 {
						client.Call(core.Request{Op: "resume", IDs: paused, Batch: true, ExactIDs: true, Quick: true})
					}
				case <-quit.ClickedCh:
					systray.Quit()
					return
				case <-tick.C:
				}
				if !refresh() && auto {
					systray.Quit()
					return
				}
			}
		}()
	}, func() {})
	return nil
}
