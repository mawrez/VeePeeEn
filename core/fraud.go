package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// IPAPI is the ip-api.com response.
type IPAPI struct {
	Status      string `json:"status"`
	Message     string `json:"message"`
	Country     string `json:"country"`
	CountryCode string `json:"countryCode"`
	ISP         string `json:"isp"`
	Org         string `json:"org"`
	AS          string `json:"as"`
	Proxy       bool   `json:"proxy"`
	Hosting     bool   `json:"hosting"`
	Mobile      bool   `json:"mobile"`
	Query       string `json:"query"`
}

// SourceResult is one fraud source's verdict.
type SourceResult struct {
	Name  string            `json:"name"`
	OK    bool              `json:"ok"`
	Error string            `json:"error,omitempty"`
	Score int               `json:"score"` // 0..100 (100 = clean)
	Flags map[string]string `json:"flags"`
}

// FraudInfo is the combined verdict.
type FraudInfo struct {
	Score   int            `json:"score"`
	Label   string         `json:"label"` // Clean / Medium / Dirty / Unknown
	Sources int            `json:"sources"`
	Detail  []SourceResult `json:"detail"`
}

func queryIPAPI(ctx context.Context, c *http.Client) (*IPAPI, error) {
	body, err := get(ctx, c, "http://ip-api.com/json/?fields=status,message,country,countryCode,isp,org,as,proxy,hosting,mobile,query")
	if err != nil {
		return nil, err
	}
	var r IPAPI
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	if r.Status != "success" {
		return nil, fmt.Errorf("ip-api: %s", r.Message)
	}
	return &r, nil
}

func clamp(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func yn(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func scoreIPAPI(r *IPAPI) SourceResult {
	s := 100
	if r.Proxy {
		s -= 45
	}
	if r.Hosting {
		s -= 35
	}
	return SourceResult{Name: "ip-api.com", OK: true, Score: clamp(s), Flags: map[string]string{
		"proxy": yn(r.Proxy), "hosting": yn(r.Hosting), "mobile": yn(r.Mobile), "isp": r.ISP, "as": r.AS,
	}}
}

func ipapiIs(ctx context.Context, c *http.Client, ip, key string) SourceResult {
	sr := SourceResult{Name: "ipapi.is", Flags: map[string]string{}}
	u := "https://api.ipapi.is/?q=" + ip
	if ip == "" {
		u = "https://api.ipapi.is/"
	}
	if key != "" {
		u += "&key=" + key
	}
	body, err := get(ctx, c, u)
	if err != nil {
		sr.Error = shortErr(err)
		return sr
	}
	var r struct {
		IsVPN        *bool           `json:"is_vpn"`
		IsProxy      bool            `json:"is_proxy"`
		IsTor        bool            `json:"is_tor"`
		IsDatacenter bool            `json:"is_datacenter"`
		IsAbuser     bool            `json:"is_abuser"`
		Error        string          `json:"error"`
		Company      json.RawMessage `json:"company"`
		ASN          json.RawMessage `json:"asn"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		sr.Error = "bad json"
		return sr
	}
	if r.Error != "" {
		sr.Error = r.Error
		return sr
	}
	var compName, compType, abuser string
	var cs string
	if json.Unmarshal(r.Company, &cs) == nil {
		compName = cs // anonymous tier: plain string
	} else {
		var co struct {
			Name        string `json:"name"`
			Type        string `json:"type"`
			AbuserScore string `json:"abuser_score"`
		}
		_ = json.Unmarshal(r.Company, &co)
		compName, compType, abuser = co.Name, co.Type, co.AbuserScore
	}
	sr.Flags["company"] = compName
	if r.IsVPN == nil {
		// Since 2026-09-01 the keyless tier has no detection flags: show ownership only, don't score.
		sr.Error = "keyless tier has no VPN/abuser flags - add a free ipapi.is key in Settings"
		return sr
	}
	s := 100
	if r.IsTor {
		s -= 50
	}
	if *r.IsVPN {
		s -= 30
	}
	if r.IsProxy {
		s -= 25
	}
	if r.IsDatacenter {
		s -= 20
	}
	if r.IsAbuser {
		s -= 30
	}
	// abuser_score looks like "0.0039 (Low)"
	if f := strings.Fields(abuser); len(f) > 0 {
		if v, err := strconv.ParseFloat(f[0], 64); err == nil {
			pen := int(v * 200)
			if pen > 30 {
				pen = 30
			}
			s -= pen
		}
	}
	sr.OK = true
	sr.Score = clamp(s)
	sr.Flags = map[string]string{
		"vpn": yn(*r.IsVPN), "proxy": yn(r.IsProxy), "tor": yn(r.IsTor), "datacenter": yn(r.IsDatacenter),
		"abuser": yn(r.IsAbuser), "company": compName, "company_type": compType, "abuser_score": abuser,
	}
	return sr
}

func proxyCheck(ctx context.Context, c *http.Client, ip, key string) SourceResult {
	sr := SourceResult{Name: "proxycheck.io", Flags: map[string]string{}}
	if ip == "" {
		sr.Error = "no exit ip"
		return sr
	}
	pu := "https://proxycheck.io/v2/" + ip + "?vpn=1&risk=1"
	if key != "" {
		pu += "&key=" + key
	}
	body, err := get(ctx, c, pu)
	if err != nil {
		sr.Error = shortErr(err)
		return sr
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		sr.Error = "bad json"
		return sr
	}
	var status string
	_ = json.Unmarshal(raw["status"], &status)
	entry, ok := raw[ip]
	if !ok {
		var msg string
		_ = json.Unmarshal(raw["message"], &msg)
		sr.Error = "status " + status + " " + msg
		return sr
	}
	var r struct {
		Proxy    string          `json:"proxy"`
		Type     string          `json:"type"`
		Risk     json.RawMessage `json:"risk"`
		Provider string          `json:"provider"`
	}
	_ = json.Unmarshal(entry, &r)
	risk := rawToInt(r.Risk)
	s := 100 - risk
	if strings.EqualFold(r.Proxy, "yes") && risk < 50 {
		s -= 25
	}
	sr.OK = true
	sr.Score = clamp(s)
	sr.Flags = map[string]string{"proxy": r.Proxy, "type": r.Type, "risk": strconv.Itoa(risk), "provider": r.Provider}
	return sr
}

// CheckFraud queries all sources through client (the proxy's own exit) and combines them.
// FraudKeys are optional free API keys.
type FraudKeys struct{ IpapiIs, ProxyCheck string }

func CheckFraud(ctx context.Context, c *http.Client, ip string, ipa *IPAPI, keys FraudKeys) *FraudInfo {
	var res [3]SourceResult
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		r := ipa
		if r == nil {
			var err error
			r, err = queryIPAPI(ctx, c)
			if err != nil {
				res[0] = SourceResult{Name: "ip-api.com", Error: shortErr(err)}
				return
			}
		}
		res[0] = scoreIPAPI(r)
	}()
	go func() { defer wg.Done(); res[1] = ipapiIs(ctx, c, ip, keys.IpapiIs) }()
	go func() { defer wg.Done(); res[2] = proxyCheck(ctx, c, ip, keys.ProxyCheck) }()
	wg.Wait()
	return combine(res[:])
}

// weights: ipapi.is is the most detailed, proxycheck risk is a good signal, ip-api is coarse.
var srcWeight = map[string]float64{"ip-api.com": 1.0, "ipapi.is": 1.3, "proxycheck.io": 1.2}

func combine(rs []SourceResult) *FraudInfo {
	fi := &FraudInfo{Detail: rs, Score: -1, Label: "Unknown"}
	var sum, w float64
	for _, r := range rs {
		if !r.OK {
			continue
		}
		fi.Sources++
		sum += float64(r.Score) * srcWeight[r.Name]
		w += srcWeight[r.Name]
	}
	if w == 0 {
		return fi
	}
	fi.Score = int(sum/w + 0.5)
	fi.Label = CleanLabel(fi.Score)
	return fi
}

// CleanLabel maps a score to its label.
func CleanLabel(s int) string {
	switch {
	case s < 0:
		return "Unknown"
	case s >= 70:
		return "Clean"
	case s >= 40:
		return "Medium"
	}
	return "Dirty"
}
