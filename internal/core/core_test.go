package core

import (
	"slices"
	"testing"
	"time"
)

func TestFileActions(t *testing.T) {
	for _, tc := range []struct {
		state  string
		manual bool
		allow  []string
	}{
		{Active, false, []string{"pause", "cancel", "remove", "delete"}},
		{Active, true, []string{"resume", "cancel", "remove", "delete"}},
		{Queued, false, []string{"pause", "cancel", "remove", "delete", "restart"}},
		{Scheduled, false, []string{"pause", "cancel", "remove", "delete", "restart"}},
		{Paused, false, []string{"pause", "cancel", "remove", "delete", "restart"}},
		{Paused, true, []string{"resume", "cancel", "remove", "delete", "restart"}},
		{Retrying, false, []string{"pause", "cancel", "remove", "delete", "restart"}},
		{Cancelled, false, []string{"resume", "remove", "delete", "restart"}},
		{Failed, false, []string{"retry", "cancel", "remove", "delete", "restart"}},
		{Completed, true, []string{"remove", "delete"}},
		{Publishing, false, nil},
	} {
		j := Job{State: tc.state, Manual: tc.manual}
		for _, op := range []string{"pause", "resume", "cancel", "retry", "restart", "remove", "delete"} {
			if (j.ActionBlock(op) == "") != slices.Contains(tc.allow, op) {
				t.Errorf("%s manual=%v action %s", tc.state, tc.manual, op)
			}
		}
	}
}

func TestSchedule(t *testing.T) {
	s, e := ParseSchedule("mon,wed 23:00-06:00")
	if e != nil {
		t.Fatal(e)
	}
	for value, want := range map[string]bool{"2026-01-05 22:59": false, "2026-01-05 23:00": true, "2026-01-06 04:00": true, "2026-01-06 06:00": false, "2026-01-06 23:10": false, "2026-01-07 23:10": true} {
		now, _ := time.ParseInLocation("2006-01-02 15:04", value, time.Local)
		if s.Allows(now) != want {
			t.Errorf("window at %s", value)
		}
	}
	once, e := ParseSchedule("2026-01-05 13:05")
	if e != nil || once.Allows(once.At.Add(-time.Second)) || !once.Allows(once.At.Add(time.Hour)) {
		t.Fatalf("one-shot %+v %v", once, e)
	}
	for _, bad := range []string{"25:00-06:00", "11:01-11:01", "sat,tax 13:00-14:00", "tomorrow"} {
		if _, e := ParseSchedule(bad); e == nil {
			t.Error(bad)
		}
	}
}
func TestFilename(t *testing.T) {
	for raw, name := range map[string]string{"http://localhost/a%20b?secret=1": "a b", "https://test/..": "download", "https://test/thing/": "download", "https://test/%1Bfile": "file"} {
		if got, e := Filename(raw); e != nil || got != name {
			t.Errorf("%q got %q, %v", raw, got, e)
		}
	}
	for _, bad := range []string{"ftp://host", "http:///empty", "https://user:pass@host", "magnet:bad"} {
		if _, e := Filename(bad); e == nil {
			t.Error(bad)
		}
	}
}
