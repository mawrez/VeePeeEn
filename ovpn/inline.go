package ovpn

import (
	"os"
	"path/filepath"
	"strings"
)

// file directives that can be turned into inline <block>s
var inlinable = map[string]bool{"ca": true, "cert": true, "key": true, "tls-auth": true, "tls-crypt": true,
	"tls-crypt-v2": true, "extra-certs": true, "auth-user-pass": true, "dh": false}

// InlineFiles embeds files referenced by an imported .ovpn (ca ca.crt, tls-auth ta.key 1, …) as inline
// blocks, so the profile keeps working after VeePeeEn copies it. Missing files are left as they are
// (the connect then fails with openvpn's own message).
func InlineFiles(cfg, dir string) string {
	cfg = strings.ReplaceAll(cfg, "\r\n", "\n")
	var out []string
	var extra []string
	inBlock := ""
	for _, raw := range strings.Split(cfg, "\n") {
		l := strings.TrimSpace(raw)
		if inBlock != "" {
			if strings.EqualFold(l, "</"+inBlock+">") {
				inBlock = ""
			}
			out = append(out, raw)
			continue
		}
		if strings.HasPrefix(l, "<") && strings.HasSuffix(l, ">") && !strings.HasPrefix(l, "</") {
			inBlock = strings.ToLower(strings.Trim(l, "<>"))
			out = append(out, raw)
			continue
		}
		w := splitArgs(l)
		if len(w) >= 2 && inlinable[strings.ToLower(w[0])] && !strings.EqualFold(w[1], "[inline]") {
			d := strings.ToLower(w[0])
			p := w[1]
			if !filepath.IsAbs(p) {
				p = filepath.Join(dir, p)
			}
			if b, err := os.ReadFile(p); err == nil && len(b) < 256<<10 {
				extra = append(extra, "<"+d+">\n"+strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))+"\n</"+d+">")
				if d == "tls-auth" && len(w) >= 3 {
					out = append(out, "key-direction "+w[2])
				}
				if d == "auth-user-pass" {
					out = append(out, "auth-user-pass")
				}
				continue
			}
		}
		out = append(out, raw)
	}
	return strings.Join(append(out, extra...), "\n") + "\n"
}
