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
	// Host is the site name the probes use (SNI + Host header). Fail* count where IPs failed:
	// no TCP connection, TLS refused/reset (usually SNI filtering), or no HTTP answer.
	Host     string `json:"host,omitempty"`
	FailTCP  int    `json:"failTcp"`
	FailTLS  int    `json:"failTls"`
	FailHTTP int    `json:"failHttp"`
}

// DefaultProbeHost is used when none of the user's configs give a Cloudflare-fronted site name.
const DefaultProbeHost = "speed.cloudflare.com"

// CDNFrontHosts returns the site names (SNI / Host) of the user's TLS CDN configs, most common
// first. Those names already pass the user's network, so they make better probe names than a
// fixed one that may be filtered (speed.cloudflare.com is in Iran).
func CDNFrontHosts(nodes []*Node, max int) []string {
	cnt := map[string]int{}
	for _, n := range nodes {
		if n == nil || n.UDP || cdnTransport(n.Outbound) == "" {
			continue
		}
		tlsm, _ := n.Outbound["tls"].(map[string]any)
		if tlsm == nil {
			continue
		}
		if en, ok := tlsm["enabled"].(bool); ok && !en {
			continue
		}
		h := strings.ToLower(strings.TrimSpace(frontHost(n)))
		if h == "" || net.ParseIP(h) != nil || !strings.Contains(h, ".") {
			continue
		}
		cnt[h]++
	}
	out := make([]string, 0, len(cnt))
	for h := range cnt {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool {
		if cnt[out[i]] != cnt[out[j]] {
			return cnt[out[i]] > cnt[out[j]]
		}
		return out[i] < out[j]
	})
	if max > 0 && len(out) > max {
		out = out[:max]
	}
	return out
}

// probe failure stages
const (
	failTCP = iota + 1
	failTLS
	failHTTP
)

type probeErr struct {
	stage int
	err   error
}

func (e *probeErr) Error() string { return e.err.Error() }

func stageOf(err error) int {
	if pe, ok := err.(*probeErr); ok {
		return pe.stage
	}
	return failHTTP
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
//
// hosts are candidate probe names (see CDNFrontHosts); the first one that works on a few IPs is
// used for the whole scan, falling back to DefaultProbeHost.
func ScanCleanIPs(ctx context.Context, sample int, extra []string, hosts []string, concurrency int, progress func(CleanScanProgress)) []CleanIP {
	if sample < 0 {
		sample = 0
	}
	if concurrency <= 0 {
		concurrency = 32
	}
	ips := append(append([]string{}, extra...), sampleCloudflareIPs(sample)...)
	host, calib := pickProbeHost(ctx, hosts, concurrency)
	var done, ok int64
	var fTCP, fTLS, fHTTP atomic.Int64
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
		progress(CleanScanProgress{Running: true, Done: int(atomic.LoadInt64(&done)), Total: len(ips), OK: int(atomic.LoadInt64(&ok)), Bytes: bytes.Load(), Best: best,
			Host: host, FailTCP: int(fTCP.Load()), FailTLS: int(fTLS.Load()), FailHTTP: int(fHTTP.Load())})
	}
	bytes.Add(calib)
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
			r, used, err := probeCloudflare(ctx, ip, host)
			bytes.Add(used)
			if err != nil && ctx.Err() == nil {
				switch stageOf(err) {
				case failTCP:
					fTCP.Add(1)
				case failTLS:
					fTLS.Add(1)
				default:
					fHTTP.Add(1)
				}
			}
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
		p := CleanScanProgress{Running: false, Done: int(done), Total: len(ips), OK: int(ok), Bytes: bytes.Load(), Best: best,
			Host: host, FailTCP: int(fTCP.Load()), FailTLS: int(fTLS.Load()), FailHTTP: int(fHTTP.Load())}
		if ok == 0 && ctx.Err() == nil {
			p.Error = ScanFailureHint(p)
		}
		progress(p)
	}
	if len(found) > 30 {
		found = found[:30]
	}
	return found
}

// ScanFailureHint explains a scan where nothing answered, from where the probes failed.
func ScanFailureHint(p CleanScanProgress) string {
	switch {
	case p.Total == 0:
		return "nothing to scan"
	case p.FailTCP*10 >= p.Total*8:
		return "Cloudflare IPs didn't accept connections from this network. Turn the VPN off and scan again, or try later."
	case p.FailTLS >= p.FailTCP && p.FailTLS >= p.FailHTTP:
		return fmt.Sprintf("Connections were cut during TLS for %s, which usually means that name is filtered. Add a Cloudflare CDN server (ws/grpc + TLS) and scan again so its own name is used.", p.Host)
	default:
		return "Cloudflare IPs connected but didn't answer. Try again later."
	}
}

// pickProbeHost tries each candidate name on a few IPs and returns the first that gets an answer
// (and the data used). With no candidates, or none working, it returns the first candidate or the default.
func pickProbeHost(ctx context.Context, hosts []string, concurrency int) (string, int64) {
	cands := append([]string{}, hosts...)
	if !containsStr(cands, DefaultProbeHost) {
		cands = append(cands, DefaultProbeHost)
	}
	if len(cands) == 1 {
		return cands[0], 0
	}
	var used int64
	for i, h := range cands {
		if i >= 4 || ctx.Err() != nil {
			break
		}
		sample := sampleCloudflareIPs(6)
		var wg sync.WaitGroup
		var okN atomic.Int64
		var mu sync.Mutex
		for _, ip := range sample {
			wg.Add(1)
			go func(ip string) {
				defer wg.Done()
				_, b, err := probeCloudflare(ctx, ip, h)
				mu.Lock()
				used += b
				mu.Unlock()
				if err == nil {
					okN.Add(1)
				}
			}(ip)
		}
		wg.Wait()
		if okN.Load() > 0 {
			return h, used
		}
	}
	return cands[0], used
}

func containsStr(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

// probeCloudflare: TCP 443 + TLS (SNI host) + 2x GET /cdn-cgi/trace on one connection. Any HTTP
// answer from the edge counts (a worker or a site may not return 200 for the trace path).
func probeCloudflare(ctx context.Context, ip, host string) (CleanIP, int64, error) {
	if host == "" {
		host = DefaultProbeHost
	}
	r := CleanIP{IP: ip}
	st := time.Now()
	d := net.Dialer{Timeout: 1800 * time.Millisecond}
	raw, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip, "443"))
	if err != nil {
		return r, 240, &probeErr{failTCP, err}
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(4 * time.Second))
	c := tls.Client(raw, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}})
	if err := c.HandshakeContext(ctx); err != nil {
		return r, 1500, &probeErr{failTLS, err}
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
		if !strings.HasPrefix(status, "HTTP/1.") {
			return "", fmt.Errorf("not HTTP: %q", strings.TrimSpace(status))
		}
		is200 := strings.Contains(status, " 200")
		clen, chunked := -1, false
		for {
			l, err := br.ReadString('\n')
			if err != nil {
				return "", err
			}
			l = strings.TrimSpace(l)
			if l == "" {
				break
			}
			if k, v, ok := strings.Cut(l, ":"); ok {
				switch {
				case strings.EqualFold(k, "content-length"):
					fmt.Sscanf(strings.TrimSpace(v), "%d", &clen)
				case strings.EqualFold(k, "transfer-encoding") && strings.Contains(strings.ToLower(v), "chunked"):
					chunked = true
				}
			}
		}
		if chunked || clen < 0 || clen > 64*1024 {
			// unusual answer: the edge replied, but the connection can't be reused for a 2nd request
			return "", errNoReuse
		}
		b := make([]byte, clen)
		if _, err := ioReadFull(br, b); err != nil {
			return "", err
		}
		if !is200 {
			return "", nil
		}
		return string(b), nil
	}
	body, err := get()
	if err == errNoReuse {
		r.ColdMs = int(time.Since(st).Milliseconds())
		r.Ms = r.ColdMs / 2
		if r.Ms <= 0 {
			r.Ms = 1
		}
		return r, CleanProbeBytes, nil
	}
	if err != nil {
		return r, 5000, &probeErr{failHTTP, err}
	}
	r.ColdMs = int(time.Since(st).Milliseconds())
	t2 := time.Now()
	if _, err := get(); err != nil && err != errNoReuse {
		return r, 6000, &probeErr{failHTTP, err}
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

var errNoReuse = fmt.Errorf("answer not reusable")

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

// ResultNodes copies the nodes of a result list.
func ResultNodes(rs []*Result) []*Node {
	out := make([]*Node, 0, len(rs))
	for _, r := range rs {
		if r == nil {
			continue
		}
		n := r.Node
		out = append(out, &n)
	}
	return out
}
