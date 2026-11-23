package core

// Iran-direct routing: Iranian sites and IP ranges skip the VPN. Saves data, keeps local sites fast,
// and avoids Iranian services that refuse foreign IPs. Rule sets are bundled (Chocolate4U/Iran-sing-box-rules,
// sing-box binary .srs) so nothing has to be downloaded at connect time.

import (
	"bytes"
	_ "embed"
	"os"
	"path/filepath"
	"strings"
)

//go:embed rules/geoip-ir.srs
var geoipIR []byte

//go:embed rules/geosite-ir.srs
var geositeIR []byte

// EnsureRuleSets writes the bundled rule sets into dir (only when missing or different) and returns dir.
func EnsureRuleSets(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for name, data := range map[string][]byte{"geoip-ir.srs": geoipIR, "geosite-ir.srs": geositeIR} {
		p := filepath.Join(dir, name)
		if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, data) {
			continue
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// ParseDomainList reads domains from free text; "example.com" matches the domain and its subdomains.
func ParseDomainList(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == '\t' || r == ';' }) {
		f = strings.ToLower(strings.TrimSpace(f))
		f = strings.TrimPrefix(strings.TrimPrefix(f, "https://"), "http://")
		f = strings.TrimPrefix(strings.TrimSuffix(strings.SplitN(f, "/", 2)[0], "."), "*.")
		f = strings.TrimPrefix(f, ".")
		if f == "" || !strings.Contains(f, ".") && f != "ir" || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}
