package ovpn

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Source is one OpenVPN server list (toggle + fetch state + stats), persisted in ovpn_sources.json.
type Source struct {
	ID          string     `json:"id"` // vpngate | vpnbook | imported
	Name        string     `json:"name"`
	Enabled     bool       `json:"enabled"`
	Desc        string     `json:"desc,omitempty"`
	LastCount   int        `json:"lastCount"`
	LastFetched int64      `json:"lastFetched"`
	LastError   string     `json:"lastError,omitempty"`
	LastVia     string     `json:"lastVia,omitempty"`
	Note        string     `json:"note,omitempty"` // e.g. the current VPNBook password age
	Stats       *SourceSet `json:"stats,omitempty"`
}

// SourceSet is the outcome of the last probe run for one source.
type SourceSet struct {
	Servers int     `json:"servers"`
	TCPOpen int     `json:"tcpOpen"` // TCP profiles whose port accepted a connection
	OK      int     `json:"ok"`      // answered the OpenVPN handshake
	Rate    float64 `json:"rate"`    // ok / servers %
	BestRTT int     `json:"bestRtt"`
	RunAt   int64   `json:"runAt"`
}

// DefaultSources are the built-in lists.
func DefaultSources() []Source {
	return []Source{
		{ID: "vpngate", Name: "VPN Gate", Enabled: true,
			Desc: "University of Tsukuba volunteer servers (official API; GitHub mirror via jsDelivr when blocked). ~100 servers, refreshed hourly upstream."},
		{ID: "vpnbook", Name: "VPNBook", Enabled: true,
			Desc: "10 free servers (US/CA/UK/DE/FR) × TCP 443/80 + UDP 53/25000. Shared login; the password is read from vpnbook.com."},
		{ID: "imported", Name: "Imported .ovpn", Enabled: true, Desc: "Your own .ovpn files."},
	}
}

// MergeSources keeps saved toggles/stats and adds any new default source.
func MergeSources(saved []Source) []Source {
	out := DefaultSources()
	for i := range out {
		for _, s := range saved {
			if s.ID == out[i].ID {
				name, desc := out[i].Name, out[i].Desc
				out[i] = s
				out[i].Name, out[i].Desc = name, desc
			}
		}
	}
	return out
}

const userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"

// HTTPClient returns a client that goes direct (proxy == "") or through an HTTP proxy URL.
func HTTPClient(proxy string, timeout time.Duration) *http.Client {
	tr := &http.Transport{Proxy: nil, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second}
	if proxy != "" {
		if pu, err := url.Parse(proxy); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	return &http.Client{Transport: tr, Timeout: timeout}
}

func fetch(ctx context.Context, c *http.Client, u string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

type attempt struct{ label, url, proxy string }

func shortErr(err error) string {
	s := err.Error()
	if len(s) > 110 {
		s = s[:110] + "…"
	}
	return s
}

// tryAll runs attempts in order until parse accepts a body. Returns body bytes downloaded in total.
func tryAll(ctx context.Context, atts []attempt, limit int64, parse func([]byte) error) (via string, nbytes int64, err error) {
	var errs []string
	for _, a := range atts {
		if ctx.Err() != nil {
			return "", nbytes, ctx.Err()
		}
		to := 25 * time.Second
		if a.label == "direct" || a.label == "official" {
			to = 15 * time.Second
		}
		body, e := fetch(ctx, HTTPClient(a.proxy, to), a.url, limit)
		nbytes += int64(len(body)) + 6000
		if e == nil {
			if e = parse(body); e == nil {
				return a.label, nbytes, nil
			}
		}
		errs = append(errs, a.label+": "+shortErr(e))
	}
	return "", nbytes, fmt.Errorf("%s", strings.Join(errs, "; "))
}

// ---------------- VPN Gate ----------------

// VPNGateURL is the official API.
const VPNGateURL = "https://www.vpngate.net/api/iphone/"

// VPN Gate mirrors (GeorgeXie2333/vpngate-list-mirror, hourly copies of the API response).
var vpnGateMirrors = []attempt{
	{"mirror", "https://raw.githubusercontent.com/GeorgeXie2333/vpngate-list-mirror/main/data/vpngate.csv", ""},
	{"jsdelivr", "https://cdn.jsdelivr.net/gh/GeorgeXie2333/vpngate-list-mirror@main/data/vpngate.csv", ""},
	{"jsdelivr-fastly", "https://fastly.jsdelivr.net/gh/GeorgeXie2333/vpngate-list-mirror@latest/data/vpngate.csv", ""},
	{"jsdelivr-testingcf", "https://testingcf.jsdelivr.net/gh/GeorgeXie2333/vpngate-list-mirror@main/data/vpngate.csv", ""},
	{"jsdelivr-gcore", "https://gcore.jsdelivr.net/gh/GeorgeXie2333/vpngate-list-mirror@main/data/vpngate.csv", ""},
}

// FetchVPNGate downloads the VPN Gate list: official API direct, then the mirrors direct, then
// (when a VeePeeEn xray connection is up) the official API and the jsDelivr mirror through it.
func FetchVPNGate(ctx context.Context, proxy string) ([]Profile, string, int64, error) {
	atts := []attempt{{"official", VPNGateURL, ""}}
	atts = append(atts, vpnGateMirrors...)
	if proxy != "" {
		atts = append(atts, attempt{"official+proxy", VPNGateURL, proxy}, attempt{"jsdelivr+proxy", vpnGateMirrors[1].url, proxy})
	}
	var out []Profile
	via, n, err := tryAll(ctx, atts, 16<<20, func(b []byte) error {
		ps, err := ParseVPNGateCSV(b)
		if err != nil {
			return err
		}
		if len(ps) == 0 {
			return fmt.Errorf("no servers in list")
		}
		out = ps
		return nil
	})
	return out, via, n, err
}

// ParseVPNGateCSV parses the API response (first line "*vpn_servers", header "#HostName,…",
// last line "*", last column OpenVPN_ConfigData_Base64).
func ParseVPNGateCSV(b []byte) ([]Profile, error) {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	var header []string
	var body strings.Builder
	for _, l := range lines {
		t := strings.TrimSpace(l)
		switch {
		case t == "" || strings.HasPrefix(t, "*"):
			continue
		case strings.HasPrefix(t, "#"):
			header = strings.Split(strings.TrimPrefix(t, "#"), ",")
			continue
		}
		body.WriteString(l)
		body.WriteByte('\n')
	}
	if header == nil {
		return nil, fmt.Errorf("not a VPN Gate list (no #HostName header)")
	}
	col := map[string]int{}
	for i, h := range header {
		col[strings.TrimSpace(h)] = i
	}
	need := []string{"HostName", "IP", "OpenVPN_ConfigData_Base64"}
	for _, n := range need {
		if _, ok := col[n]; !ok {
			return nil, fmt.Errorf("VPN Gate list: missing column %s", n)
		}
	}
	r := csv.NewReader(strings.NewReader(body.String()))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	now := time.Now().Unix()
	var out []Profile
	seen := map[string]bool{}
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			continue
		}
		get := func(k string) string {
			if i, ok := col[k]; ok && i < len(rec) {
				return strings.TrimSpace(rec[i])
			}
			return ""
		}
		// the config is the last column even if a message contained stray commas
		b64 := rec[len(rec)-1]
		cfgB, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
		if err != nil || len(cfgB) < 50 {
			continue
		}
		cfg := string(cfgB)
		in, err := ParseInfo(cfg)
		if err != nil {
			continue
		}
		rm := in.Remotes[0]
		host, ip := get("HostName"), get("IP")
		id := ProfileID("vpngate", rm.Host, rm.Port, rm.Proto)
		if seen[id] {
			continue
		}
		seen[id] = true
		p := Profile{ID: id, Source: "vpngate", Host: rm.Host, IP: ip, Port: rm.Port, Proto: rm.Proto,
			CC: strings.ToUpper(get("CountryShort")), Country: get("CountryLong"),
			Operator: cleanOperator(get("Operator")), Message: get("Message"),
			Cipher: in.CipherLabel(), NeedsAuth: in.AuthUserPass, TLSWrap: in.WrapLabel(), Config: cfg, Fetched: now}
		if p.NeedsAuth {
			// VPN Gate accepts any login ("vpn"/"vpn" is the documented one)
			p.User, p.Pass, p.HasCreds = "vpn", "vpn", true
		}
		p.UpPing, _ = strconv.Atoi(get("Ping"))
		p.UpSpeed, _ = strconv.ParseInt(get("Speed"), 10, 64)
		p.UpScore, _ = strconv.ParseInt(get("Score"), 10, 64)
		p.UpSessions, _ = strconv.Atoi(get("NumVpnSessions"))
		p.UpUptime, _ = strconv.ParseInt(get("Uptime"), 10, 64)
		p.Name = fmt.Sprintf("%s · %s", strings.TrimSuffix(host, ".opengw.net"), ip)
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpScore > out[j].UpScore })
	return out, nil
}

func cleanOperator(s string) string {
	s = strings.ReplaceAll(s, "_", ",")
	s = strings.TrimSpace(s)
	if len(s) > 80 {
		s = s[:80] + "…"
	}
	return s
}

// ---------------- VPNBook ----------------

// VPNBookPage lists the servers and shows the current shared password.
const VPNBookPage = "https://www.vpnbook.com/freevpn/openvpn"

// VPNBookServers is the documented server list (used when the page layout changes but the
// password is still found).
var VPNBookServers = []struct{ Host, IP, CC, Country string }{
	{"us16.vpnbook.com", "147.135.15.16", "US", "United States"},
	{"us178.vpnbook.com", "147.135.37.178", "US", "United States"},
	{"ca149.vpnbook.com", "144.217.253.149", "CA", "Canada"},
	{"ca196.vpnbook.com", "142.4.216.196", "CA", "Canada"},
	{"uk205.vpnbook.com", "145.239.252.205", "GB", "United Kingdom"},
	{"uk68.vpnbook.com", "145.239.255.68", "GB", "United Kingdom"},
	{"de20.vpnbook.com", "51.75.145.20", "DE", "Germany"},
	{"de220.vpnbook.com", "51.75.145.220", "DE", "Germany"},
	{"fr200.vpnbook.com", "5.196.64.200", "FR", "France"},
	{"fr231.vpnbook.com", "5.196.64.231", "FR", "France"},
}

// VPNBookProtocols are the four profiles each server offers.
var VPNBookProtocols = []struct {
	Key, Proto string
	Port       int
}{{"tcp443", "tcp", 443}, {"tcp80", "tcp", 80}, {"udp53", "udp", 53}, {"udp25000", "udp", 25000}}

// VPNBookData is the scraped state (cached so a blocked vpnbook.com still leaves usable profiles).
type VPNBookData struct {
	Password string `json:"password"`
	Template string `json:"template"` // one downloaded .ovpn; all servers share the same CA/cert/key
	Servers  []struct {
		Host string `json:"host"`
		IP   string `json:"ip"`
	} `json:"servers"`
	Fetched int64 `json:"fetched"`
}

var (
	vbPassRes = []*regexp.Regexp{
		regexp.MustCompile(`Username:\s*vpnbook\.?\s*Password:\s*([A-Za-z0-9!@#$%^&*_+=-]{4,32})`),
		regexp.MustCompile(`font-mono text-lg font-semibold[^"]*\\?"[^>]*?(?:children\\?":\\?"|>)([A-Za-z0-9!@#$%^&*_+=-]{4,32})`),
		regexp.MustCompile(`(?i)password[^A-Za-z0-9]{1,40}?<code[^>]*>([^<\s]{4,32})</code>`),
	}
	vbSrvRe = regexp.MustCompile(`hostname\\?":\\?"([a-z]{2}\d{1,4}\.vpnbook\.com)\\?",\\?"ipAddress\\?":\\?"(\d{1,3}(?:\.\d{1,3}){3})`)
	vbSrv2  = regexp.MustCompile(`([a-z]{2}\d{1,4})\.vpnbook\.com`)
)

// ParseVPNBookPage extracts the password and the server list from the page HTML.
func ParseVPNBookPage(html string) (pass string, servers [][2]string, err error) {
	for _, re := range vbPassRes {
		if m := re.FindStringSubmatch(html); m != nil {
			pass = strings.TrimRight(m[1], ".")
			break
		}
	}
	seen := map[string]bool{}
	for _, m := range vbSrvRe.FindAllStringSubmatch(html, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			servers = append(servers, [2]string{m[1], m[2]})
		}
	}
	if len(servers) == 0 {
		for _, m := range vbSrv2.FindAllStringSubmatch(html, -1) {
			h := m[1] + ".vpnbook.com"
			if !seen[h] {
				seen[h] = true
				servers = append(servers, [2]string{h, ""})
			}
		}
	}
	if pass == "" {
		return "", servers, fmt.Errorf("password not found on the VPNBook page (layout changed?)")
	}
	return pass, servers, nil
}

// FetchVPNBook scrapes the page (password + servers) and downloads one .ovpn template from the
// site's own download endpoint; the 40 profiles are generated from it locally (~5 KB instead of 40
// downloads). prev is the cached state, returned when the site is unreachable.
func FetchVPNBook(ctx context.Context, proxy string, prev *VPNBookData) (*VPNBookData, string, int64, error) {
	atts := []attempt{{"direct", VPNBookPage, ""}}
	if proxy != "" {
		atts = append(atts, attempt{"proxy", VPNBookPage, proxy})
	}
	d := &VPNBookData{}
	var useProxy string
	via, n, err := tryAll(ctx, atts, 4<<20, func(b []byte) error {
		pass, srv, err := ParseVPNBookPage(string(b))
		if err != nil {
			return err
		}
		d.Password = pass
		for _, s := range srv {
			d.Servers = append(d.Servers, struct {
				Host string `json:"host"`
				IP   string `json:"ip"`
			}{s[0], s[1]})
		}
		return nil
	})
	if err != nil {
		return prev, "", n, err
	}
	if via == "proxy" {
		useProxy = proxy
	}
	if len(d.Servers) == 0 {
		for _, s := range VPNBookServers {
			d.Servers = append(d.Servers, struct {
				Host string `json:"host"`
				IP   string `json:"ip"`
			}{s.Host, s.IP})
		}
	}
	// template: reuse the cached one when it is recent, else download one profile
	if prev != nil && prev.Template != "" && time.Since(time.Unix(prev.Fetched, 0)) < 7*24*time.Hour {
		d.Template = prev.Template
	} else {
		q := url.Values{"hostname": {d.Servers[0].Host}, "protocol": {"udp25000"}}
		if d.Servers[0].IP != "" {
			q.Set("ip", d.Servers[0].IP)
		}
		b, err := fetch(ctx, HTTPClient(useProxy, 20*time.Second), "https://www.vpnbook.com/api/openvpn?"+q.Encode(), 1<<20)
		n += int64(len(b)) + 6000
		if err != nil || !strings.Contains(string(b), "<ca>") {
			if prev != nil && prev.Template != "" {
				d.Template = prev.Template
			} else {
				if err == nil {
					err = fmt.Errorf("unexpected profile download")
				}
				return prev, via, n, fmt.Errorf("password found but the .ovpn download failed: %v", err)
			}
		} else {
			d.Template = string(b)
		}
	}
	d.Fetched = time.Now().Unix()
	return d, via, n, nil
}

var (
	reDev    = regexp.MustCompile(`(?m)^dev\s+\S+.*$`)
	reProto  = regexp.MustCompile(`(?m)^proto\s+\S+.*$`)
	reRemote = regexp.MustCompile(`(?m)^remote\s+.*$`)
)

// VPNBookProfiles expands the template into one profile per server × protocol.
func VPNBookProfiles(d *VPNBookData) []Profile {
	if d == nil || d.Template == "" || d.Password == "" {
		return nil
	}
	tpl := strings.ReplaceAll(d.Template, "\r\n", "\n")
	if !reRemote.MatchString(tpl) || !reProto.MatchString(tpl) {
		return nil
	}
	in, err := ParseInfo(tpl)
	if err != nil {
		return nil
	}
	meta := map[string][2]string{}
	for _, s := range VPNBookServers {
		meta[s.Host] = [2]string{s.CC, s.Country}
	}
	now := time.Now().Unix()
	var out []Profile
	for _, s := range d.Servers {
		short := strings.TrimSuffix(s.Host, ".vpnbook.com")
		cc, country := meta[s.Host][0], meta[s.Host][1]
		if cc == "" && len(short) >= 2 {
			cc = strings.ToUpper(short[:2])
			if cc == "UK" {
				cc = "GB"
			}
		}
		for _, pr := range VPNBookProtocols {
			host := s.Host
			if s.IP != "" {
				host = s.IP
			}
			cfg := reDev.ReplaceAllString(tpl, "dev tun")
			cfg = reProto.ReplaceAllString(cfg, "proto "+pr.Proto)
			cfg = reRemote.ReplaceAllString(cfg, fmt.Sprintf("remote %s %d", host, pr.Port))
			p := Profile{ID: ProfileID("vpnbook", s.Host, pr.Port, pr.Proto), Source: "vpnbook",
				Name: fmt.Sprintf("VPNBook %s · %s %d", strings.ToUpper(short), strings.ToUpper(pr.Proto), pr.Port),
				Host: host, IP: s.IP, Port: pr.Port, Proto: pr.Proto, CC: cc, Country: country, Operator: "VPNBook",
				Cipher: in.CipherLabel(), NeedsAuth: true, HasCreds: true, User: "vpnbook", Pass: d.Password,
				TLSWrap: in.WrapLabel(), Config: cfg, Fetched: now}
			out = append(out, p)
		}
	}
	return out
}
