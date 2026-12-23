package main

import (
	"strings"
	"testing"

	"haul/internal/core"
)

func TestCLI(t *testing.T) {
	r, e := parse([]string{"playlist", "create", "course", "--parallel", "3"})
	if e != nil || r.Op != "playlist-create" || r.Playlist != "course" || r.Parallel != 3 {
		t.Fatalf("%+v %v", r, e)
	}
	r, e = parse([]string{"schedule", "--playlist", "course", "--window", "23:00-06:00", "--days", "mon,wed"})
	if e != nil || r.Op != "playlist-schedule" || r.Schedule.String() != "mon,wed 23:00-06:00" {
		t.Fatalf("%+v %v", r, e)
	}
	r, e = parse([]string{"schedule", "abc", "--at", "2027-01-10 10:00"})
	if e != nil || r.IDs[0] != "abc" || r.Schedule.At.IsZero() {
		t.Fatalf("%+v %v", r, e)
	}
	for _, args := range [][]string{{"restart", "abc"}, {"schedule", "abc", "--at", "22:00-03:00"}, {"schedule", "abc", "--days", "mon"}, {"remove", "abc", "--yes"}} {
		if _, e := parse(args); e == nil {
			t.Fatalf("unexpected acceptance %v", args)
		}
	}
}

func TestBatchCLI(t *testing.T) {
	r, err := parse([]string{"pause", "abc", "def"})
	if err != nil || !r.Batch || r.ExactIDs {
		t.Fatal("missing prefix batch", err)
	}
	var out strings.Builder
	res := core.Response{Results: []core.ActionResult{{ID: "abc1", Status: core.Applied, Reason: "pause accepted"}}}
	if err := reportActions(&out, res); err != nil || !strings.Contains(out.String(), "1 applied, 0 skipped, 0 failed") {
		t.Fatal(out.String(), err)
	}
	for _, status := range []string{core.Skipped, core.Failed} {
		out.Reset()
		mixed := res
		mixed.Results = append(mixed.Results, core.ActionResult{ID: "def2", Status: status, Reason: "unavailable"})
		err := reportActions(&out, mixed)
		if err == nil || !strings.Contains(err.Error(), "1 applied") || !strings.Contains(out.String(), "def2\t"+status+"\tunavailable") {
			t.Fatal(out.String(), err)
		}
	}
}

func TestRemovalCLI(t *testing.T) {
	for _, tc := range []struct {
		args           []string
		op             string
		physical, many bool
	}{
		{[]string{"remove", "a", "b"}, "preview-remove", false, false},
		{[]string{"remove", "a", "--delete"}, "preview-remove", true, false},
		{[]string{"remove", "a", "--confirm", "code"}, "commit-remove", false, false},
		{[]string{"remove", "--delete", "a", "b", "--confirm-delete-many", "code"}, "commit-remove", true, true},
	} {
		r, err := parse(tc.args)
		if err != nil || r.Op != tc.op || r.Delete != tc.physical || r.DeleteMany != tc.many || tc.op == "commit-remove" && r.Confirmation != "code" {
			t.Fatalf("%v => %+v %v", tc.args, r, err)
		}
	}
	for _, args := range [][]string{{"remove", "--delete"}, {"remove", "a", "--confirm-delete-many", "x"}, {"remove", "a", "--delete", "--confirm", "x", "--confirm-delete-many", "y"}} {
		if _, err := parse(args); err == nil {
			t.Fatal("invalid confirmation accepted", args)
		}
	}
}

func TestAutomation(t *testing.T) {
	r, err := parse([]string{"https://example.org/file?token=secret", "--wait", "--json"})
	if err != nil || !r.Wait || !r.JSON || r.Op != "add" {
		t.Fatal(err)
	}
	q := &core.Queue{Jobs: []*core.Job{{ID: "job", State: core.Publishing, URL: r.URLs[0], Source: core.Source{ETag: "secret"}}}}
	if _, done, _ := snapshot(q, []string{"job"}); done {
		t.Fatal("publishing is not complete")
	}
	r.Wait = false
	var out strings.Builder
	if err := automation(&out, r, core.Response{Queue: q}); err != nil || strings.Contains(out.String(), "secret") || !strings.Contains(out.String(), "publishing") {
		t.Fatal(out.String(), err)
	}
	q.Jobs[0].State = core.Completed
	if _, done, failed := snapshot(q, []string{"job"}); !done || failed {
		t.Fatal("completion")
	}
	if _, done, failed := snapshot(q, []string{"gone"}); !done || !failed {
		t.Fatal("missing")
	}
}

func TestVerificationPermission(t *testing.T) {
	for _, op := range []string{"resume", "retry"} {
		r, e := parse([]string{op, "abc"})
		if e != nil || r.AllowVerification {
			t.Fatal(op, e)
		}
		r, e = parse([]string{op, "--allow-verification", "abc"})
		if e != nil || !r.AllowVerification || len(r.IDs) != 1 || r.IDs[0] != "abc" {
			t.Fatal(op, e)
		}
	}
}
func TestLimitFlags(t *testing.T) {
	for args, op := range map[string]string{"8Mbps": "limit", "--save 8Mbps": "limit-save", "--playlist series 8Mbps": "limit-playlist", "8Mbps --id ab": "limit-file", "--config": "limit-config", "--save --id ab 1": "", "--id ab --playlist x 0": "", "--playlist= 8Mbps": ""} {
		r, err := parse(strings.Fields("limit " + args))
		if op == "" && err == nil || op != "" && (err != nil || r.Op != op || op != "limit-config" && r.SpeedLimit != 1000000) {
			t.Errorf("%s: %+v %v", args, r, err)
		}
	}
}

func TestCleanupCLI(t *testing.T) {
	r, err := parse([]string{"cleanup"})
	if err != nil || r.Op != "preview-cleanup" {
		t.Fatal(r, err)
	}
	r, err = parse([]string{"cleanup", "--confirm", "token"})
	if err != nil || r.Op != "commit-cleanup" || r.Confirmation != "token" {
		t.Fatal(r, err)
	}
	if _, err = parse([]string{"cleanup", "job"}); err == nil {
		t.Fatal("unexpected argument accepted")
	}
}
