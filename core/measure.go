package core

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// ---------------- data meter ----------------

// Meter counts the bytes our own clients move through the local sing-box proxies.
// Payload is exact (counted on the sockets to sing-box); tunnel overhead (proxy-protocol
// and TLS handshakes to the remote server, which never touch our sockets) is estimated
// per tunnel that actually carried data.
type Meter struct {
	// atomic.Int64 is always 64-bit aligned, also on 32-bit ARM (armeabi-v7a),
	// where atomic ops on a plain misaligned int64 field panic.
	up, down atomic.Int64 // payload bytes, exact
	est      atomic.Int64 // estimated overhead bytes (handshakes, TCP probes)
	tunnels  atomic.Int64 // tunnels that carried a response
}

// AddEstimate adds estimated bytes (e.g. TCP SYN/ACK of stage 1).
func (m *Meter) AddEstimate(n int64) {
	if m != nil {
		m.est.Add(n)
	}
}

// AddPayload adds exact bytes moved outside the proxied clients (e.g. subscription downloads).
func (m *Meter) AddPayload(n int64) {
	if m != nil {
		m.down.Add(n)
	}
}

// Payload returns exact up+down bytes.
func (m *Meter) Payload() int64 {
	if m == nil {
		return 0
	}
	return m.up.Load() + m.down.Load()
}

// Total returns payload + estimated overhead.
func (m *Meter) Total() int64 {
	if m == nil {
		return 0
	}
	return m.Payload() + m.est.Load()
}

// Tunnels returns how many proxied connections carried data.
func (m *Meter) Tunnels() int64 {
	if m == nil {
		return 0
	}
	return m.tunnels.Load()
}

type countConn struct {
	net.Conn
	m        *Meter
	overhead int64
	read     atomic.Int64
	charged  atomic.Int32
}

func (c *countConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.m.down.Add(int64(n))
		// SOCKS reply is 10 bytes; anything beyond means the remote tunnel really worked
		if c.read.Add(int64(n)) > 64 && c.charged.CompareAndSwap(0, 1) {
			c.m.est.Add(c.overhead)
			c.m.tunnels.Add(1)
		}
	}
	return n, err
}

func (c *countConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	if n > 0 {
		c.m.up.Add(int64(n))
	}
	return n, err
}

// tunnelOverhead estimates the bytes a proxy handshake costs on the wire for one outbound.
func tunnelOverhead(ob map[string]any) int64 {
	if ob == nil {
		return 3000
	}
	switch ob["type"] {
	case "hysteria2", "tuic":
		return 6000 // QUIC + TLS handshake
	}
	if tls, ok := ob["tls"].(map[string]any); ok && tls["enabled"] == true {
		return 5000 // TLS / REALITY handshake (certificates dominate)
	}
	return 1000
}

// proxyClient is an HTTP client that talks to a local sing-box mixed inbound over SOCKS5
// (the hostname goes to the proxy, so no local DNS lookup happens for the target),
// with keep-alive so follow-up requests reuse the same tunnel.
func proxyClient(m *Meter, port int, overhead int64, timeout time.Duration) *http.Client {
	pu, _ := url.Parse(fmt.Sprintf("socks5://127.0.0.1:%d", port))
	d := &net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{
		Proxy: http.ProxyURL(pu),
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := d.DialContext(ctx, network, addr)
			if err != nil || m == nil {
				return c, err
			}
			return &countConn{Conn: c, m: m, overhead: overhead}, nil
		},
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     30 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		DisableCompression:  true,
	}
	return &http.Client{Transport: tr, Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func closeClient(c *http.Client) {
	if tr, ok := c.Transport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
}

// ---------------- latency probe ----------------

// Probe is one server's latency measurement.
type Probe struct {
	Cold   int   // first request: proxy handshake + TLS + HTTP (ms)
	Warm   []int // follow-up requests on the same tunnel (ms)
	Reused int   // how many warm requests really reused the connection
	Best   int   // min of reused warm requests (or of all warm if none reused)
}

func timedGet(ctx context.Context, c *http.Client, u string, timeout time.Duration) (ms int, reused bool, err error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	trace := &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) { reused = i.Reused }}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(cctx, trace), "GET", u, nil)
	if err != nil {
		return 0, false, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	st := time.Now()
	resp, err := c.Do(req)
	if err != nil {
		return 0, reused, err
	}
	el := time.Since(st)
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		return 0, reused, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	ms = int(el.Milliseconds())
	if ms < 1 {
		ms = 1
	}
	return ms, reused, nil
}

// ProbeLatency: request 1 is cold (includes the whole handshake), then warmN requests on the
// same keep-alive tunnel. Best = min of the warm ones (what v2rayN-style "real delay" shows).
func ProbeLatency(ctx context.Context, c *http.Client, testURL string, warmN int, timeout time.Duration) (Probe, error) {
	var p Probe
	cold, _, err := timedGet(ctx, c, testURL, timeout)
	if err != nil {
		return p, err
	}
	p.Cold = cold
	var reusedMs []int
	for i := 0; i < warmN; i++ {
		ms, reused, err := timedGet(ctx, c, testURL, timeout)
		if err != nil {
			return p, fmt.Errorf("warm request: %w", err)
		}
		p.Warm = append(p.Warm, ms)
		if reused {
			p.Reused++
			reusedMs = append(reusedMs, ms)
		}
	}
	src := reusedMs
	if len(src) == 0 {
		src = p.Warm
	}
	if len(src) == 0 {
		p.Best = p.Cold
		return p, nil
	}
	s := append([]int{}, src...)
	sort.Ints(s)
	p.Best = s[0]
	return p, nil
}

// ---------------- speed sample ----------------

func speedSample(ctx context.Context, c *http.Client, bytes int, limit time.Duration) (float64, error) {
	cctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	req, _ := http.NewRequestWithContext(cctx, "GET", fmt.Sprintf("https://speed.cloudflare.com/__down?bytes=%d", bytes), nil)
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	buf := make([]byte, 32<<10)
	var n int64
	var first time.Time
	for {
		k, err := resp.Body.Read(buf)
		if k > 0 {
			if first.IsZero() {
				first = time.Now()
			}
			n += int64(k)
		}
		if err != nil {
			if err == io.EOF || cctx.Err() != nil {
				break
			}
			if n == 0 {
				return 0, err
			}
			break
		}
	}
	if first.IsZero() || n < 32<<10 {
		return 0, fmt.Errorf("too little data (%d bytes)", n)
	}
	sec := time.Since(first).Seconds()
	if sec < 0.05 {
		sec = 0.05
	}
	return float64(n) / 1024 / sec, nil
}

// SpeedOverheadEstimate is the extra data (handshakes, headers) one speed sample costs beyond its body.
const SpeedOverheadEstimate = 20 * 1024

// SpeedProgress is streamed while on-demand speed tests run.
type SpeedProgress struct {
	Running bool   `json:"running"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	OK      int    `json:"ok"`
	Bytes   int64  `json:"bytes"`
	Current string `json:"current,omitempty"`
}

// SpeedBatch runs on-demand speed samples (SpeedBytes each) for rs, two at a time, in one sidecar.
// onEach is called after each server (r updated in place). Cancel ctx to stop.
func SpeedBatch(ctx context.Context, sb Engine, rs []*Result, s Settings, m *Meter, onEach func(r *Result, p SpeedProgress)) error {
	s.Normalize()
	if len(rs) == 0 {
		return nil
	}
	ports, err := FreePorts(len(rs) + 1)
	if err != nil {
		return err
	}
	apiPort := ports[len(rs)]
	secret := randHex(8)
	obs := make([]map[string]any, len(rs))
	for i, r := range rs {
		obs[i] = CloneOutbound(&r.Node, "d"+fmt.Sprint(i))
	}
	p, err := sb.Start(MultiInboundConfig(obs, ports[:len(rs)], apiPort, secret, s.TunnelDNS), apiPort, secret, nil)
	if err != nil {
		return err
	}
	defer p.Stop()
	if err := p.WaitReady(ctx, 15*time.Second); err != nil {
		return err
	}
	limit := time.Duration(s.SpeedTimeoutSec) * time.Second
	var mu sync.Mutex
	prog := SpeedProgress{Running: true, Total: len(rs)}
	sem := make(chan struct{}, 2) // low parallelism: samples must not fight for bandwidth
	var wg sync.WaitGroup
	for i, r := range rs {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(i int, r *Result) {
			defer func() { <-sem; wg.Done() }()
			c := proxyClient(m, ports[i], tunnelOverhead(obs[i]), limit+4*time.Second)
			defer closeClient(c)
			kbps, err := speedSample(ctx, c, s.SpeedBytes, limit)
			if ctx.Err() != nil {
				return // cancelled mid-sample: leave the server untested
			}
			mu.Lock()
			r.SpeedTested, r.SpeedKBps, r.SpeedErr = true, kbps, ""
			if err != nil {
				r.SpeedErr = shortErr(err)
			} else {
				prog.OK++
			}
			prog.Done++
			prog.Bytes = m.Total()
			prog.Current = r.Name
			pp := prog
			mu.Unlock()
			if onEach != nil {
				onEach(r, pp)
			}
		}(i, r)
	}
	wg.Wait()
	return ctx.Err()
}
