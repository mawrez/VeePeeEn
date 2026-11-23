package core

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Node is one parsed proxy server.
type Node struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Proto    string         `json:"proto"`
	Server   string         `json:"server"`
	Port     int            `json:"port"`
	Link     string         `json:"link"`
	UDP      bool           `json:"udp"` // QUIC/UDP based transport (hy2, tuic) - TCP pre-filter does not apply
	Outbound map[string]any `json:"outbound"`
	Sources  []string       `json:"sources,omitempty"` // subscription names this server came from
	// OrigServer is set when the clean-IP feature pointed this CDN config at a Cloudflare edge IP
	// (Server/Outbound then hold the edge IP; OrigServer the config's own address).
	OrigServer string `json:"origServer,omitempty"`
	Key        string `json:"-"`
}

// ParseStats counts what happened while parsing.
type ParseStats struct {
	Lines       int            `json:"lines"`
	Parsed      int            `json:"parsed"`
	Duplicates  int            `json:"duplicates"`
	Unsupported map[string]int `json:"unsupported"` // reason -> count
}

func (s *ParseStats) skip(reason string) {
	if s.Unsupported == nil {
		s.Unsupported = map[string]int{}
	}
	s.Unsupported[reason]++
}

// ErrUnsupported marks a link we deliberately skip.
type ErrUnsupported struct{ Reason string }

func (e ErrUnsupported) Error() string { return "unsupported: " + e.Reason }

func unsup(r string) error { return ErrUnsupported{r} }

// DecodeSubscription turns raw subscription content into individual link lines.
func DecodeSubscription(raw []byte) []string {
	text := strings.TrimSpace(strings.TrimPrefix(string(raw), "\ufeff"))
	if !strings.Contains(text, "://") {
		if dec, ok := tryB64(text); ok {
			text = dec
		}
	}
	var out []string
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		if !strings.Contains(line, "://") {
			// some subs base64 each line
			if dec, ok := tryB64(line); ok && strings.Contains(dec, "://") {
				for _, l := range strings.Split(dec, "\n") {
					if l = strings.TrimSpace(l); strings.Contains(l, "://") {
						out = append(out, l)
					}
				}
			}
			continue
		}
		out = append(out, line)
	}
	return out
}

func tryB64(s string) (string, bool) {
	s = strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, s)
	s = strings.TrimRight(s, "=")
	for _, enc := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return string(b), true
		}
	}
	return "", false
}

// ParseLinks parses + dedupes a list of links.
func ParseLinks(lines []string) ([]*Node, ParseStats) {
	nodes, st, _ := ParseSources([]SourceLinks{{Links: lines}})
	return nodes, st
}

// SourceLinks is one subscription's raw links.
type SourceLinks struct {
	Name  string
	Links []string
}

// SourceParse is per-subscription parse info.
type SourceParse struct {
	Name   string
	Links  int
	Parsed int             // unique servers parsed from this sub (a server shared with another sub counts for both)
	IDs    map[string]bool // node IDs from this sub
}

// ParseSources parses + dedupes links from several subscriptions, remembering every source of each server.
func ParseSources(srcs []SourceLinks) ([]*Node, ParseStats, []SourceParse) {
	st := ParseStats{Unsupported: map[string]int{}}
	byKey := map[string]*Node{}
	var nodes []*Node
	per := make([]SourceParse, len(srcs))
	for si, src := range srcs {
		per[si] = SourceParse{Name: src.Name, Links: len(src.Links), IDs: map[string]bool{}}
		for _, l := range src.Links {
			st.Lines++
			n, err := ParseLink(l)
			if err != nil {
				if u, ok := err.(ErrUnsupported); ok {
					st.skip(u.Reason)
				} else {
					st.skip("malformed")
				}
				continue
			}
			if ex, ok := byKey[n.Key]; ok {
				st.Duplicates++
				n = ex
			} else {
				byKey[n.Key] = n
				st.Parsed++
				nodes = append(nodes, n)
			}
			if src.Name != "" && !per[si].IDs[n.ID] {
				n.Sources = append(n.Sources, src.Name)
			}
			per[si].IDs[n.ID] = true
		}
		per[si].Parsed = len(per[si].IDs)
	}
	return nodes, st, per
}

// SubStat is one subscription's outcome in the last test run.
type SubStat struct {
	Links   int     `json:"links"`
	Parsed  int     `json:"parsed"`
	Alive   int     `json:"alive"`   // passed stage 1 (TCP)
	Working int     `json:"working"` // passed stage 2 (real test)
	Clean   int     `json:"clean"`
	Medium  int     `json:"medium"`
	Dirty   int     `json:"dirty"`
	Rate    float64 `json:"rate"` // working / parsed, %
	RunAt   int64   `json:"runAt"`
}

// ComputeSubStats builds per-subscription stats from a run.
func ComputeSubStats(per []SourceParse, alive map[string]bool, results []*Result, runAt int64) map[string]SubStat {
	byID := map[string]*Result{}
	for _, r := range results {
		byID[r.ID] = r
	}
	out := map[string]SubStat{}
	for _, p := range per {
		s := SubStat{Links: p.Links, Parsed: p.Parsed, RunAt: runAt}
		for id := range p.IDs {
			if alive[id] {
				s.Alive++
			}
			r := byID[id]
			if r == nil {
				continue
			}
			s.Working++
			switch r.CleanLabel {
			case "Clean":
				s.Clean++
			case "Medium":
				s.Medium++
			case "Dirty":
				s.Dirty++
			}
		}
		if s.Parsed > 0 {
			s.Rate = float64(int(float64(s.Working)*1000/float64(s.Parsed))) / 10
		}
		out[p.Name] = s
	}
	return out
}

// ParseLink parses a single share link into a sing-box outbound.
func ParseLink(link string) (n *Node, err error) {
	defer func() {
		if r := recover(); r != nil {
			n, err = nil, fmt.Errorf("panic: %v", r)
		}
	}()
	link = strings.TrimSpace(link)
	i := strings.Index(link, "://")
	if i <= 0 {
		return nil, fmt.Errorf("no scheme")
	}
	scheme := strings.ToLower(link[:i])
	link = normalizeLink(link)
	if scheme == "ss" && looksLikeMislabeledVLESS(link) {
		scheme = "vless"
		link = "vless" + link[2:]
	}
	switch scheme {
	case "vless":
		n, err = parseVLESSTrojan(link, "vless")
	case "trojan":
		n, err = parseVLESSTrojan(link, "trojan")
	case "vmess":
		n, err = parseVMess(link)
	case "ss":
		n, err = parseSS(link)
	case "hysteria2", "hy2":
		n, err = parseHy2(link)
	case "tuic":
		n, err = parseTUIC(link)
	case "socks", "socks5":
		n, err = parseSocks(link)
	default:
		return nil, unsup("scheme:" + scheme)
	}
	if err != nil {
		return nil, err
	}
	if n.Server == "" || n.Port <= 0 || n.Port > 65535 {
		return nil, fmt.Errorf("bad server/port")
	}
	if ip := net.ParseIP(n.Server); ip != nil && (ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate()) {
		return nil, unsup("private-address")
	}
	n.Link = link
	n.Outbound["server"] = n.Server
	n.Outbound["server_port"] = n.Port
	h := sha1.Sum([]byte(n.Key))
	n.ID = hex.EncodeToString(h[:8])
	n.Name = StripLeadingFlags(n.Name)
	if n.Name == "" {
		n.Name = fmt.Sprintf("%s %s:%d", n.Proto, n.Server, n.Port)
	}
	return n, nil
}

func isRegionalIndicator(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// StripLeadingFlags removes flag emoji (regional-indicator pairs, tag-sequence flags like the
// England flag, the white/rainbow/pirate flags) and the separators that follow them from the start of
// a server name. The UI prefixes its own flag for the real exit country, so a publisher's flag
// would otherwise show twice (and is often wrong).
func StripLeadingFlags(name string) string {
	rs := []rune(strings.TrimSpace(name))
	i := 0
	for i < len(rs) {
		switch {
		case isRegionalIndicator(rs[i]):
			i++
			if i < len(rs) && isRegionalIndicator(rs[i]) {
				i++
			}
		case rs[i] == 0x1F3F4 || rs[i] == 0x1F3F3: // black / white flag (incl. tag sequences)
			i++
			for i < len(rs) && ((rs[i] >= 0xE0020 && rs[i] <= 0xE007F) || rs[i] == 0xFE0F || rs[i] == 0x200D ||
				rs[i] == 0x1F308 || rs[i] == 0x2620 || rs[i] == 0x26A7) {
				i++
			}
		case rs[i] == 0xFE0F || rs[i] == 0x200D || rs[i] == ' ' || rs[i] == '\t' || rs[i] == '|' || rs[i] == '-' ||
			rs[i] == '_' || rs[i] == ':' || rs[i] == ',' || rs[i] == 0x00A0 || rs[i] == 0x2502 || rs[i] == 0x2022:
			if i == 0 {
				return strings.TrimSpace(name) // name does not start with a flag: leave it alone
			}
			i++
		default:
			return strings.TrimSpace(string(rs[i:]))
		}
	}
	return ""
}

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// normalizeLink fixes common publisher mistakes: HTML-escaped "&amp;" and a "%23"-encoded name separator.
func normalizeLink(link string) string {
	link = strings.ReplaceAll(link, "&amp;", "&")
	if !strings.Contains(link, "#") {
		if q := strings.Index(link, "?"); q >= 0 {
			if h := strings.Index(link[q:], "%23"); h >= 0 {
				link = link[:q+h] + "#" + link[q+h+3:]
			}
		}
	}
	return link
}

// looksLikeMislabeledVLESS detects "ss://<uuid>@host:port?security=reality&..." links that are really VLESS.
func looksLikeMislabeledVLESS(link string) bool {
	body := link[len("ss://"):]
	at := strings.Index(body, "@")
	if at <= 0 || !uuidRe.MatchString(body[:at]) {
		return false
	}
	q := body[at:]
	return strings.Contains(q, "security=") || strings.Contains(q, "encryption=") || strings.Contains(q, "type=")
}

func fragName(u *url.URL) string { return strings.TrimSpace(u.Fragment) }

// parseURL splits the #name off first, so broken %-escapes in names never break parsing.
func parseURL(link string) (*url.URL, error) {
	name := ""
	if i := strings.Index(link, "#"); i >= 0 {
		raw := link[i+1:]
		if dec, err := url.PathUnescape(raw); err == nil {
			name = dec
		} else {
			name = raw
		}
		link = link[:i]
	}
	u, err := url.Parse(link)
	if err != nil {
		return nil, err
	}
	u.Fragment = name
	return u, nil
}

func hostPort(u *url.URL) (string, int, error) {
	host := u.Hostname()
	p, err := strconv.Atoi(u.Port())
	if err != nil {
		return "", 0, fmt.Errorf("bad port")
	}
	return host, p, nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func truthy(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "1" || s == "true" || s == "yes"
}

var validFP = map[string]bool{"chrome": true, "firefox": true, "edge": true, "safari": true, "360": true, "qq": true, "ios": true, "android": true, "random": true, "randomized": true}

func normFP(fp string) string {
	fp = strings.ToLower(strings.TrimSpace(fp))
	if validFP[fp] {
		return fp
	}
	return "chrome"
}

// buildTLS creates the sing-box tls object. security: "tls" / "reality" / "" (none).
func buildTLS(security, sni, fp, alpn string, insecure bool, pbk, sid string) (map[string]any, error) {
	security = strings.ToLower(security)
	switch security {
	case "", "none":
		return nil, nil
	case "tls", "xtls":
		t := map[string]any{"enabled": true}
		if sni != "" {
			t["server_name"] = sni
		}
		if insecure {
			t["insecure"] = true
		}
		if a := splitList(alpn); len(a) > 0 {
			t["alpn"] = a
		}
		if fp != "" && strings.ToLower(fp) != "none" {
			t["utls"] = map[string]any{"enabled": true, "fingerprint": normFP(fp)}
		}
		return t, nil
	case "reality":
		if pbk == "" {
			return nil, fmt.Errorf("reality without pbk")
		}
		// public key must be 32 bytes base64url
		if b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(pbk, "=")); err != nil || len(b) != 32 {
			return nil, fmt.Errorf("bad reality pbk")
		}
		if len(sid) > 16 || (sid != "" && !isHex(sid)) {
			return nil, fmt.Errorf("bad reality sid")
		}
		t := map[string]any{
			"enabled": true,
			"utls":    map[string]any{"enabled": true, "fingerprint": normFP(fp)},
			"reality": map[string]any{"enabled": true, "public_key": pbk, "short_id": sid},
		}
		if sni != "" {
			t["server_name"] = sni
		}
		return t, nil
	}
	return nil, unsup("security:" + security)
}

func isHex(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil
}

// buildTransport maps v2ray transport params to sing-box transport.
func buildTransport(netType, path, host, serviceName, headerType, mode string) (map[string]any, error) {
	netType = strings.ToLower(netType)
	switch netType {
	case "", "tcp", "raw":
		if strings.ToLower(headerType) == "http" {
			t := map[string]any{"type": "http", "method": "GET"}
			if host != "" {
				t["host"] = splitList(host)
			}
			if path != "" {
				t["path"] = strings.Split(path, ",")[0]
			}
			return t, nil
		}
		return nil, nil
	case "ws", "websocket":
		t := map[string]any{"type": "ws"}
		p := path
		if p == "" {
			p = "/"
		}
		// early data: /path?ed=2048
		if pu, err := url.Parse(p); err == nil {
			if ed := pu.Query().Get("ed"); ed != "" {
				if v, err := strconv.Atoi(ed); err == nil && v > 0 {
					t["max_early_data"] = v
					t["early_data_header_name"] = "Sec-WebSocket-Protocol"
					q := pu.Query()
					q.Del("ed")
					pu.RawQuery = q.Encode()
					p = pu.String()
				}
			}
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		t["path"] = p
		if host != "" {
			t["headers"] = map[string]any{"Host": host}
		}
		return t, nil
	case "grpc", "gun":
		t := map[string]any{"type": "grpc"}
		if serviceName != "" {
			t["service_name"] = serviceName
		}
		return t, nil
	case "httpupgrade":
		t := map[string]any{"type": "httpupgrade"}
		if path != "" {
			t["path"] = path
		}
		if host != "" {
			t["host"] = host
		}
		return t, nil
	case "h2", "http":
		t := map[string]any{"type": "http"}
		if host != "" {
			t["host"] = splitList(host)
		}
		if path != "" {
			t["path"] = path
		}
		return t, nil
	case "quic":
		return map[string]any{"type": "quic"}, nil
	case "xhttp", "splithttp":
		return nil, unsup("transport:xhttp")
	}
	return nil, unsup("transport:" + netType)
}

func parseVLESSTrojan(link, proto string) (*Node, error) {
	u, err := parseURL(link)
	if err != nil {
		return nil, err
	}
	host, port, err := hostPort(u)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	cred := u.User.Username()
	if p, ok := u.User.Password(); ok && proto == "trojan" {
		cred = cred + ":" + p
	}
	if cred == "" {
		return nil, fmt.Errorf("missing credential")
	}
	ob := map[string]any{"type": proto}
	if proto == "vless" {
		if enc := q.Get("encryption"); enc != "" && enc != "none" {
			return nil, unsup("vless-encryption")
		}
		ob["uuid"] = cred
		ob["packet_encoding"] = "xudp"
	} else {
		ob["password"] = cred
	}
	security := q.Get("security")
	if proto == "trojan" && security == "" {
		security = "tls"
	}
	netType := q.Get("type")
	sni := q.Get("sni")
	if sni == "" {
		sni = q.Get("peer")
	}
	hostHdr := q.Get("host")
	if sni == "" && hostHdr != "" && strings.ToLower(security) == "tls" {
		sni = hostHdr
	}
	insecure := truthy(q.Get("allowInsecure")) || truthy(q.Get("insecure")) || truthy(q.Get("allow_insecure"))
	tls, err := buildTLS(security, sni, q.Get("fp"), q.Get("alpn"), insecure, q.Get("pbk"), q.Get("sid"))
	if err != nil {
		return nil, err
	}
	if tls != nil {
		ob["tls"] = tls
	}
	tr, err := buildTransport(netType, q.Get("path"), hostHdr, firstNonEmpty(q.Get("serviceName"), q.Get("service_name")), q.Get("headerType"), q.Get("mode"))
	if err != nil {
		return nil, err
	}
	if tr != nil {
		ob["transport"] = tr
	}
	if proto == "vless" {
		if flow := q.Get("flow"); strings.HasPrefix(flow, "xtls-rprx-vision") {
			if tr == nil && tls != nil {
				ob["flow"] = "xtls-rprx-vision"
			}
		} else if flow != "" && flow != "none" {
			return nil, unsup("flow:" + flow)
		}
	}
	key := fmt.Sprintf("%s|%s|%d|%s", proto, strings.ToLower(host), port, cred)
	return &Node{Name: fragName(u), Proto: proto, Server: host, Port: port, Outbound: ob, Key: key}, nil
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

type vmessJSON struct {
	PS       string          `json:"ps"`
	Add      string          `json:"add"`
	Port     json.RawMessage `json:"port"`
	ID       string          `json:"id"`
	Aid      json.RawMessage `json:"aid"`
	Scy      string          `json:"scy"`
	Net      string          `json:"net"`
	Type     string          `json:"type"`
	Host     string          `json:"host"`
	Path     string          `json:"path"`
	TLS      string          `json:"tls"`
	SNI      string          `json:"sni"`
	ALPN     string          `json:"alpn"`
	FP       string          `json:"fp"`
	Insecure json.RawMessage `json:"allowInsecure"`
}

func rawToInt(r json.RawMessage) int {
	s := strings.Trim(strings.TrimSpace(string(r)), "\"")
	v, _ := strconv.Atoi(s)
	return v
}

func parseVMess(link string) (*Node, error) {
	body := link[len("vmess://"):]
	if i := strings.Index(body, "#"); i >= 0 && strings.Contains(body[:i], "@") {
		// url form vmess://uuid@host:port?...
		n, err := parseVLESSTrojan("vless"+link[5:], "vless")
		if err != nil {
			return nil, err
		}
		n.Proto = "vmess"
		n.Outbound["type"] = "vmess"
		delete(n.Outbound, "packet_encoding")
		delete(n.Outbound, "flow")
		n.Outbound["security"] = "auto"
		n.Key = "vmess" + n.Key[5:]
		return n, nil
	}
	dec, ok := tryB64(strings.SplitN(body, "#", 2)[0])
	if !ok {
		return nil, fmt.Errorf("vmess not base64")
	}
	var v vmessJSON
	if err := json.Unmarshal([]byte(dec), &v); err != nil {
		return nil, fmt.Errorf("vmess json: %w", err)
	}
	port := rawToInt(v.Port)
	if v.ID == "" || v.Add == "" {
		return nil, fmt.Errorf("vmess missing fields")
	}
	ob := map[string]any{"type": "vmess", "uuid": v.ID, "packet_encoding": "xudp"}
	scy := strings.ToLower(v.Scy)
	switch scy {
	case "", "auto":
		scy = "auto"
	case "none", "zero", "aes-128-gcm", "chacha20-poly1305", "aes-128-ctr":
	default:
		scy = "auto"
	}
	ob["security"] = scy
	if aid := rawToInt(v.Aid); aid > 0 {
		ob["alter_id"] = aid
	}
	sni := v.SNI
	if sni == "" && v.TLS == "tls" {
		sni = v.Host
	}
	insecure := truthy(strings.Trim(string(v.Insecure), "\""))
	tls, err := buildTLS(v.TLS, sni, v.FP, v.ALPN, insecure, "", "")
	if err != nil {
		return nil, err
	}
	if tls != nil {
		ob["tls"] = tls
	}
	tr, err := buildTransport(v.Net, v.Path, v.Host, v.Path, v.Type, "")
	if err != nil {
		return nil, err
	}
	if tr != nil {
		ob["transport"] = tr
	}
	key := fmt.Sprintf("vmess|%s|%d|%s", strings.ToLower(v.Add), port, v.ID)
	return &Node{Name: strings.TrimSpace(v.PS), Proto: "vmess", Server: strings.Trim(v.Add, "[]"), Port: port, Outbound: ob, Key: key}, nil
}

var ssMethods = map[string]bool{
	"none": true, "aes-128-gcm": true, "aes-192-gcm": true, "aes-256-gcm": true,
	"chacha20-ietf-poly1305": true, "xchacha20-ietf-poly1305": true,
	"2022-blake3-aes-128-gcm": true, "2022-blake3-aes-256-gcm": true, "2022-blake3-chacha20-poly1305": true,
	"aes-128-ctr": true, "aes-192-ctr": true, "aes-256-ctr": true, "aes-128-cfb": true, "aes-192-cfb": true,
	"aes-256-cfb": true, "rc4-md5": true, "chacha20-ietf": true, "xchacha20": true,
}

func parseSS(link string) (*Node, error) {
	body := link[len("ss://"):]
	name := ""
	if i := strings.Index(body, "#"); i >= 0 {
		name, _ = url.PathUnescape(body[i+1:])
		body = body[:i]
	}
	// legacy: whole thing base64
	if !strings.Contains(body, "@") {
		q := ""
		if i := strings.Index(body, "?"); i >= 0 {
			q = body[i:]
			body = body[:i]
		}
		dec, ok := tryB64(strings.TrimSuffix(body, "/"))
		if !ok || !strings.Contains(dec, "@") {
			return nil, fmt.Errorf("ss legacy decode")
		}
		body = dec + q
	}
	at := strings.LastIndex(body, "@")
	userinfo, rest := body[:at], body[at+1:]
	userinfo, _ = url.PathUnescape(userinfo)
	if !strings.Contains(userinfo, ":") {
		if dec, ok := tryB64(userinfo); ok {
			userinfo = dec
		}
	}
	ci := strings.Index(userinfo, ":")
	if ci <= 0 {
		return nil, fmt.Errorf("ss userinfo")
	}
	method, password := strings.ToLower(userinfo[:ci]), userinfo[ci+1:]
	if !ssMethods[method] {
		return nil, unsup("ss-method:" + method)
	}
	u, err := url.Parse("ss://x@" + rest)
	if err != nil {
		return nil, err
	}
	host, port, err := hostPort(u)
	if err != nil {
		return nil, err
	}
	ob := map[string]any{"type": "shadowsocks", "method": method, "password": password}
	if plugin := u.Query().Get("plugin"); plugin != "" {
		parts := strings.SplitN(plugin, ";", 2)
		pn := parts[0]
		switch pn {
		case "obfs-local", "simple-obfs", "obfs":
			pn = "obfs-local"
		case "v2ray-plugin":
		default:
			return nil, unsup("ss-plugin:" + pn)
		}
		ob["plugin"] = pn
		if len(parts) > 1 {
			ob["plugin_opts"] = parts[1]
		}
	}
	key := fmt.Sprintf("ss|%s|%d|%s", strings.ToLower(host), port, password)
	return &Node{Name: strings.TrimSpace(name), Proto: "ss", Server: host, Port: port, Outbound: ob, Key: key}, nil
}

var hy2PortRe = regexp.MustCompile(`@[^/?#@]+:([0-9]+(?:[-,][0-9]+)+)(?:[/?#]|$)`)

func parseHy2(link string) (*Node, error) {
	link = "hysteria2" + link[strings.Index(link, "://"):]
	// port hopping "host:20000-30000" or "host:443,8443" is not a valid URL port: extract it first
	ports := ""
	if m := hy2PortRe.FindStringSubmatchIndex(link); m != nil {
		ports = link[m[2]:m[3]]
		first := strings.FieldsFunc(ports, func(r rune) bool { return r == ',' || r == '-' })[0]
		link = link[:m[2]] + first + link[m[3]:]
	}
	u, err := parseURL(link)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	q := u.Query()
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return nil, fmt.Errorf("hy2 port")
	}
	if mp := q.Get("mport"); mp != "" {
		ports = mp
	}
	pass := u.User.Username()
	if p, ok := u.User.Password(); ok {
		pass += ":" + p
	}
	ob := map[string]any{"type": "hysteria2", "password": pass}
	sni := firstNonEmpty(q.Get("sni"), q.Get("peer"))
	tls := map[string]any{"enabled": true, "alpn": []string{"h3"}}
	if sni != "" {
		tls["server_name"] = sni
	}
	if truthy(q.Get("insecure")) || truthy(q.Get("allowInsecure")) {
		tls["insecure"] = true
	}
	ob["tls"] = tls
	if o := q.Get("obfs"); o != "" && o != "none" {
		if o != "salamander" {
			return nil, unsup("hy2-obfs:" + o)
		}
		ob["obfs"] = map[string]any{"type": "salamander", "password": q.Get("obfs-password")}
	}
	if ports != "" {
		var sp []string
		for _, r := range strings.Split(ports, ",") {
			r = strings.TrimSpace(r)
			if strings.Contains(r, "-") {
				sp = append(sp, strings.Replace(r, "-", ":", 1))
			}
		}
		if len(sp) > 0 {
			ob["server_ports"] = sp
		}
	}
	key := fmt.Sprintf("hysteria2|%s|%d|%s", strings.ToLower(host), port, pass)
	return &Node{Name: fragName(u), Proto: "hysteria2", Server: host, Port: port, UDP: true, Outbound: ob, Key: key}, nil
}

func parseTUIC(link string) (*Node, error) {
	u, err := parseURL(link)
	if err != nil {
		return nil, err
	}
	host, port, err := hostPort(u)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	uuid := u.User.Username()
	pass, _ := u.User.Password()
	if uuid == "" {
		return nil, fmt.Errorf("tuic uuid")
	}
	ob := map[string]any{"type": "tuic", "uuid": uuid, "password": pass}
	if cc := firstNonEmpty(q.Get("congestion_control"), q.Get("congestion")); cc != "" {
		switch cc {
		case "bbr", "cubic", "new_reno":
			ob["congestion_control"] = cc
		}
	}
	if m := q.Get("udp_relay_mode"); m == "native" || m == "quic" {
		ob["udp_relay_mode"] = m
	}
	tls := map[string]any{"enabled": true}
	if sni := q.Get("sni"); sni != "" {
		tls["server_name"] = sni
	}
	alpn := splitList(q.Get("alpn"))
	if len(alpn) == 0 {
		alpn = []string{"h3"}
	}
	tls["alpn"] = alpn
	if truthy(q.Get("allow_insecure")) || truthy(q.Get("insecure")) || truthy(q.Get("allowInsecure")) {
		tls["insecure"] = true
	}
	ob["tls"] = tls
	key := fmt.Sprintf("tuic|%s|%d|%s", strings.ToLower(host), port, uuid)
	return &Node{Name: fragName(u), Proto: "tuic", Server: host, Port: port, UDP: true, Outbound: ob, Key: key}, nil
}

func parseSocks(link string) (*Node, error) {
	u, err := parseURL("socks" + link[strings.Index(link, "://"):])
	if err != nil {
		return nil, err
	}
	host, port, err := hostPort(u)
	if err != nil {
		return nil, err
	}
	ob := map[string]any{"type": "socks", "version": "5"}
	user := u.User.Username()
	pass, hasPass := u.User.Password()
	if user != "" && !hasPass {
		if dec, ok := tryB64(user); ok && strings.Contains(dec, ":") {
			p := strings.SplitN(dec, ":", 2)
			user, pass = p[0], p[1]
		}
	}
	if user != "" {
		ob["username"] = user
		ob["password"] = pass
	}
	key := fmt.Sprintf("socks|%s|%d|%s", strings.ToLower(host), port, user)
	return &Node{Name: fragName(u), Proto: "socks", Server: host, Port: port, Outbound: ob, Key: key}, nil
}

// CloneOutbound returns a deep-ish copy with a tag.
func CloneOutbound(n *Node, tag string) map[string]any {
	b, _ := json.Marshal(n.Outbound)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	m["tag"] = tag
	applyFragment(m)
	return m
}
