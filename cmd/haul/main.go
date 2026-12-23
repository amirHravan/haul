package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"haul/internal/client"
	"haul/internal/core"
	"haul/internal/daemon"
	"haul/internal/desktop"
	"haul/internal/engine"
	"haul/internal/media"
	"haul/internal/tui"
	"haul/packaging/systemd"
)

const help = `haul   keyboard-first download manager

  haul                            open the terminal interface
  haul URL [--wait] [--json]      enqueue and optionally wait for completion
  haul version | completion bash|zsh|fish
  Use --json with status, list and job actions for machine-readable results.
  haul add [options] URL ...      enqueue HTTP(S) transfers
    --file PATH                   read one URL per line, - for stdin
    --dir PATH  --playlist NAME   override destination and queue
    --connections N               per-job ceiling (1-16)
    --speed RATE                 per-job speed limit, e.g. 4MiB
    --mirror URL                 additional source (requires --sha256)
    --signature FILE --signer FINGERPRINT   require a detached GPG signature
    --sha256 HEX                  verify a single download
  haul media URL [--zen]         preview formats and tool availability
    add --engine yt-dlp URL [--format ID | --height N] [--audio]
        [--container EXT] [--language CODE] [--cookies | --zen] [--media-playlist]
  haul limit RATE [--save]        global until daemon restart or save default
  haul limit --config             restore speed_limit from startup config
  haul limit RATE --playlist NAME limit each file independently
  haul limit RATE --id ID         set one file limit
    RATE examples: 500KiB/s, 2MiB/s, 8Mbps, 0 to clear
  haul probe URL                  inspect range support without downloading
  haul list | status              show queue and speed
  haul pause|resume|cancel|retry ID ...
    --allow-verification          permit downloading saved ranges once on retry/resume
    cancel keeps checkpoints, resume clears manual pauses or requeues
    stopped jobs, retry applies to failed jobs only
  haul up|down ID                 move one download
  haul remove ID ... [--delete]   preview record removal or data deletion
    Repeat with --confirm CODE, or --confirm-delete-many CODE for
    physical deletion of multiple downloads. Codes expire in 5 minutes.
  Use unique ID prefixes. Skipped or failed targets exit nonzero.
  haul replace ID                 read replacement URL from stdin
  haul repair ID                  restore saved checkpoint metadata
  haul restart ID --yes           discard an unfinished partial file
  haul playlist create|set NAME [--parallel N] [--dir PATH]
  haul playlist pause|resume|retry NAME
  haul playlist list
  haul schedule ID --at "YYYY-MM-DD HH:MM"
  haul schedule ID --window 02:00-07:00 [--days mon,tue]
  haul schedule --playlist NAME --window 23:00-06:00
  haul schedule ID --clear
  haul service install|status|uninstall
  haul cleanup [--confirm CODE]   preview or clear temporary media
  haul doctor | daemon | tray
`

func main() {
	if e := run(os.Args[1:]); e != nil {
		fmt.Fprintln(os.Stderr, "haul:", core.Clean(e.Error()))
		if errors.Is(e, errTransfers) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}
func run(args []string) error {
	if len(args) > 0 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help") {
		fmt.Print(help)
		return nil
	}
	if len(args) == 2 && args[0] == "service" {
		return systemd.Run(args[1])
	}
	if len(args) == 1 && (args[0] == "version" || args[0] == "--version") {
		fmt.Println("haul", version, revision)
		return nil
	}
	if len(args) == 2 && args[0] == "completion" {
		return completion(args[1])
	}
	cfg, e := core.Load()
	if e != nil {
		return e
	}
	if len(args) == 0 {
		if e = client.Ensure(); e != nil {
			return e
		}
		return tui.Run(cfg)
	}
	switch args[0] {
	case "media":
		if len(args) < 2 {
			return errors.New("supply a media page")
		}
		r, err := parse(append([]string{"add", "--engine", "yt-dlp"}, args[1:]...))
		if err != nil {
			return err
		}
		if r.Media == nil || len(r.URLs) != 1 {
			return errors.New("supply one media page")
		}
		info, err := media.Preview(context.Background(), r.URLs[0], *r.Media, false)
		if err == nil {
			fmt.Print(info.Summary())
		}
		return err
	case "probe":
		if len(args) != 2 {
			return errors.New("supply one URL")
		}
		raw := args[1]
		if raw == "-" {
			b, err := io.ReadAll(io.LimitReader(os.Stdin, 65537))
			if err != nil || len(b) > 65536 {
				return errors.New("cannot read URL")
			}
			raw = strings.TrimSpace(string(b))
		}
		report, err := engine.Inspect(context.Background(), raw, cfg.Network)
		if err == nil {
			fmt.Println(report)
		}
		return err
	case "daemon":
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		if cfg.Desktop.Tray {
			go desktop.Auto()
		}
		return daemon.Run(ctx, cfg)
	case "doctor":
		fmt.Println("haul", version, revision)
		fmt.Println(desktop.Diagnose())
		for _, name := range []string{"gpg", "yt-dlp", "ffmpeg", "ffprobe", "systemctl", "notify-send"} {
			_, err := exec.LookPath(name)
			fmt.Println(name, "available", err == nil)
		}
		path, e := exec.LookPath("aria2c")
		if e != nil {
			return errors.New("aria2c missing, install aria2")
		}
		fmt.Println("aria2c", path, "\nconfig", core.ConfigFile(), "\ndestination", cfg.Downloads.Directory)
		if e = exec.Command(path, "--version").Run(); e != nil {
			return e
		}
		for _, dir := range []string{cfg.Downloads.Directory, core.Dir("DATA"), core.Dir("RUNTIME")} {
			for {
				_, e := os.Stat(dir)
				if !os.IsNotExist(e) {
					break
				}
				dir = filepath.Dir(dir)
			}
			if e := syscall.Access(dir, 3); e != nil {
				return fmt.Errorf("cannot write to %s: %w", dir, e)
			}
		}
		c, e := net.DialTimeout("unix", core.Socket(), time.Second)
		if e != nil {
			fmt.Println("daemon offline (starts on demand)")
		} else {
			c.Close()
			if _, e = client.Call(core.Request{Op: "status"}); e != nil {
				return e
			}
			fmt.Println("daemon online")
		}
		if e = exec.Command("systemctl", "--user", "is-enabled", "haul.service").Run(); e == nil {
			fmt.Println("login service enabled")
		} else {
			fmt.Println("login service disabled")
		}
		return nil
	case "tray":
		auto := len(args) > 1 && args[1] == "--auto"
		if !auto {
			if e = client.Ensure(); e != nil {
				return e
			}
		}
		return desktop.Run(auto)
	}
	r, e := parse(args)
	if e != nil {
		return e
	}
	if e = client.Ensure(); e != nil {
		return e
	}
	res, e := client.Call(r)
	if e != nil {
		return e
	}
	if r.Wait || r.JSON {
		return automation(os.Stdout, r, res)
	}
	if res.Preview != nil {
		p := res.Preview
		for _, line := range p.Lines() {
			fmt.Println(line)
		}
		if p.Cleanup && p.Key == "" {
			return nil
		}
		if p.Key == "" {
			return errors.New("no eligible downloads")
		}
		flag := "--confirm"
		if p.Delete && len(p.Items) > 1 {
			flag = "--confirm-delete-many"
		}
		fmt.Printf("To confirm within 5 minutes, repeat the same command with %s %s\n", flag, p.Key)
		return nil
	}
	if len(res.Results) > 0 {
		return reportActions(os.Stdout, res)
	}
	for _, id := range res.IDs {
		fmt.Println(id)
	}
	if res.Queue == nil {
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	if args[0] == "playlist" {
		fmt.Fprintln(w, "PLAYLIST\tPARALLEL\tPAUSED\tWINDOW\tDIRECTORY")
		for _, p := range res.Queue.Lists {
			fmt.Fprintf(w, "%s\t%d\t%v\t%s\t%s\n", p.Name, p.Parallel, p.Paused, p.Schedule, core.Clean(p.Directory))
		}
	} else {
		fmt.Fprintln(w, "ID\tSTATE\tDONE\tSPEED\tETA\tFILE\tPLAYLIST\tSCHEDULE / ERROR")
		for _, j := range res.Queue.Jobs {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s/s\t%s\t%s\t%s\t%s %s\n", j.ID, j.Status(), j.Percent(), core.Bytes(j.Speed), j.ETA(), core.Clean(j.Path), j.Playlist, j.Schedule, core.Clean(j.Explain(res.Queue.List(j.Playlist), time.Now())+" "+j.Problem+" "+j.CheckInfo()))
		}
	}
	return w.Flush()
}
func reportActions(w io.Writer, res core.Response) error {
	for _, result := range res.Results {
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\n", core.Clean(result.ID), result.Status, core.Clean(result.Reason)); err != nil {
			return err
		}
	}
	counts := res.Counts()
	if counts.Failed+counts.Skipped > 0 {
		return errors.New(counts.String())
	}
	_, err := fmt.Fprintln(w, counts)
	return err
}

func parse(args []string) (core.Request, error) {
	args = shorthand(args)
	r := core.Request{Op: args[0]}
	args = args[1:]
	if r.Op == "playlist" {
		if len(args) == 0 {
			return r, errors.New("supply a playlist command")
		}
		r.Op = "playlist-" + args[0]
		args = args[1:]
		if r.Op == "playlist-list" {
			r.Op = "list"
			return r, nil
		}
	}
	fs := flag.NewFlagSet("haul", flag.ContinueOnError)
	fs.BoolVar(&r.JSON, "json", false, "JSON output")
	var signature, signer, backend string
	var opt core.Media
	var playlist bool
	var file, at, window, days, many, speed string
	var yes, clear bool
	switch r.Op {
	case "add":
		fs.StringVar(&backend, "engine", "aria2", "aria2 or yt-dlp")
		fs.StringVar(&opt.Format, "format", "", "media format ID")
		fs.IntVar(&opt.Height, "height", 0, "maximum resolution")
		fs.StringVar(&opt.Container, "container", "", "container")
		fs.StringVar(&opt.Language, "language", "", "preferred language")
		fs.BoolVar(&opt.Audio, "audio", false, "extract audio")
		fs.BoolVar(&opt.Zen, "zen", false, "use configured Zen profile for YouTube")
		fs.BoolVar(&opt.Cookies, "cookies", false, "use private cookies")
		fs.BoolVar(&playlist, "media-playlist", false, "expand media playlist")
		fs.StringVar(&signature, "signature", "", "detached signature")
		fs.StringVar(&signer, "signer", "", "trusted fingerprint")
		fs.BoolVar(&r.Wait, "wait", false, "wait for downloads")
		fs.StringVar(&r.Directory, "dir", "", "directory")
		fs.StringVar(&r.Playlist, "playlist", "", "playlist")
		fs.IntVar(&r.MaxConnections, "connections", 0, "connection ceiling")
		fs.StringVar(&speed, "speed", "0", "per-job speed")
		fs.Func("mirror", "additional source", func(raw string) error { r.Mirrors = append(r.Mirrors, raw); return nil })
		fs.StringVar(&r.Checksum, "sha256", "", "checksum")
		fs.StringVar(&file, "file", "", "input file")
	case "playlist-create", "playlist-set":
		fs.IntVar(&r.Parallel, "parallel", 0, "simultaneous transfers")
		fs.StringVar(&r.Directory, "dir", "", "directory")
	case "schedule":
		fs.StringVar(&r.Playlist, "playlist", "", "playlist")
		fs.StringVar(&at, "at", "", "start time")
		fs.StringVar(&window, "window", "", "window")
		fs.StringVar(&days, "days", "", "weekdays")
		fs.BoolVar(&clear, "clear", false, "clear schedule")
	case "cleanup":
		fs.StringVar(&r.Confirmation, "confirm", "", "confirm cleanup preview")
	case "remove":
		fs.BoolVar(&r.Delete, "delete", false, "delete files")
		fs.StringVar(&r.Confirmation, "confirm", "", "confirm preview")
		fs.StringVar(&many, "confirm-delete-many", "", "confirm multi-file deletion")
	case "restart":
		fs.BoolVar(&yes, "yes", false, "discard partial data")
	case "retry", "resume":
		fs.BoolVar(&r.AllowVerification, "allow-verification", false, "allow one network verification")
	case "limit":
		fs.Bool("save", false, "save global")
		fs.Bool("config", false, "restore configured global")
		fs.StringVar(&r.Playlist, "playlist", "", "playlist")
		fs.Func("id", "job ID", func(id string) error { r.IDs = append(r.IDs, id); return nil })
	case "repair", "replace", "list", "status", "pause", "cancel", "playlist-pause", "playlist-resume", "playlist-retry", "up", "down":
	default:
		return r, errors.New("unknown command, see haul help")
	}
	// Allow options before or after the target.
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
			continue
		}
		flags = append(flags, a)
		key := strings.TrimLeft(a, "-")
		if key != "save" && key != "config" && key != "allow-verification" && key != "zen" && key != "cookies" && key != "media-playlist" && key != "audio" && key != "wait" && key != "json" && key != "yes" && key != "clear" && key != "delete" && !strings.Contains(key, "=") && i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	if e := fs.Parse(flags); e != nil {
		return r, e
	}
	if r.Op == "cleanup" {
		if len(pos) > 0 {
			return r, errors.New("usage: haul cleanup [--confirm CODE]")
		}
		r.Op = "preview-cleanup"
		if r.Confirmation != "" {
			r.Op = "commit-cleanup"
		}
		return r, nil
	}
	if r.Op == "limit" {
		var scopes int
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "json" {
				return
			}
			scopes++
			switch f.Name {
			case "id":
				r.Op = "limit-file"
			case "playlist":
				r.Op = "limit-playlist"
			case "save", "config":
				if f.Value.String() == "true" {
					r.Op = "limit-" + f.Name
				} else {
					scopes++
				}
			}
		})
		if scopes > 1 || r.Op == "limit-file" && (len(r.IDs) != 1 || r.IDs[0] == "") || r.Op == "limit-playlist" && r.Playlist == "" {
			return r, errors.New("choose one limit target")
		}
		if r.Op == "limit-config" && len(pos) == 0 {
			return r, nil
		}
		if len(pos) != 1 || r.Op == "limit-config" {
			return r, errors.New("provide one rate")
		}
		var err error
		r.SpeedLimit, err = core.ParseRate(pos[0])
		return r, err
	}
	if speed != "" {
		var err error
		r.SpeedLimit, err = core.ParseRate(speed)
		if err != nil {
			return r, err
		}
	}
	if r.Directory != "" {
		d, e := filepath.Abs(core.Expand(r.Directory))
		if e != nil {
			return r, e
		}
		r.Directory = d
	}
	if strings.HasPrefix(r.Op, "playlist-") {
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "parallel" && r.Parallel == 0 {
				r.Parallel = -1
			}
		})
		if len(pos) != 1 {
			return r, errors.New("supply one playlist name")
		}
		r.Playlist = pos[0]
		return r, nil
	}
	if r.Op == "add" {
		signed := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "signature" || f.Name == "signer" {
				signed = true
			}
		})
		if signed {
			if signer == "" || signature == "" {
				return r, errors.New("supply --signature and --signer together")
			}
			f, err := os.Open(signature)
			if err != nil {
				return r, err
			}
			defer f.Close()
			data, err := io.ReadAll(io.LimitReader(f, 65537))
			if err != nil || len(data) == 0 || len(data) > 65536 {
				return r, errors.New("invalid signature file (maximum 64 KiB)")
			}
			r.Signature = &core.Signature{Data: data, Signer: strings.ToUpper(signer)}
			r.Op = "add-signed"
		}
		r.URLs = pos
		if file != "" {
			var in io.Reader = os.Stdin
			if file != "-" {
				f, e := os.Open(file)
				if e != nil {
					return r, e
				}
				defer f.Close()
				in = f
			}
			b, e := io.ReadAll(in)
			if e != nil {
				return r, e
			}
			for _, line := range strings.Split(string(b), "\n") {
				if u := strings.TrimSpace(line); u != "" {
					r.URLs = append(r.URLs, u)
				}
			}
		}
		if backend == "yt-dlp" {
			if signed || r.Checksum != "" || len(r.Mirrors) > 0 || r.SpeedLimit != 0 || r.MaxConnections != 0 {
				return r, errors.New("HTTP options cannot be applied to media")
			}
			if err := opt.Validate(); err != nil {
				return r, err
			}
			if err := media.Available(r.URLs...); err != nil {
				return r, err
			}
			r.Op, r.Media = "add-media", &opt
			if opt.Zen {
				r.Op = "add-zen"
				for _, page := range r.URLs {
					if !core.YouTube(page) {
						return r, errors.New("--zen requires HTTPS YouTube pages")
					}
				}
			}
			if playlist {
				if len(r.URLs) != 1 {
					return r, errors.New("supply one playlist URL")
				}
				info, err := media.Preview(context.Background(), r.URLs[0], opt, true)
				if err != nil {
					return r, err
				}
				r.MediaTitles = info.Titles()
				r.URLs, err = info.Pages()
				if err != nil {
					return r, err
				}
			}
		} else if backend != "aria2" || opt != (core.Media{}) || playlist {
			return r, errors.New("use --engine yt-dlp for media")
		}
		return r, nil
	}
	if r.Op == "schedule" {
		if (!clear && (at == "") == (window == "")) || (clear && (at != "" || window != "")) || (days != "" && window == "") {
			return r, errors.New("choose --at, --window or --clear")
		}
		s, e := core.ParseSchedule(strings.TrimSpace(at + days + " " + window))
		if e != nil {
			return r, e
		}
		if at != "" && s.At.IsZero() || window != "" && s.Window == "" {
			return r, errors.New("use --at for date and time, --window for recurring hours")
		}
		r.Schedule = s
		if r.Playlist != "" {
			if len(pos) != 0 {
				return r, errors.New("choose a playlist or download")
			}
			r.Op = "playlist-schedule"
		}
	}
	if r.Op == "restart" && !yes {
		return r, errors.New("use --yes to confirm discarding partial data")
	}
	if r.Op == "remove" {
		if len(pos) == 0 {
			return r, errors.New("select a download")
		}
		if many != "" {
			if !r.Delete || r.Confirmation != "" {
				return r, errors.New("use --confirm-delete-many only with --delete")
			}
			r.DeleteMany, r.Confirmation = true, many
		}
		r.Op = "preview-remove"
		if r.Confirmation != "" {
			r.Op = "commit-remove"
		}
	}
	if r.Op == "replace" || r.Op == "repair" {
		if len(pos) != 1 {
			return r, errors.New("select one download")
		}
		if r.Op == "replace" {
			raw, err := io.ReadAll(io.LimitReader(os.Stdin, 65537))
			if err != nil || len(raw) > 65536 {
				return r, errors.New("read replacement URL failed")
			}
			r.URLs = []string{strings.TrimSpace(string(raw))}
		}
	}
	r.IDs = pos
	r.Batch = len(pos) > 0
	return r, nil
}
