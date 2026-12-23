// Package core contains the queue model and local protocol shared by Haul clients.
package core

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const (
	Queued     = "queued"
	Scheduled  = "scheduled"
	Active     = "downloading"
	Paused     = "paused"
	Retrying   = "retrying"
	Failed     = "failed"
	Completed  = "completed"
	Cancelled  = "cancelled"
	Publishing = "publishing"
)

// Source is embedded to keep existing jobs' ETag field readable.
type Source struct {
	ETag, LastModified string
	SourceSize         int64
	RangeStatus        string `json:",omitempty"`
}

// FileStamp identifies a Linux filesystem object and detects modifications while idle.
type FileStamp struct {
	Device, Inode           uint64
	Size, Changed, Modified int64
}

type Ownership struct {
	Stage, Payload, Control, Published FileStamp
	Writing                            bool `json:",omitempty"`
}

type Verification struct {
	Bytes, Received int64
	Elapsed         time.Duration
}
type ServerRate struct {
	Source int
	Speed  int64
}
type Signature struct {
	Data   []byte
	Signer string
}
type MediaWorkspace struct {
	Name      string
	Directory FileStamp
	Files     map[string]FileStamp
}

type Job struct {
	MediaWork         []MediaWorkspace `json:",omitempty"`
	VerifyBytes       int64            `json:",omitempty"`
	AllowVerification bool             `json:"-"` // one attempt only, never restore after daemon restart
	Media             *Media           `json:",omitempty"`
	Signature         *Signature       `json:",omitempty"`
	Rates             []ServerRate     `json:",omitempty"`
	BatchID           string           `json:",omitempty"`
	SpeedLimit        int64            `json:",omitempty"`
	Mirrors           []string         `json:",omitempty"`
	Allocated         int              `json:",omitempty"`
	MaxConnections    int              `json:",omitempty"`
	Candidate         string           `json:",omitempty"`
	Recheck           bool             `json:",omitempty"`
	Check             Verification     `json:",omitzero"`
	Source
	ID, URL, Path, Playlist, Checksum string
	State, Problem                    string
	Phase                             string `json:",omitempty"`
	Hold                              string `json:",omitempty"`
	Manual                            bool
	Schedule                          Schedule
	RetryAt                           time.Time
	Retries                           int
	Total, Done, Speed                int64
	Connections                       int
	Pieces                            string
	Created                           time.Time
	Device, Inode                     uint64
	Owned                             *Ownership `json:",omitempty"`
	Removal                           string     `json:",omitempty"`
}

func (j Job) Name() string    { return filepath.Base(j.Path) }
func (j Job) Stage() string   { return filepath.Join(filepath.Dir(j.Path), ".haul-"+j.ID) }
func (j Job) Payload() string { return filepath.Join(j.Stage(), "payload") }
func (j Job) Terminal() bool {
	return j.State == Completed || j.State == Failed || j.State == Cancelled || j.State == Publishing
}
func ID() string { var b [8]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return -1
		}
		return r
	}, s)
}
func Filename(raw string) (string, error) {
	u, e := url.Parse(raw)
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, " \t\r\n") {
		return "", fmt.Errorf("expected a direct HTTP(S) URL without credentials")
	}
	name := strings.TrimSpace(Clean(filepath.Base(u.Path)))
	if strings.HasSuffix(u.Path, "/") || name == "" || name == "." || name == ".." {
		name = "download"
	}
	if len(name) > 240 {
		return "", fmt.Errorf("filename too long")
	}
	return name, nil
}

type Playlist struct {
	SpeedLimit      int64 `json:",omitempty"`
	Name, Directory string
	Parallel        int
	Paused          bool
	Schedule        Schedule
}
type Bandwidth struct {
	Configured, Global int64
	Saved              *int64
	Temporary          bool
}

func (j Job) Limit(p *Playlist) int64 {
	if p != nil && p.SpeedLimit > 0 && (j.SpeedLimit == 0 || p.SpeedLimit < j.SpeedLimit) {
		return p.SpeedLimit
	}
	return j.SpeedLimit
}

type Queue struct {
	Bandwidth Bandwidth
	Jobs      []*Job
	Lists     []*Playlist
}

func (q Queue) List(name string) *Playlist {
	for _, p := range q.Lists {
		if p.Name == name {
			return p
		}
	}
	return nil
}

const Protocol = 1

type RemovalItem struct {
	ID, Path, Stage, State, Reason string
	Done, Total                    int64
}

type RemovalPreview struct {
	Cleanup bool `json:",omitempty"`
	Key     string
	Delete  bool
	Items   []RemovalItem
}

type Request struct {
	MediaTitles                   []string   `json:",omitempty"`
	AllowVerification             bool       `json:",omitempty"`
	Media                         *Media     `json:",omitempty"`
	Signature                     *Signature `json:",omitempty"`
	JSON, Wait                    bool       `json:"-"`
	SpeedLimit                    int64      `json:",omitempty"`
	Mirrors                       []string   `json:",omitempty"`
	MaxConnections                int        `json:",omitempty"`
	Version                       int
	Op                            string
	IDs, URLs                     []string
	Playlist, Directory, Checksum string
	Parallel                      int
	Schedule                      Schedule
	Delete                        bool
	Confirmation                  string `json:",omitempty"`
	DeleteMany                    bool   `json:",omitempty"`
	Batch                         bool   `json:",omitempty"` // opt into per-job outcomes
	ExactIDs                      bool   `json:",omitempty"` // never reinterpret a vanished ID as a prefix
	Quick                         bool   `json:",omitempty"` // Space/tray must not resume stopped jobs
}
type Response struct {
	Goroutines int `json:",omitempty"`
	Error      string
	IDs        []string
	Queue      *Queue
	Changes    []*Job
	Preview    *RemovalPreview `json:",omitempty"`
	Results    []ActionResult  `json:",omitempty"`
}

const (
	Applied = "applied"
	Skipped = "skipped"
)

type ActionResult struct {
	ID, Status, Reason string
}

type Schedule struct {
	At     time.Time
	Window string
	Days   string
}

func ParseSchedule(s string) (Schedule, error) {
	var out Schedule
	s = strings.TrimSpace(s)
	if s == "" || s == "off" {
		return out, nil
	}
	if t, e := time.ParseInLocation("2006-01-02 15:04", s, time.Local); e == nil {
		out.At = t
		return out, nil
	}
	fields := strings.Fields(strings.ToLower(s))
	if len(fields) == 2 {
		out.Days = fields[0]
		for _, day := range strings.Split(out.Days, ",") {
			if len(day) != 3 || !strings.Contains(",sun,mon,tue,wed,thu,fri,sat,", ","+day+",") {
				return Schedule{}, fmt.Errorf("use mon,tue,... for weekdays")
			}
		}
	} else if len(fields) != 1 {
		return out, fmt.Errorf("invalid schedule")
	}
	out.Window = fields[len(fields)-1]
	a, b, ok := strings.Cut(out.Window, "-")
	if !ok || len(a) != 5 || len(b) != 5 || a == b {
		return out, fmt.Errorf("expected 02:00-07:00 or YYYY-MM-DD HH:MM")
	}
	for _, v := range []string{a, b} {
		if _, e := time.Parse("15:04", v); e != nil {
			return out, e
		}
	}
	return out, nil
}
func (s Schedule) String() string {
	if !s.At.IsZero() {
		return s.At.Local().Format("2006-01-02 15:04")
	}
	return strings.TrimSpace(s.Days + " " + s.Window)
}
func (s Schedule) Allows(t time.Time) bool {
	if t.Before(s.At) {
		return false
	}
	if s.Window == "" {
		return true
	}
	a, b, _ := strings.Cut(s.Window, "-")
	hm := t.Format("15:04")
	if a < b {
		if hm < a || hm >= b {
			return false
		}
	} else if hm < b {
		t = t.AddDate(0, 0, -1)
	} else if hm < a {
		return false
	}
	return s.Days == "" || strings.Contains(s.Days, strings.ToLower(t.Weekday().String()[:3]))
}
func Bytes(n int64) string {
	if n < 0 {
		return "?"
	}
	v := float64(n)
	for _, u := range []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"} {
		if v < 1024 || u == "PiB" {
			if u == "B" {
				return fmt.Sprintf("%d B", n)
			}
			return fmt.Sprintf("%.1f %s", v, u)
		}
		v /= 1024
	}
	return "?"
}
func (j Job) Percent() string {
	if j.State == Completed {
		return "100%"
	}
	if j.Total <= 0 {
		return "--"
	}
	return fmt.Sprintf("%.0f%%", min(100, 100*float64(j.Done)/float64(j.Total)))
}
func (j Job) ETA() string {
	if j.Total <= 0 || j.Speed <= 0 {
		return "--"
	}
	s := max(0, (j.Total-j.Done)/j.Speed)
	if s >= 3600 {
		return fmt.Sprintf("%dh%02dm", s/3600, s%3600/60)
	}
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}
func Expand(path string) string {
	if strings.HasPrefix(path, "~/") {
		h, _ := os.UserHomeDir()
		return filepath.Join(h, path[2:])
	}
	return path
}
