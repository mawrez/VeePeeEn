package core

// Clean Cloudflare IP scanner. Many free configs are VLESS/VMess/Trojan over WebSocket, gRPC or
// HTTPUpgrade behind Cloudflare's CDN. Any Cloudflare edge IP can carry them (the SNI / Host header
// picks the site), but from a filtered network only some edge IPs are reachable or fast. The scanner
// finds the best edge IPs from *this* network; the tester then swaps them in for CDN-fronted configs.

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"math/rand/v2"
	"net"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// cloudflareV4 is https://www.cloudflare.com/ips-v4 .
var cloudflareV4 = []string{
	"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18",
	"108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17",
	"162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
}

var cloudflareV6 = []string{
	"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32",
	"2a06:98c0::/29", "2c0f:f248::/32",
}

var cfPrefixes = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range append(append([]string{}, cloudflareV4...), cloudflareV6...) {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// IsCloudflareIP reports whether ip belongs to Cloudflare.
func IsCloudflareIP(ip string) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, p := range cfPrefixes {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// CleanIP is one scanned edge IP.
type CleanIP struct {
	IP     string `json:"ip"`
	Ms     int    `json:"ms"`     // warm request time (second request on the same TLS connection)
	ColdMs int    `json:"coldMs"` // TCP + TLS + first request
	Colo   string `json:"colo"`   // Cloudflare data center (e.g. FRA)
}

// CleanIPState is persisted in the data dir.
type CleanIPState struct {
	ScannedAt int64     `json:"scannedAt"`
	Tested    int       `json:"tested"`
	IPs       []CleanIP `json:"ips"` // best first
}

// CleanIPFile is the data-dir file holding the last scan.
const CleanIPFile = "cleanips.json"

// CleanScanProgress is streamed while scanning.
type CleanScanProgress struct {
	Running bool      `json:"running"`
	Done    int       `json:"done"`
	Total   int       `json:"total"`
	OK      int       `json:"ok"`
	Bytes   int64     `json:"bytes"`
	Best    []CleanIP `json:"best,omitempty"`
	Error   string    `json:"error,omitempty"`
}

// CleanProbeBytes is the rough data cost of one reachable probe (TCP + TLS handshake + 2 tiny requests).
const CleanProbeBytes = 7 * 1024

// sampleCloudflareIPs picks n random IPv4 addresses, at most one per /24, weighted by range size.
func sampleCloudflareIPs(n int) []string {
	type blk struct {
		base   netip.Addr
		blocks int // number of /24s
	}
	var bl []blk
	total := 0
	for _, s := range cloudflareV4 {
		p := netip.MustParsePrefix(s)
		b := 1 << (24 - p.Bits())
		bl = append(bl, blk{p.Addr(), b})
		total += b
	}
	seen := map[string]bool{}
	var out []string
	for tries := 0; len(out) < n && tries < n*20; tries++ {
		k := rand.IntN(total)
		var b blk
		for _, x := range bl {
			if k < x.blocks {
				b = x
				break
			}
			k -= x.blocks
		}
		a := b.base.As4()
		v := uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[2])<<8
		v += uint32(k) << 8
		key := fmt.Sprintf("%d", v>>8)
		if seen[key] {
			continue
		}
		seen[key] = true
		v += uint32(1 + rand.IntN(254))
		out = append(out, fmt.Sprintf("%d.%d.%d.%d", v>>24, (v>>16)&255, (v>>8)&255, v&255))
	}
	return out
}

// ScanCleanIPs probes `sample` random Cloudflare edge IPs (plus any extra ones) directly from this
// network and returns the working ones, fastest first. Never goes through the VPN.
func ScanCleanIPs(ctx context.Context, sample int, extra []string, concurrency int, progress func(CleanScanProgress)) []CleanIP {
	if sample < 0 {
		sample = 0
	}
	if concurrency <= 0 {
		concurrency = 32
	}
	ips := append(append([]string{}, extra...), sampleCloudflareIPs(sample)...)
	var done, ok int64
	var bytes atomic.Int64
	var mu sync.Mutex
	var found []CleanIP
	emit := func() {
		if progress == nil {
			return
		}
		mu.Lock()
		best := append([]CleanIP{}, found...)
		mu.Unlock()
		sort.Slice(best, func(i, j int) bool { return best[i].Ms < best[j].Ms })
		if len(best) > 5 {
			best = best[:5]
		}
		progress(CleanScanProgress{Running: true, Done: int(atomic.LoadInt64(&done)), Total: len(ips), OK: int(atomic.LoadInt64(&ok)), Bytes: bytes.Load(), Best: best})
	}
	emit()
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	last := time.Now()
	var lastMu sync.Mutex
	for _, ip := range ips {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(ip string) {
			defer func() {
				<-sem
				wg.Done()
				atomic.AddInt64(&done, 1)
				lastMu.Lock()
				if time.Since(last) > 250*time.Millisecond {
					last = time.Now()
					lastMu.Unlock()
					emit()
					return
				}
				lastMu.Unlock()
			}()
			r, used, err := probeCloudflare(ctx, ip)
			bytes.Add(used)
			if err == nil {
				atomic.AddInt64(&ok, 1)
				mu.Lock()
				found = append(found, r)
				mu.Unlock()
			}
		}(ip)
	}
	wg.Wait()
	sort.Slice(found, func(i, j int) bool { return found[i].Ms < found[j].Ms })
	if progress != nil {
		best := found
		if len(best) > 5 {
			best = best[:5]
		}
		progress(CleanScanProgress{Running: false, Done: int(done), Total: len(ips), OK: int(ok), Bytes: bytes.Load(), Best: best})
	}
	if len(found) > 30 {
		found = found[:30]
	}
	return found
}

// probeCloudflare: TCP 443 + TLS (SNI speed.cloudflare.com) + 2x GET /cdn-cgi/trace on one connection.
func probeCloudflare(ctx context.Context, ip string) (CleanIP, int64, error) {
	const host = "speed.cloudflare.com"
	r := CleanIP{IP: ip}
	st := time.Now()
	d := net.Dialer{Timeout: 1800 * time.Millisecond}
	raw, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip, "443"))
	if err != nil {
		return r, 240, err
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(4 * time.Second))
	c := tls.Client(raw, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}})
	if err := c.HandshakeContext(ctx); err != nil {
		return r, 1500, err
	}
	br := bufio.NewReader(c)
	get := func() (string, error) {
		if _, err := c.Write([]byte("GET /cdn-cgi/trace HTTP/1.1\r\nHost: " + host + "\r\nUser-Agent: VeePeeEn\r\n\r\n")); err != nil {
			return "", err
		}
		status, err := br.ReadString('\n')
		if err != nil {
			return "", err
		}
		if !strings.Contains(status, " 200") {
			return "", fmt.Errorf("status %s", strings.TrimSpace(status))
		}
		clen := 0
		for {
			l, err := br.ReadString('\n')
			if err != nil {
				return "", err
			}
			l = strings.TrimSpace(l)
			if l == "" {
				break
			}
			if k, v, ok := strings.Cut(l, ":"); ok && strings.EqualFold(k, "content-length") {
				fmt.Sscanf(strings.TrimSpace(v), "%d", &clen)
			}
		}
		if clen <= 0 || clen > 4096 {
			return "", fmt.Errorf("unexpected body")
		}
		b := make([]byte, clen)
		if _, err := ioReadFull(br, b); err != nil {
			return "", err
		}
		return string(b), nil
	}
	body, err := get()
	if err != nil {
		return r, 5000, err
	}
	r.ColdMs = int(time.Since(st).Milliseconds())
	t2 := time.Now()
	if _, err := get(); err != nil {
		return r, 6000, err
	}
	r.Ms = int(time.Since(t2).Milliseconds())
	if r.Ms <= 0 {
		r.Ms = 1
	}
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(l, "colo=") {
			r.Colo = strings.TrimPrefix(l, "colo=")
		}
	}
	return r, CleanProbeBytes, nil
}

func ioReadFull(r *bufio.Reader, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		m, err := r.Read(b[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// ParseIPList reads IPs from free text (comma, space or newline separated); invalid entries are skipped.
func ParseIPList(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == '\t' || r == ';' }) {
		f = strings.TrimSpace(f)
		if p := net.ParseIP(f); p != nil && !seen[p.String()] {
			seen[p.String()] = true
			out = append(out, p.String())
		}
	}
	return out
}

// cdnTransport returns the transport type when the outbound can ride a CDN (ws, httpupgrade, grpc).
func cdnTransport(ob map[string]any) string {
	tr, _ := ob["transport"].(map[string]any)
	if tr == nil {
		return ""
	}
	t, _ := tr["type"].(string)
	switch t {
	case "ws", "httpupgrade", "grpc":
		return t
	}
	return ""
}

// frontHost is the site name a CDN config is for (SNI, Host header, or the server domain).
func frontHost(n *Node) string {
	ob := n.Outbound
	if tlsm, _ := ob["tls"].(map[string]any); tlsm != nil {
		if sn, _ := tlsm["server_name"].(string); sn != "" {
			return sn
		}
	}
	if tr, _ := ob["transport"].(map[string]any); tr != nil {
		if h, _ := tr["headers"].(map[string]any); h != nil {
			if v, _ := h["Host"].(string); v != "" {
				return v
			}
		}
		switch v := tr["host"].(type) {
		case string:
			if v != "" {
				return v
			}
		case []string:
			if len(v) > 0 {
				return v[0]
			}
		case []any:
			if len(v) > 0 {
				if s, _ := v[0].(string); s != "" {
					return s
				}
			}
		}
		if sn, _ := tr["service_name"].(string); sn != "" && net.ParseIP(n.Server) == nil {
			return n.Server
		}
	}
	if net.ParseIP(n.Server) == nil {
		return n.Server
	}
	return ""
}

// PrepareCleanIPs first restores every node that an earlier run rewrote, then (if ips is non-empty)
// points Cloudflare-fronted CDN configs at the given edge IPs, round-robin. Returns how many nodes
// now use a clean IP. Only resolves domains of CDN-capable configs.
func PrepareCleanIPs(ctx context.Context, nodes []*Node, ips []string, logf func(string, ...any)) int {
	for _, n := range nodes {
		if n.OrigServer != "" {
			ob := cloneMap(n.Outbound)
			ob["server"] = n.OrigServer
			n.Outbound, n.Server, n.OrigServer = ob, n.OrigServer, ""
		}
	}
	if len(ips) == 0 {
		return 0
	}
	// which servers are on Cloudflare?
	cands := map[string][]*Node{}
	for _, n := range nodes {
		if n.UDP || cdnTransport(n.Outbound) == "" || frontHost(n) == "" {
			continue
		}
		cands[strings.ToLower(n.Server)] = append(cands[strings.ToLower(n.Server)], n)
	}
	onCF := map[string]bool{}
	var mu sync.Mutex
	sem := make(chan struct{}, 64)
	var wg sync.WaitGroup
	for h := range cands {
		if ip := net.ParseIP(h); ip != nil {
			onCF[h] = IsCloudflareIP(h)
			continue
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(h string) {
			defer func() { <-sem; wg.Done() }()
			c, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			addrs, err := net.DefaultResolver.LookupIPAddr(c, h)
			if err != nil || len(addrs) == 0 {
				return
			}
			cf := IsCloudflareIP(addrs[0].IP.String())
			mu.Lock()
			onCF[h] = cf
			mu.Unlock()
		}(h)
	}
	wg.Wait()
	used := 0
	for h, ns := range cands {
		if !onCF[h] {
			continue
		}
		for _, n := range ns {
			ip := ips[used%len(ips)]
			fh := frontHost(n)
			ob := cloneMap(n.Outbound)
			ob["server"] = ip
			if tlsm, _ := ob["tls"].(map[string]any); tlsm != nil {
				t2 := cloneMap(tlsm)
				if sn, _ := t2["server_name"].(string); sn == "" {
					t2["server_name"] = fh
				}
				ob["tls"] = t2
			}
			if tr, _ := ob["transport"].(map[string]any); tr != nil {
				t2 := cloneMap(tr)
				switch t2["type"] {
				case "ws":
					h, _ := t2["headers"].(map[string]any)
					h = cloneMap(h)
					if v, _ := h["Host"].(string); v == "" {
						h["Host"] = fh
					}
					t2["headers"] = h
				case "httpupgrade":
					if v, _ := t2["host"].(string); v == "" {
						t2["host"] = fh
					}
				}
				ob["transport"] = t2
			}
			n.OrigServer, n.Server, n.Outbound = n.Server, ip, ob
			used++
		}
	}
	if logf != nil {
		logf("Clean IPs: %d Cloudflare-fronted configs now use %d clean edge IP(s)", used, len(ips))
	}
	return used
}

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	return out
}
