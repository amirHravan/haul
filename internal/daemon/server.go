// Package daemon serializes queue commands, engine events and scheduled work.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"haul/internal/core"
)

type request struct {
	msg   core.Request
	reply chan []byte
}

func encode(r core.Response) []byte { b, _ := json.Marshal(r); return append(b, '\n') }
func (m *manager) broadcast(r core.Response) {
	if len(m.clients) == 0 {
		return
	}
	data := encode(r)
	for c := range m.clients {
		select {
		case c <- data:
		default:
			delete(m.clients, c)
			close(c)
		}
	}
}
func (m *manager) handle(c request) {
	switch c.msg.Op {
	case "limit", "limit-save", "limit-config", "limit-file", "limit-playlist":
		var res core.Response
		if err := m.bandwidth(c.msg); err != nil {
			res.Error = err.Error()
		} else {
			m.broadcast(core.Response{Queue: &m.q})
		}
		c.reply <- encode(res)
	case "metrics":
		c.reply <- encode(core.Response{Goroutines: runtime.NumGoroutine()})
	case "preview-cleanup":
		c.reply <- encode(m.previewCleanup())
	case "commit-cleanup":
		c.reply <- encode(m.commitCleanup(c.msg.Confirmation))
	case "preview-remove":
		c.reply <- encode(m.previewRemoval(c.msg))
	case "commit-remove":
		m.beginRemoval(c)
	case "tray":
		var visible core.Queue
		for _, j := range m.q.Jobs {
			if j.State == core.Paused || j.State == core.Failed || j.State == core.Active || j.Manual && !j.Terminal() {
				visible.Jobs = append(visible.Jobs, j)
			}
		}
		c.reply <- encode(core.Response{Queue: &visible})
	case "watch":
		m.clients[c.reply] = true
		fallthrough
	case "list", "status":
		c.reply <- encode(core.Response{Queue: &m.q})
	case "disconnect":
		delete(m.clients, c.reply)
	default:
		c.reply <- encode(m.command(c.msg))
	}
}

func serve(ctx context.Context, conn net.Conn, commands chan request) {
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var r core.Request
	if e := json.NewDecoder(conn).Decode(&r); e != nil {
		return
	}
	if r.Version != core.Protocol || r.Op == "disconnect" {
		conn.Write(encode(core.Response{Error: "unsupported Haul protocol version or operation"}))
		return
	}
	reply := make(chan []byte, 16)
	select {
	case commands <- request{r, reply}:
	case <-ctx.Done():
		return
	}
	if r.Op == "watch" {
		defer func() {
			select {
			case commands <- request{core.Request{Op: "disconnect"}, reply}:
			case <-ctx.Done():
			}
		}()
	}
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	for {
		var b []byte
		select {
		case <-ctx.Done():
			return
		case data, ok := <-reply:
			if !ok {
				return
			}
			b = data
		case <-heartbeat.C:
			if r.Op != "watch" {
				continue
			}
			b = []byte("{}\n")
		}
		conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, e := conn.Write(b); e != nil || r.Op != "watch" {
			return
		}
	}
}

func Run(ctx context.Context, cfg core.Config) error {
	syscall.Umask(0077)
	for _, kind := range []string{"RUNTIME", "DATA", "STATE"} {
		dir := core.Dir(kind)
		if e := os.MkdirAll(dir, 0700); e != nil {
			return e
		}
		if e := os.Chmod(dir, 0700); e != nil {
			return e
		}
	}
	lock, e := os.OpenFile(filepath.Join(core.Dir("RUNTIME"), "daemon.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("another Haul daemon is running")
	}
	s, q, e := openStore()
	if e != nil {
		return e
	}
	defer s.db.Close()
	q.Bandwidth.Configured, _ = strconv.ParseInt(cfg.Downloads.Limit, 10, 64)
	q.Bandwidth.Global = q.Bandwidth.Configured
	if q.Bandwidth.Saved != nil {
		q.Bandwidth.Global = *q.Bandwidth.Saved
		cfg.Downloads.Limit = strconv.FormatInt(q.Bandwidth.Global, 10)
	}
	m := manager{cfg: cfg, q: q, store: s, probes: make(chan probed, cfg.Downloads.Max), wake: make(chan struct{}, 1), clients: map[chan []byte]bool{}}
	os.Remove(core.Socket())
	ln, e := net.Listen("unix", core.Socket())
	if e != nil {
		return e
	}
	defer ln.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	commands := make(chan request)
	go func() {
		for {
			conn, e := ln.Accept()
			if e != nil {
				return
			}
			go serve(ctx, conn, commands)
		}
	}()
	return m.loop(ctx, commands)
}
