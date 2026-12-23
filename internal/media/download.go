package media

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"haul/internal/core"
)

type Progress struct {
	Done, Total, Speed float64
	Phase              string
}

func options(m core.Media) []string {
	format := m.Format
	if format == "" {
		audio := "ba"
		if m.Language != "" {
			audio = "ba[language=" + m.Language + "]/ba"
		}
		if m.Audio {
			format = audio + "/b"
		} else {
			height := ""
			if m.Height > 0 {
				height = fmt.Sprintf("[height<=%d]", m.Height)
			}
			format = "bv" + height + "+(" + audio + ")/b" + height
		}
	}
	args := []string{"--no-playlist", "--no-simulate", "--no-overwrites", "--abort-on-unavailable-fragments", "--quiet", "--progress", "--newline",
		"--progress-template", `download:HAUL {"Done":%(progress.downloaded_bytes|0)s,"Total":%(progress.total_bytes|0)s,"Speed":%(progress.speed|0)s,"Phase":"downloading"}`,
		"--progress-template", `postprocess:HAUL {"Phase":"processing"}`,
		"--print", "after_move:HAUL_DONE %(ext)s", "-f", format, "-o", "media.%(ext)s"}
	if m.Audio {
		return append(args, "-x", "--audio-format", m.Extension())
	}
	return append(args, "--merge-output-format", m.Extension(), "--remux-video", m.Extension())
}

// Download writes into a fresh, private workspace supplied by the daemon.
// Interrupted segments cannot safely be spliced across extractions.
func Download(ctx context.Context, j core.Job, dir string, report func(Progress)) error {
	cmd, cleanup, err := command(ctx, j.URL, *j.Media, options(*j.Media)...)
	if err != nil {
		return err
	}
	defer cleanup()
	cmd.Dir = dir
	output, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return errors.New("cannot start yt-dlp")
	}
	scanner := bufio.NewScanner(output)
	complete := false
	for scanner.Scan() {
		line := scanner.Text()
		if line == "HAUL_DONE "+j.Media.Extension() {
			complete = true
			continue
		}
		var p Progress
		if strings.HasPrefix(line, "HAUL ") && json.Unmarshal([]byte(line[5:]), &p) == nil && (p.Phase == "processing" || p.Phase == "downloading") {
			report(p)
		}
	}
	output.Close()
	if cmd.Wait() != nil || scanner.Err() != nil || !complete || ctx.Err() != nil {
		return errors.New("media interrupted or format unavailable, check format and restart")
	}
	report(Progress{Phase: "checking media"})
	path := filepath.Join(dir, "media."+j.Media.Extension())
	f, err := os.Lstat(path)
	if err != nil || !f.Mode().IsRegular() || f.Size() == 0 {
		return errors.New("missing media output")
	}
	check, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	probe := exec.CommandContext(check, "ffprobe", "-v", "error", "-show_entries", "stream=codec_type", "-of", "csv=p=0", path)
	probe.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	out, err := probe.Output()
	kind := "video"
	if j.Media.Audio {
		kind = "audio"
	}
	if err != nil || !strings.Contains(string(out), kind) {
		return errors.New("media stream verification failed")
	}
	if err := os.Link(path, j.Payload()); err != nil {
		return errors.New("cannot stage media without overwriting")
	}
	return os.Remove(path)
}
