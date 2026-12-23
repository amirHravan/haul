package client

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"haul/internal/core"
)

func Ensure() error {
	probe := func() bool {
		c, e := net.DialTimeout("unix", core.Socket(), 200*time.Millisecond)
		if e != nil {
			return false
		}
		c.Close()
		return true
	}
	if probe() {
		return nil
	}
	if _, e := exec.LookPath("aria2c"); e != nil {
		return fmt.Errorf("aria2c missing, install the aria2 package")
	}
	if _, e := os.Stat(Unit()); e == nil {
		if e = exec.Command("systemctl", "--user", "start", "haul.service").Run(); e != nil {
			return fmt.Errorf("cannot start haul.service, check journalctl --user -u haul")
		}
	} else {
		dir := core.Dir("STATE")
		if e := os.MkdirAll(dir, 0700); e != nil {
			return e
		}
		log, e := os.OpenFile(filepath.Join(dir, "daemon.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		defer log.Close()
		exe, e := os.Executable()
		if e != nil {
			return e
		}
		cmd := exec.Command(exe, "daemon")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.Stderr = log
		cmd.Dir = "/"
		if e = cmd.Start(); e != nil {
			return e
		}
		cmd.Process.Release()
	}
	for i := 0; i < 80; i++ {
		if probe() {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("daemon unavailable, check %s or journalctl --user -u haul", core.Dir("STATE"))
}
func Unit() string {
	return filepath.Join(filepath.Dir(core.Dir("CONFIG")), "systemd/user/haul.service")
}
func Call(r core.Request) (core.Response, error) {
	r.Version = core.Protocol
	var res core.Response
	c, e := net.DialTimeout("unix", core.Socket(), 2*time.Second)
	if e != nil {
		return res, e
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(20 * time.Second))
	if e = json.NewEncoder(c).Encode(r); e != nil {
		return res, e
	}
	if e = json.NewDecoder(c).Decode(&res); e != nil {
		return res, e
	}
	if res.Error != "" {
		return res, fmt.Errorf("%s", res.Error)
	}
	return res, nil
}

type Stream struct {
	conn    net.Conn
	decoder *json.Decoder
}

func (s *Stream) Close() {
	if s.conn != nil {
		s.conn.Close()
		s.conn = nil
	}
}
func (s *Stream) Next() (core.Response, error) {
	var r core.Response
	if s.conn == nil {
		c, e := net.DialTimeout("unix", core.Socket(), time.Second)
		if e != nil {
			return r, e
		}
		if e = json.NewEncoder(c).Encode(core.Request{Version: core.Protocol, Op: "watch"}); e != nil {
			c.Close()
			return r, e
		}
		s.conn = c
		s.decoder = json.NewDecoder(c)
	}
	s.conn.SetReadDeadline(time.Now().Add(20 * time.Second))
	if e := s.decoder.Decode(&r); e != nil {
		s.Close()
		return r, e
	}
	return r, nil
}
func Apply(q *core.Queue, r core.Response) {
	if r.Queue != nil {
		*q = *r.Queue
		return
	}
	if len(r.Changes) == 0 {
		return
	}
	delta := map[string]*core.Job{}
	for _, j := range r.Changes {
		delta[j.ID] = j
	}
	for i, j := range q.Jobs {
		if v := delta[j.ID]; v != nil {
			q.Jobs[i] = v
		}
	}
}
