package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"haul/internal/client"
	"haul/internal/core"
)

var version = "dev"
var revision = "unknown"
var errTransfers = errors.New("one or more downloads failed, were stopped or disappeared")

func completion(shell string) error {
	const commands = "add list status probe limit pause resume cancel retry remove cleanup restart repair replace up down playlist schedule doctor service daemon tray version help completion"
	switch shell {
	case "bash":
		fmt.Printf("complete -W '%s' haul\n", commands)
	case "zsh":
		fmt.Printf("#compdef haul\n_arguments '1:command:(%s)' '*:file:_files'\n", commands)
	case "fish":
		fmt.Printf("complete -c haul -n __fish_use_subcommand -a '%s'\n", commands)
	default:
		return errors.New("choose bash, zsh or fish")
	}
	return nil
}

type jobStatus struct {
	ID, State, Phase   string
	Done, Total, Speed int64
}

func snapshot(q *core.Queue, ids []string) ([]jobStatus, bool, bool) {
	rows := []jobStatus{}
	selected := map[string]bool{}
	for _, id := range ids {
		selected[id] = true
	}
	settled, failed := true, false
	for _, j := range q.Jobs {
		if len(ids) > 0 && !selected[j.ID] {
			continue
		}
		delete(selected, j.ID)
		rows = append(rows, jobStatus{j.ID, j.State, j.Phase, j.Done, j.Total, j.Speed})
		if !j.Terminal() || j.State == core.Publishing || j.Phase != "" {
			settled = false
		}
		if j.State == core.Cancelled || j.State == core.Failed {
			failed = true
		}
	}
	for id := range selected {
		rows = append(rows, jobStatus{ID: id, State: "missing"})
		failed = true
	}
	return rows, settled, failed
}

func automation(w io.Writer, r core.Request, res core.Response) error {
	var rows []jobStatus
	failed := false
	if r.Wait {
		for {
			status, err := client.Call(core.Request{Op: "status"})
			if err != nil {
				return err
			}
			var settled bool
			rows, settled, failed = snapshot(status.Queue, res.IDs)
			if settled {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
	} else if res.Queue != nil {
		rows, _, _ = snapshot(res.Queue, nil)
	}
	if r.JSON {
		// Never serialize raw jobs (signed URLs, validator values or local secrets).
		out := struct {
			IDs     []string
			Jobs    []jobStatus
			Results []core.ActionResult
			Preview *core.RemovalPreview `json:",omitempty"`
		}{res.IDs, rows, res.Results, res.Preview}
		if err := json.NewEncoder(w).Encode(out); err != nil {
			return err
		}
		if c := res.Counts(); c.Failed+c.Skipped > 0 {
			return errors.New(c.String())
		}
		if res.Preview != nil && !res.Preview.Cleanup && res.Preview.Key == "" {
			return errors.New("no eligible downloads")
		}
	} else {
		for _, j := range rows {
			fmt.Fprintln(w, j.ID, j.State)
		}
	}
	if failed {
		return errTransfers
	}
	return nil
}

func shorthand(args []string) []string {
	if strings.HasPrefix(args[0], "https://") || strings.HasPrefix(args[0], "http://") {
		return append([]string{"add"}, args...)
	}
	return args
}
