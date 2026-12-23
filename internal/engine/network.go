package engine

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"haul/internal/core"
)

// Attach configured values after redirect processing so net/http never
// propagates them to another host (including a subdomain).
type scopedTransport struct {
	*http.Transport
	origin  string
	headers http.Header
}

func (t scopedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if strings.EqualFold(req.URL.Scheme+"://"+req.URL.Host, t.origin) {
		req = req.Clone(req.Context())
		for k, v := range t.headers {
			req.Header[k] = v
		}
	}
	return t.Transport.RoundTrip(req)
}

func networkClient(n core.Network) (*http.Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.DisableCompression = true
	tr.DialContext = (&net.Dialer{Timeout: n.ConnectTimeout, KeepAlive: 30 * time.Second}).DialContext
	tr.ResponseHeaderTimeout = n.Timeout
	if n.ProxyEnv != "" {
		proxy, err := url.Parse(os.Getenv(n.ProxyEnv))
		if err != nil || proxy.Hostname() == "" || (proxy.Scheme != "http" && proxy.Scheme != "https" && proxy.Scheme != "socks5" && proxy.Scheme != "socks5h") {
			return nil, errors.New("missing or invalid proxy environment variable")
		}
		tr.Proxy = http.ProxyURL(proxy)
	}
	h := make(http.Header)
	if len(n.Headers) > 0 {
		u, err := url.Parse(n.Origin)
		if err != nil || u.Hostname() == "" || u.User != nil || n.Origin != u.Scheme+"://"+u.Host || (u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) {
			return nil, errors.New("network.origin must be an exact HTTPS origin")
		}
		for k, name := range n.Headers {
			value := os.Getenv(name)
			if value == "" || strings.ContainsAny(value, "\r\n") || k == "" || strings.Trim(k, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-") != "" {
				return nil, errors.New("invalid header name or missing environment variable")
			}
			switch http.CanonicalHeaderKey(k) {
			case "Host", "Range", "Content-Length", "Transfer-Encoding", "Connection", "Proxy-Authorization", "If-Match", "If-Unmodified-Since", "Accept-Encoding":
				return nil, errors.New("reserved network header")
			}
			h.Set(k, value)
		}
	}
	return &http.Client{Transport: scopedTransport{tr, n.Origin, h}, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		r.Header.Del("Referer")
		if len(via) >= 8 || r.URL.User != nil || via[len(via)-1].URL.Scheme == "https" && r.URL.Scheme != "https" {
			return errors.New("unsafe redirect")
		}
		return nil
	}}, nil
}

// A private capability URL lets aria2 keep handling splitting, checkpoints
// and checksums while Go enforces the same header and proxy policy as probes.
// Routes can only address a specific, previously enqueued source.
type relay struct {
	server *http.Server
	client *http.Client
	mu     sync.RWMutex
	routes map[string]route
}
type route struct{ gid, raw string }

func newRelay(n core.Network) (*relay, error) {
	c, err := networkClient(n)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	r := &relay{client: c, routes: make(map[string]route)}
	r.server = &http.Server{Addr: ln.Addr().String(), Handler: r, ReadHeaderTimeout: 5 * time.Second}
	go r.server.Serve(ln)
	return r, nil
}
func (r *relay) add(gid, raw string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	path := "/" + core.ID() + core.ID()
	r.routes[path] = route{gid, raw}
	return "http://" + r.server.Addr + path
}
func (r *relay) forget(gid string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, v := range r.routes {
		if v.gid == gid {
			delete(r.routes, k)
		}
	}
}
func (r *relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.RLock()
	v, ok := r.routes[req.URL.Path]
	r.mu.RUnlock()
	if !ok || (req.Method != "GET" && req.Method != "HEAD") {
		http.NotFound(w, req)
		return
	}
	up, err := http.NewRequestWithContext(req.Context(), req.Method, v.raw, nil)
	if err != nil {
		w.WriteHeader(400)
		return
	}
	for _, k := range []string{"Range", "If-Match", "If-Unmodified-Since", "User-Agent"} {
		if val := req.Header.Get(k); val != "" {
			up.Header.Set(k, val)
		}
	}
	up.Header.Set("Accept-Encoding", "identity")
	resp, err := r.client.Do(up)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	defer resp.Body.Close()
	for _, k := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "Content-Type", "ETag", "Last-Modified", "Retry-After"} {
		if val := resp.Header.Get(k); val != "" {
			w.Header().Set(k, val)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		panic(http.ErrAbortHandler)
	}
}
