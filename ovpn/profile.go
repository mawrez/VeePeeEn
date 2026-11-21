// Package ovpn is VeePeeEn's OpenVPN section: free OpenVPN server lists (VPN Gate, VPNBook,
// imported .ovpn files), a tiny handshake prober and the openvpn.exe runner (Windows).
//
// It is separate from the sing-box / xray core on purpose and is only used by the Windows app;
// the Android build (mobile/vpncore) never imports it.
package ovpn

import (
	"bufio"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Profile is one OpenVPN server (one remote + protocol) with its config and test result.
type Profile struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Source   string `json:"source"` // vpngate | vpnbook | imported
	Host     string `json:"host"`   // remote host as written in the config
	IP       string `json:"ip,omitempty"`
	Port     int    `json:"port"`
	Proto    string `json:"proto"` // udp | tcp
	CC       string `json:"cc,omitempty"`
	Country  string `json:"country,omitempty"`
	Operator string `json:"operator,omitempty"`
	Message  string `json:"message,omitempty"`

	// upstream metrics (VPN Gate measures these from its side; 0 = unknown)
	UpPing     int   `json:"upPing,omitempty"`     // ms
	UpSpeed    int64 `json:"upSpeed,omitempty"`    // bits/s
	UpScore    int64 `json:"upScore,omitempty"`    // VPN Gate score
	UpSessions int   `json:"upSessions,omitempty"` // current VPN sessions
	UpUptime   int64 `json:"upUptime,omitempty"`   // ms

	Cipher    string `json:"cipher,omitempty"` // effective data cipher(s) as configured
	NeedsAuth bool   `json:"needsAuth"`        // auth-user-pass
	HasCreds  bool   `json:"hasCreds"`         // username/password known (VPNBook / user-entered)
	TLSWrap   string `json:"tlsWrap,omitempty"`

	Config string `json:"config"` // the original .ovpn text (sanitized at connect time)
	User   string `json:"user,omitempty"`
	Pass   string `json:"pass,omitempty"`

	// probe result
	Tested   bool   `json:"tested"`
	OK       bool   `json:"ok"`
	RTT      int    `json:"rtt,omitempty"`   // OpenVPN handshake round trip (ms)
	TCPMs    int    `json:"tcpMs,omitempty"` // TCP connect time (TCP profiles)
	Err      string `json:"err,omitempty"`
	TestedAt int64  `json:"testedAt,omitempty"`
	Fetched  int64  `json:"fetched,omitempty"`
}

// View strips the heavy / secret fields for the UI.
func (p Profile) View() Profile {
	p.Config, p.Pass = "", ""
	return p
}

// Remote is one "remote" line.
type Remote struct {
	Host  string
	Port  int
	Proto string // udp | tcp
}

// Info is what VeePeeEn needs to know about a config.
type Info struct {
	Remotes      []Remote
	Proto        string
	Port         int
	Cipher       string
	DataCiphers  []string
	Auth         string // HMAC digest (default SHA1)
	AuthUserPass bool
	InlineCreds  []string // <auth-user-pass> inline block, if any
	TLSAuth      []byte   // 256-byte static key (tls-auth)
	KeyDirection int      // -1 none, 0, 1
	TLSCrypt     []byte   // 256-byte static key (tls-crypt)
	TLSCryptV2   bool     // client key wrapped by the server: not probeable from here
	Inline       map[string]string
	Dev          string
}

var blockRe = regexp.MustCompile(`(?s)<([a-z0-9-]+)>\s*(.*?)\s*</([a-z0-9-]+)>`)

// splitArgs splits an OpenVPN config line into words (handles simple quotes).
func splitArgs(line string) []string {
	var out []string
	var cur strings.Builder
	inQ := byte(0)
	has := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case inQ != 0:
			if c == inQ {
				inQ = 0
			} else if c == '\\' && inQ == '"' && i+1 < len(line) {
				i++
				cur.WriteByte(line[i])
			} else {
				cur.WriteByte(c)
			}
		case c == '"' || c == '\'':
			inQ, has = c, true
		case c == ' ' || c == '\t':
			if cur.Len() > 0 || has {
				out = append(out, cur.String())
				cur.Reset()
				has = false
			}
		default:
			cur.WriteByte(c)
		}
	}
	if cur.Len() > 0 || has {
		out = append(out, cur.String())
	}
	return out
}

// directives yields (lowercased directive, args) for every non-comment line outside inline blocks.
func directives(cfg string, fn func(d string, args []string)) {
	sc := bufio.NewScanner(strings.NewReader(cfg))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	inBlock := ""
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if inBlock != "" {
			if strings.EqualFold(l, "</"+inBlock+">") {
				inBlock = ""
			}
			continue
		}
		if l == "" || l[0] == '#' || l[0] == ';' {
			continue
		}
		if strings.HasPrefix(l, "<") && strings.HasSuffix(l, ">") && !strings.HasPrefix(l, "</") {
			inBlock = strings.ToLower(strings.Trim(l, "<>"))
			continue
		}
		w := splitArgs(l)
		if len(w) == 0 {
			continue
		}
		d := strings.ToLower(strings.TrimPrefix(w[0], "--"))
		fn(d, w[1:])
	}
}

// ParseInfo extracts the remotes, ciphers and TLS wrapping from an .ovpn config.
func ParseInfo(cfg string) (*Info, error) {
	cfg = strings.ReplaceAll(cfg, "\r\n", "\n")
	in := &Info{KeyDirection: -1, Inline: map[string]string{}, Auth: "SHA1", Proto: "udp", Port: 1194}
	for _, m := range blockRe.FindAllStringSubmatch(cfg, -1) {
		if strings.EqualFold(m[1], m[3]) {
			in.Inline[strings.ToLower(m[1])] = m[2]
		}
	}
	var rawRemotes [][]string
	directives(cfg, func(d string, a []string) {
		arg := func(i int) string {
			if i < len(a) {
				return a[i]
			}
			return ""
		}
		switch d {
		case "remote":
			rawRemotes = append(rawRemotes, a)
		case "proto":
			in.Proto = normProto(arg(0))
		case "port", "rport":
			if p, err := strconv.Atoi(arg(0)); err == nil {
				in.Port = p
			}
		case "cipher":
			in.Cipher = strings.ToUpper(arg(0))
		case "data-ciphers", "ncp-ciphers":
			in.DataCiphers = nil
			for _, c := range strings.Split(arg(0), ":") {
				if c = strings.TrimSpace(c); c != "" {
					in.DataCiphers = append(in.DataCiphers, strings.ToUpper(c))
				}
			}
		case "auth":
			if arg(0) != "" {
				in.Auth = strings.ToUpper(arg(0))
			}
		case "auth-user-pass":
			in.AuthUserPass = true
		case "key-direction":
			if v, err := strconv.Atoi(arg(0)); err == nil {
				in.KeyDirection = v
			}
		case "tls-auth":
			if len(a) >= 2 {
				if v, err := strconv.Atoi(a[1]); err == nil {
					in.KeyDirection = v
				}
			}
		case "dev":
			in.Dev = arg(0)
		}
	})
	for _, a := range rawRemotes {
		r := Remote{Proto: in.Proto, Port: in.Port}
		if len(a) >= 1 {
			r.Host = a[0]
		}
		if len(a) >= 2 {
			if p, err := strconv.Atoi(a[1]); err == nil {
				r.Port = p
			}
		}
		if len(a) >= 3 {
			r.Proto = normProto(a[2])
		}
		if r.Host != "" {
			in.Remotes = append(in.Remotes, r)
		}
	}
	if len(in.Remotes) == 0 {
		return nil, fmt.Errorf("no remote in config")
	}
	if k, ok := in.Inline["tls-auth"]; ok {
		in.TLSAuth = parseStaticKey(k)
	}
	if k, ok := in.Inline["tls-crypt"]; ok {
		in.TLSCrypt = parseStaticKey(k)
	}
	if _, ok := in.Inline["tls-crypt-v2"]; ok {
		in.TLSCryptV2 = true
	}
	if s, ok := in.Inline["auth-user-pass"]; ok {
		for _, l := range strings.Split(s, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				in.InlineCreds = append(in.InlineCreds, l)
			}
		}
		in.AuthUserPass = true
	}
	return in, nil
}

func normProto(p string) string {
	p = strings.ToLower(p)
	if strings.HasPrefix(p, "tcp") {
		return "tcp"
	}
	return "udp"
}

// parseStaticKey decodes an "OpenVPN Static key V1" block (hex) into 256 bytes.
func parseStaticKey(s string) []byte {
	var hx strings.Builder
	in := false
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(l, "-----BEGIN"):
			in = true
		case strings.HasPrefix(l, "-----END"):
			in = false
		case in || !strings.Contains(s, "-----BEGIN"):
			if l != "" && l[0] != '#' {
				hx.WriteString(l)
			}
		}
	}
	b, err := hex.DecodeString(hx.String())
	if err != nil || len(b) < 256 {
		return nil
	}
	return b[:256]
}

// IsAEAD reports whether a data cipher can run in ovpn-dco (AEAD only).
func IsAEAD(c string) bool {
	c = strings.ToUpper(c)
	return strings.HasSuffix(c, "-GCM") || c == "CHACHA20-POLY1305"
}

// LegacyCipher returns the non-AEAD cipher the server may insist on (VPN Gate's SoftEther uses
// AES-128-CBC without cipher negotiation), or "".
func (in *Info) LegacyCipher() string {
	if in.Cipher != "" && !IsAEAD(in.Cipher) && in.Cipher != "NONE" {
		return in.Cipher
	}
	for _, c := range in.DataCiphers {
		if !IsAEAD(c) {
			return c
		}
	}
	return ""
}

// CipherLabel is a short label for the UI.
func (in *Info) CipherLabel() string {
	if len(in.DataCiphers) > 0 {
		return strings.Join(in.DataCiphers, ":")
	}
	if in.Cipher != "" {
		return in.Cipher
	}
	return "BF-CBC"
}

// WrapLabel is tls-auth / tls-crypt / tls-crypt-v2 / "".
func (in *Info) WrapLabel() string {
	switch {
	case in.TLSCryptV2:
		return "tls-crypt-v2"
	case in.TLSCrypt != nil:
		return "tls-crypt"
	case in.TLSAuth != nil:
		return "tls-auth"
	}
	return ""
}

// ProfileID is stable for a source + remote.
func ProfileID(source, host string, port int, proto string) string {
	h := sha1.Sum([]byte(fmt.Sprintf("%s|%s|%d|%s", source, strings.ToLower(host), port, proto)))
	return "o" + hex.EncodeToString(h[:6])
}

// NewProfile builds profiles from a config: one per remote (proto/port as configured).
func NewProfiles(source, name, cfg string) ([]Profile, error) {
	in, err := ParseInfo(cfg)
	if err != nil {
		return nil, err
	}
	var out []Profile
	seen := map[string]bool{}
	for _, r := range in.Remotes {
		id := ProfileID(source, r.Host, r.Port, r.Proto)
		if seen[id] {
			continue
		}
		seen[id] = true
		p := Profile{ID: id, Name: name, Source: source, Host: r.Host, Port: r.Port, Proto: r.Proto,
			Cipher: in.CipherLabel(), NeedsAuth: in.AuthUserPass, TLSWrap: in.WrapLabel(), Config: cfg}
		if len(in.InlineCreds) >= 2 {
			p.User, p.Pass, p.HasCreds = in.InlineCreds[0], in.InlineCreds[1], true
		}
		if len(in.Remotes) > 1 {
			p.Name = fmt.Sprintf("%s (%s %s:%d)", name, strings.ToUpper(r.Proto), r.Host, r.Port)
		}
		out = append(out, p)
	}
	return out, nil
}
