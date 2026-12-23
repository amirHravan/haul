package daemon

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"haul/internal/core"
)

type notice struct {
	kind, title, body string
	count             int
}

// Track membership in the same transaction as the queue. A missing row
// after settlement means replaying a terminal update cannot notify again.
type settlement struct {
	tx     *sql.Tx
	groups map[string]bool
	items  []notice
}

func (s *settlement) track(j *core.Job) error {
	status := ""
	switch j.State {
	case core.Completed, core.Failed, core.Cancelled:
		status = j.State
	}
	groups := []string{"file"}
	if j.Playlist != "" {
		groups = append(groups, "playlist:"+j.Playlist)
	}
	if j.BatchID != "" {
		groups = append(groups, "batch:"+j.BatchID)
	}
	if status == "" {
		for _, g := range groups {
			if _, err := s.tx.Exec("INSERT INTO runs VALUES(?,?, '') ON CONFLICT(group_id,job) DO UPDATE SET outcome='' WHERE outcome!=''", g, j.ID); err != nil {
				return err
			}
		}
		return nil
	}
	// Only an open file membership can generate a file notification.
	result, err := s.tx.Exec("DELETE FROM runs WHERE group_id='file' AND job=?", j.ID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 && status != core.Cancelled {
		count := 1
		if j.BatchID != "" {
			if err := s.tx.QueryRow("SELECT count(*) FROM runs WHERE group_id=?", "batch:"+j.BatchID).Scan(&count); err != nil {
				return err
			}
		}
		name := core.Clean(j.Name())
		if strings.ContainsAny(name, "?#") || strings.Contains(name, "://") {
			name = "Download " + j.ID
		}
		kind := status
		if status == core.Failed {
			switch {
			case strings.Contains(j.Problem, "space"):
				kind = "disk"
			case strings.Contains(j.Problem, "restart") || strings.Contains(j.Problem, "expired"):
				kind = "action"
			}
		}
		s.items = append(s.items, notice{kind, "Haul · " + status, name, count})
	}
	for _, g := range groups[1:] {
		if _, err := s.tx.Exec("UPDATE runs SET outcome=? WHERE group_id=? AND job=?", status, g, j.ID); err != nil {
			return err
		}
		s.groups[g] = true
	}
	return nil
}

func (s *settlement) remove(id string) error {
	rows, err := s.tx.Query("SELECT group_id FROM runs WHERE job=? AND group_id!='file'", id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			return err
		}
		s.groups[g] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := s.tx.Exec("DELETE FROM runs WHERE job=? AND group_id='file'", id); err != nil {
		return err
	}
	_, err = s.tx.Exec("UPDATE runs SET outcome='skipped' WHERE job=? AND outcome=''", id)
	return err
}

func (s *settlement) finish() error {
	for group := range s.groups {
		var n, done, failed, cancelled, skipped int
		err := s.tx.QueryRow(`SELECT count(*),count(*) FILTER(WHERE outcome='completed'),
			count(*) FILTER(WHERE outcome='failed'),count(*) FILTER(WHERE outcome='cancelled'),
			count(*) FILTER(WHERE outcome='skipped') FROM runs WHERE group_id=?`, group).Scan(&n, &done, &failed, &cancelled, &skipped)
		if err != nil {
			return err
		}
		if n == 0 || n != done+failed+cancelled+skipped {
			continue
		}
		if _, err := s.tx.Exec("DELETE FROM runs WHERE group_id=?", group); err != nil {
			return err
		}
		title := "Haul · batch finished"
		if name, ok := strings.CutPrefix(group, "playlist:"); ok {
			if strings.ContainsAny(name, "?#@") || strings.Contains(name, "://") {
				name = "playlist"
			}
			title = "Haul · " + core.Clean(name) + " finished"
		}
		body := fmt.Sprintf("%d completed, %d failed, %d cancelled, %d skipped", done, failed, cancelled, skipped)
		s.items = append(s.items, notice{"summary", title, body, n})
	}
	return nil
}

// Resolve the packaged artwork independently of the launcher and icon theme.
func notificationIcon(exe string) string {
	icon := filepath.Join(filepath.Dir(exe), "..", "share", "icons", "hicolor", "64x64", "apps", "haul-notification.png")
	if f, err := os.Stat(icon); err == nil && f.Mode().IsRegular() {
		return icon
	}
	return "haul-notification"
}

// Newer libnotify uses --icon for a body image and --app-icon for the
// application. Probe once on the serial notification worker, off the queue.
func desktopSender() func(context.Context, notice) {
	var iconArg string
	return func(ctx context.Context, n notice) {
		if iconArg == "" {
			exe, _ := os.Executable()
			flag := "--icon="
			if help, err := exec.CommandContext(ctx, "notify-send", "--help").Output(); err == nil && strings.Contains(string(help), "--app-icon") {
				flag = "--app-icon="
			}
			iconArg = flag + notificationIcon(exe)
		}
		_ = exec.CommandContext(ctx, "notify-send", "--app-name=Haul", iconArg, "--", n.title, n.body).Run()
	}
}

// Queue work without waiting for a desktop session. An unavailable bus can
// drop a notification but never stalls publication or dispatch.
func notifier(ctx context.Context, c core.Config, now func() time.Time, send func(context.Context, notice)) func(notice) {
	d := c.Desktop
	if !d.Notifications {
		return nil
	}
	quiet, _ := core.ParseSchedule(d.Quiet)
	queue := make(chan notice, 64)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case first := <-queue:
				burst := []notice{first}
				timer := time.NewTimer(250 * time.Millisecond)
			collect:
				for len(burst) < 64 {
					select {
					case <-ctx.Done():
						timer.Stop()
						return
					case n := <-queue:
						burst = append(burst, n)
					case <-timer.C:
						break collect
					}
				}
				timer.Stop()
				n := first
				if len(burst) > 1 {
					counts := map[string]int{}
					for _, v := range burst {
						counts[v.kind]++
					}
					n = notice{kind: "burst", title: "Haul · download updates", body: fmt.Sprintf("%d completed, %d failed", counts[core.Completed], counts[core.Failed]+counts["disk"]+counts["action"])}
					for _, v := range burst {
						if v.kind == "summary" {
							n.body += "\n" + v.title + " · " + v.body
						}
					}
				}
				child, cancel := context.WithTimeout(ctx, 3*time.Second)
				send(child, n)
				cancel()
			}
		}
	}()
	return func(n notice) {
		if quiet.Window != "" && quiet.Allows(now()) {
			return
		}
		switch n.kind {
		case "disk":
			if d.Disk {
				n.title = "Haul · free disk space"
			} else {
				n.kind = core.Failed
			}
		case "action":
			if d.Action {
				n.title = "Haul · action required"
			} else {
				n.kind = core.Failed
			}
		}
		if n.kind == "summary" {
			if !d.Summaries {
				return
			}
		} else {
			if n.count >= d.GroupThreshold && d.Summaries && n.kind != "disk" && n.kind != "action" {
				return
			}
			if n.kind == core.Completed && !d.Files || n.kind == core.Failed && !d.Failures {
				return
			}
		}
		select {
		case queue <- n:
		default:
		}
	}
}
