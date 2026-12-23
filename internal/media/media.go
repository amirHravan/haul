// Package media runs optional media tools without exposing extracted URLs to clients.
package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"haul/internal/core"
)

func downloader(page string) string {
	tool := "yt-dlp"
	if core.YouTube(page) {
		local := filepath.Join(core.Dir("DATA"), "youtube", "bin", "yt-dlp")
		if _, err := os.Stat(local); err == nil {
			tool = local
		}
	}
	return tool
}

func Available(pages ...string) error {
	tools := []string{"ffmpeg", "ffprobe"}
	if len(pages) == 0 {
		pages = []string{""}
	}
	for _, page := range pages {
		tools = append(tools, downloader(page))
	}

	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			return fmt.Errorf("media requires %s on PATH", filepath.Base(tool))
		}
	}
	return nil
}

func command(ctx context.Context, page string, opt core.Media, args ...string) (*exec.Cmd, func(), error) {
	if _, err := core.Filename(page); err != nil {
		return nil, nil, err
	}
	if err := opt.Validate(); err != nil {
		return nil, nil, err
	}
	if err := Available(page); err != nil {
		return nil, nil, err
	}
	base := []string{"--ignore-config", "--no-plugin-dirs", "--no-cache-dir", "--no-warnings", "--batch-file", "-"}
	var credentials []*os.File
	cleanup := func() {}
	tool := downloader(page)
	if core.YouTube(page) {
		if _, err := exec.LookPath("node"); err == nil {
			base = append(base, "--js-runtimes", "node")
		}
	}
	if opt.Zen {
		if !core.YouTube(page) {
			return nil, nil, errors.New("Zen requires an HTTPS YouTube video or playlist")
		}
		raw, err := os.ReadFile(filepath.Join(core.Dir("CONFIG"), "zen-profile"))
		path := strings.TrimSpace(string(raw))
		if err != nil || !filepath.IsAbs(path) {
			return nil, nil, errors.New("set the Zen profile directory in Haul's zen-profile file")
		}
		if stat, err := os.Stat(filepath.Join(path, "cookies.sqlite")); err != nil || !stat.Mode().IsRegular() {
			return nil, nil, errors.New("Zen cookie database unavailable")
		}
		dir, err := os.Open(path)
		if err != nil {
			return nil, nil, errors.New("cannot open Zen profile")
		}
		cleanup = func() { dir.Close() }
		credentials = []*os.File{dir}
		base = append(base, "--cookies-from-browser", "firefox:/proc/self/fd/3::none")
	}
	if opt.Cookies {
		path := os.Getenv("HAUL_MEDIA_COOKIES")
		f, err := os.Open(path)
		if err != nil {
			return nil, nil, errors.New("private media cookie file unavailable")
		}
		defer f.Close()
		stat, err := f.Stat()
		if err != nil || !stat.Mode().IsRegular() || stat.Mode().Perm()&0077 != 0 || stat.Size() > 8<<20 {
			return nil, nil, errors.New("use a private media cookie file up to 8 MiB")
		}
		fd, err := unix.MemfdCreate("haul-cookies", unix.MFD_CLOEXEC)
		if err != nil {
			return nil, nil, errors.New("cannot prepare cookies")
		}
		copyFile := os.NewFile(uintptr(fd), "cookies")
		cleanup = func() { copyFile.Close() }
		_, err = io.Copy(copyFile, f)
		if err != nil {
			cleanup()
			return nil, nil, errors.New("cannot copy cookies")
		}
		credentials = []*os.File{copyFile}
		base = append(base, "--cookies", "/proc/self/fd/3")
	}
	cmd := exec.CommandContext(ctx, tool, append(base, args...)...)
	cmd.ExtraFiles = credentials
	cmd.Stdin = strings.NewReader(page + "\n")
	cmd.Env = append(os.Environ(), "HAUL_MEDIA_COOKIES=")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	return cmd, cleanup, nil
}

type Format struct {
	ID     string `json:"format_id"`
	Height int
	Ext    string
	VCodec string
	ACodec string
}
type Info struct {
	Title   string
	Formats []Format
	Entries []struct {
		Title string
		Page  string `json:"webpage_url"`
		URL   string
	}
}

func Preview(ctx context.Context, page string, opt core.Media, playlist bool) (Info, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	args := []string{"-J", "--no-playlist"}
	if playlist {
		args = []string{"-J", "--yes-playlist", "--flat-playlist", "--playlist-end", "101"}
	}
	cmd, cleanup, err := command(ctx, page, opt, args...)
	if err != nil {
		return Info{}, err
	}
	defer cleanup()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return Info{}, err
	}
	if err := cmd.Start(); err != nil {
		return Info{}, errors.New("cannot run yt-dlp")
	}
	b, err := io.ReadAll(io.LimitReader(out, 16<<20))
	out.Close()
	var info Info
	if cmd.Wait() != nil || err != nil || json.Unmarshal(b, &info) != nil {
		return Info{}, errors.New("media extraction failed, check availability and authentication")
	}
	if playlist && (len(info.Entries) == 0 || len(info.Entries) > 100) {
		return Info{}, errors.New("select a playlist with 1 to 100 entries")
	}
	var valid []Format
	for _, f := range info.Formats {
		if f.ID != "" && (core.Media{Format: f.ID}).Validate() == nil && (f.VCodec != "none" || f.ACodec != "none") {
			valid = append(valid, f)
		}
	}
	info.Formats = valid
	if strings.ContainsAny(info.Title, "?@") || strings.Contains(info.Title, "://") {
		info.Title = "Media"
	}
	info.Title = core.Clean(info.Title)
	return info, nil
}

func (info Info) Pages() ([]string, error) {
	var pages []string
	for _, entry := range info.Entries {
		page := entry.Page
		if page == "" {
			page = entry.URL
		}
		if _, err := core.Filename(page); err != nil {
			return nil, errors.New("playlist entry has no HTTP page")
		}
		pages = append(pages, page)
	}
	return pages, nil
}
func (info Info) Summary() string {
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s  (%d entries)\n", info.Title, len(info.Entries))
	for _, f := range info.Formats {
		fmt.Fprintf(&b, "%s  %dp  %s\n", f.ID, f.Height, core.Clean(f.Ext))
	}
	return b.String()
}

func (info Info) Titles() []string {
	titles := make([]string, len(info.Entries))
	for i, e := range info.Entries {
		titles[i] = e.Title
	}
	return titles
}
