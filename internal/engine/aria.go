// Package engine adapts the private aria2 process to Haul's transfer interface.
package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gorilla/websocket"

	"haul/internal/core"
)

type Status struct {
	Rates                       []core.ServerRate `json:"-"`
	GID                         string            `json:"gid"`
	Status, Bitfield, ErrorCode string
	Total                       int64 `json:"totalLength,string"`
	Done                        int64 `json:"completedLength,string"`
	Speed                       int64 `json:"downloadSpeed,string"`
	Connections                 int   `json:"connections,string"`
	Verified                    int64 `json:"verifiedLength,string"`
	Verifying                   bool  `json:"verifyIntegrityPending,string"`
	Count                       int   `json:"numPieces,string"`
}

// Pieces reduces possibly millions of bits to a bounded strip of completion ratios.
func (s Status) Pieces() string {
	const hex = "0123456789abcdef"
	n := min(len(s.Bitfield)*4, s.Count)
	if n == 0 {
		return ""
	}
	width := min(n, 80)
	out := make([]byte, width)
	for i := range out {
		start, end := i*n/width, (i+1)*n/width
		done := 0
		for bit := start; bit < end; bit++ {
			b := strings.IndexByte(hex, s.Bitfield[bit/4])
			if b >= 0 && b&(8>>(bit%4)) != 0 {
				done++
			}
		}
		out[i] = '0' + byte(done*4/(end-start))
	}
	return string(out)
}

var ErrRejected = errors.New("aria2 rejected command")

type Engine interface {
	Add(core.Job, string) error
	SetLimit(string) error
	SetJobLimit(string, int64) error
	Pause(string) error
	Resume(string) error
	Remove(string) error
	Forget(string) error
	Poll([]string) ([]Status, error)
	Exited() <-chan struct{}
	Close()
}

type aria struct {
	relay       *relay
	cmd         *exec.Cmd
	cfg         core.Config
	addr, token string
	http        http.Client
	exited      chan struct{}
}

func Start(c core.Config, wake chan<- struct{}) (Engine, error) {
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return nil, e
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	a := &aria{cfg: c, addr: "127.0.0.1:" + strconv.Itoa(port) + "/jsonrpc", token: core.ID() + core.ID(), exited: make(chan struct{}), http: http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 2}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	f, e := os.CreateTemp(core.Dir("RUNTIME"), "aria-*.conf")
	if e != nil {
		return nil, e
	}
	defer os.Remove(f.Name())
	_, e = fmt.Fprintf(f, "rpc-secret=%s\n", a.token)
	ce := f.Close()
	if e != nil {
		return nil, e
	}
	if ce != nil {
		return nil, ce
	}
	a.cmd = exec.Command("aria2c", "--conf-path="+f.Name(), "--enable-rpc", "--rpc-listen-all=false", "--rpc-listen-port="+strconv.Itoa(port),
		"--stop-with-process="+strconv.Itoa(os.Getpid()), "--max-concurrent-downloads="+strconv.Itoa(c.Downloads.Max), "--max-overall-download-limit="+c.Downloads.Limit,
		"--no-netrc=true", "--auto-save-interval=1", "--max-tries=1", "--disk-cache=8M", "--file-allocation=none", "--follow-torrent=false", "--follow-metalink=false", "--always-resume=true", "--auto-file-renaming=false", "--allow-overwrite=false", "--summary-interval=0", "--enable-color=false", "--max-download-result=512")
	a.cmd.Args = append(a.cmd.Args, "--connect-timeout="+strconv.Itoa(int(c.Network.ConnectTimeout/time.Second)), "--timeout="+strconv.Itoa(int(c.Network.Timeout/time.Second)), "--check-certificate=true")
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasSuffix(strings.ToUpper(k), "_PROXY") || k == c.Network.ProxyEnv {
			continue
		}
		secret := false
		for _, v := range c.Network.Headers {
			if k == v {
				secret = true
			}
		}
		if !secret {
			a.cmd.Env = append(a.cmd.Env, kv)
		}
	}
	a.cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if e = a.cmd.Start(); e != nil {
		return nil, fmt.Errorf("start aria2c (install aria2): %w", e)
	}
	go func() { a.cmd.Wait(); close(a.exited) }()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-a.exited:
			return nil, errors.New("aria2c exited during startup, check aria2 version and configuration")
		case <-time.After(40 * time.Millisecond):
		}
		if a.call("aria2.getVersion", nil) == nil {
			go a.events(wake)
			if c.Network.ProxyEnv != "" || len(c.Network.Headers) > 0 {
				a.relay, e = newRelay(c.Network)
				if e != nil {
					a.Close()
					return nil, e
				}
				go func() { <-a.exited; a.relay.server.Close(); a.relay.client.CloseIdleConnections() }()
			}
			return a, nil
		}
	}
	a.Close()
	return nil, errors.New("aria2c RPC startup timed out")
}

func (a *aria) Exited() <-chan struct{} { return a.exited }
func (a *aria) Close() {
	defer a.http.CloseIdleConnections()
	select {
	case <-a.exited:
		return
	default:
	}
	a.call("aria2.forceShutdown", nil)
	select {
	case <-a.exited:
	case <-time.After(4 * time.Second):
		a.cmd.Process.Kill()
		<-a.exited
	}
}
func (a *aria) events(wake chan<- struct{}) {
	// Events only wake the polling loop. Reconciliation also runs if WebSocket fails.
	dialer := websocket.Dialer{HandshakeTimeout: 2 * time.Second}
	ws, _, e := dialer.Dial("ws://"+a.addr, nil)
	if e != nil {
		return
	}
	defer ws.Close()
	for {
		if _, _, e := ws.ReadMessage(); e != nil {
			return
		}
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}
func (a *aria) call(method string, out any, args ...any) error {
	if method != "system.multicall" {
		args = append([]any{"token:" + a.token}, args...)
	}
	data, e := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": "haul", "method": method, "params": args})
	if e != nil {
		return e
	}
	res, e := a.http.Post("http://"+a.addr, "application/json", bytes.NewReader(data))
	if e != nil {
		return fmt.Errorf("aria2 RPC unavailable: %w", e)
	}
	defer res.Body.Close()
	var r struct {
		Result json.RawMessage
		Error  *struct{ Code int }
	}
	if e = json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(&r); e != nil {
		return e
	}
	if r.Error != nil {
		return fmt.Errorf("%w %s (code %d)", ErrRejected, method, r.Error.Code)
	}
	if out != nil {
		return json.Unmarshal(r.Result, out)
	}
	return nil
}
func (a *aria) Add(j core.Job, gid string) error {
	d := a.cfg.Downloads
	if j.Allocated > 0 {
		d.Connections = j.Allocated
	}
	opts := map[string]string{"gid": gid, "dir": j.Stage(), "out": "payload", "split": strconv.Itoa(d.Connections), "max-connection-per-server": strconv.Itoa(d.Connections), "min-split-size": d.Split}
	if j.SpeedLimit > 0 {
		opts["max-download-limit"] = strconv.FormatInt(j.SpeedLimit, 10)
	}
	if j.Checksum != "" {
		opts["checksum"] = "sha-256=" + j.Checksum
	}
	if j.ETag != "" {
		opts["header"] = "If-Match: " + j.ETag
	} else if j.LastModified != "" {
		opts["header"] = "If-Unmodified-Since: " + j.LastModified
	}
	urls := append([]string{j.URL}, j.Mirrors...)
	if len(urls) > 1 {
		delete(opts, "header")
	}
	if a.relay != nil {
		for i, raw := range urls {
			urls[i] = a.relay.add(gid, raw)
		}
	}
	err := a.call("aria2.addUri", nil, urls, opts)
	if a.relay != nil && errors.Is(err, ErrRejected) {
		a.relay.forget(gid)
	}
	return err
}
func (a *aria) SetJobLimit(gid string, rate int64) error {
	return a.call("aria2.changeOption", nil, gid, map[string]string{"max-download-limit": strconv.FormatInt(rate, 10)})
}
func (a *aria) SetLimit(limit string) error {
	return a.call("aria2.changeGlobalOption", nil, map[string]string{"max-overall-download-limit": limit})
}
func (a *aria) Pause(gid string) error  { return a.call("aria2.forcePause", nil, gid) }
func (a *aria) Resume(gid string) error { return a.call("aria2.unpause", nil, gid) }
func (a *aria) Remove(gid string) error { return a.call("aria2.forceRemove", nil, gid) }
func (a *aria) Forget(gid string) error {
	if a.relay != nil {
		a.relay.forget(gid)
	}
	return a.call("aria2.removeDownloadResult", nil, gid)
}
func (a *aria) Poll(ids []string) ([]Status, error) {
	return a.PollDetails(ids, false)
}
func (a *aria) PollDetails(ids []string, details bool) ([]Status, error) {
	calls := make([]any, 0, len(ids))
	keys := []string{"gid", "status", "errorCode", "totalLength", "completedLength", "downloadSpeed", "connections", "bitfield", "numPieces", "verifiedLength", "verifyIntegrityPending"}
	for _, id := range ids {
		calls = append(calls, map[string]any{"methodName": "aria2.tellStatus", "params": []any{"token:" + a.token, id, keys}})
	}
	if details {
		for _, id := range ids {
			calls = append(calls, map[string]any{"methodName": "aria2.getServers", "params": []any{"token:" + a.token, id}})
		}
	}
	var results []json.RawMessage
	if e := a.call("system.multicall", &results, calls); e != nil {
		return nil, e
	}
	if len(results) != len(calls) {
		return nil, errors.New("incomplete aria2 response")
	}
	statuses := make([]Status, len(ids))
	for i, row := range results[:len(ids)] {
		var result []Status
		if e := json.Unmarshal(row, &result); e != nil || len(result) != 1 || result[0].GID != ids[i] {
			return nil, errors.New("aria2 transfer unavailable")
		}
		statuses[i] = result[0]
		if details {
			statuses[i].Rates = serverRates(results[len(ids)+i])
		}
	}
	return statuses, nil
}

func Failure(code string) (string, bool) {
	switch code {
	case "29":
		return "server temporarily unavailable", true
	case "2", "5", "6", "7", "19":
		return "network interruption or timeout", true
	case "3", "4":
		return "file not found", false
	case "8":
		return "server refused resume, use restart", false
	case "9":
		return "not enough disk space", false
	case "13", "14", "15", "16", "17", "18":
		return "cannot access download file or directory", false
	case "22":
		return "unexpected HTTP response, check the URL and permissions", false
	case "24":
		return "authorization failed or URL expired", false
	case "32":
		return "checksum mismatch, use restart", false
	default:
		return "aria2 transfer error " + code, false
	}
}

// getServers can include signed URIs. Retain only snapshot-local source numbers.
func serverRates(row json.RawMessage) []core.ServerRate {
	var files [][]struct {
		Servers []struct {
			URI   string
			Speed int64 `json:"downloadSpeed,string"`
		}
	}
	if json.Unmarshal(row, &files) != nil || len(files) != 1 {
		return nil
	}
	sources := map[string]int{}
	var rates []core.ServerRate
	for _, f := range files[0] {
		for _, s := range f.Servers {
			if sources[s.URI] == 0 {
				sources[s.URI] = len(sources) + 1
			}
			rates = append(rates, core.ServerRate{Source: sources[s.URI], Speed: s.Speed})
		}
	}
	return rates
}
