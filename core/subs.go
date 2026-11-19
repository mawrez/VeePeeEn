package core

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Subscription is one subscription URL.
type Subscription struct {
	URL         string   `json:"url"`
	Name        string   `json:"name"`
	Enabled     bool     `json:"enabled"`
	LastCount   int      `json:"lastCount"`
	LastFetched int64    `json:"lastFetched"`
	LastError   string   `json:"lastError"`
	LastVia     string   `json:"lastVia"`
	Stats       *SubStat `json:"stats,omitempty"` // outcome of the last full test run
}

// DefaultSubscriptions are preloaded on first run.
func DefaultSubscriptions() []Subscription {
	mk := func(u, n string, en bool) Subscription { return Subscription{URL: u, Name: n, Enabled: en} }
	return []Subscription{
		mk("https://raw.githubusercontent.com/iampedii/whitedns-sub/refs/heads/main/base64.txt", "WhiteDNS (iampedii)", true),
		mk("https://raw.githubusercontent.com/morpheusadam/v2ray-config/main/subs/bundles/iran.txt", "Morpheus Iran bundle (REALITY/Vision/Hy2/TUIC)", true),
		mk("https://raw.githubusercontent.com/0xRadikal/Free-v2ray-Configs/main/verified/configs_base64.txt", "0xRadikal verified", true),
		mk("https://raw.githubusercontent.com/V2HUBIR/V2HUBIR-Free-V2Ray-Configs-free-Sub/main/sub_base64.txt", "V2HUBIR (Iran-tested)", true),
		mk("https://raw.githubusercontent.com/drmikecrypto/PulseConfigs/main/verified/configs_base64.txt", "PulseConfigs verified", true),
		mk("https://raw.githubusercontent.com/3000S-HTTP/sNSub/main/output/best59_base64.txt", "sNSub best59", true),
		mk("https://raw.githubusercontent.com/barry-far/V2ray-config/main/All_Configs_base64_Sub.txt", "barry-far ALL (huge)", false),
		mk("https://raw.githubusercontent.com/MatinGhanbari/v2ray-configs/main/subscriptions/v2ray/all_sub.txt", "MatinGhanbari ALL (huge)", false),
	}
}

// JsDelivrMirror converts a raw.githubusercontent.com URL into its jsDelivr equivalent ("" if not GitHub raw).
func JsDelivrMirror(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Host, "raw.githubusercontent.com") {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 4 {
		return ""
	}
	owner, repo := parts[0], parts[1]
	rest := parts[2:]
	branch := rest[0]
	if len(rest) >= 4 && rest[0] == "refs" && (rest[1] == "heads" || rest[1] == "tags") {
		branch = rest[2]
		rest = rest[3:]
	} else {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return ""
	}
	return fmt.Sprintf("https://cdn.jsdelivr.net/gh/%s/%s@%s/%s", owner, repo, branch, strings.Join(rest, "/"))
}

func httpClient(proxy string, timeout time.Duration) *http.Client {
	tr := &http.Transport{Proxy: nil, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second}
	if proxy != "" {
		if pu, err := url.Parse(proxy); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	return &http.Client{Transport: tr, Timeout: timeout}
}

func get(ctx context.Context, c *http.Client, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "VeePeeEn/1.0 (sing-box)")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 64<<20))
}

// FetchResult is the outcome of fetching one subscription.
type FetchResult struct {
	URL   string
	Links []string
	Via   string
	Err   error
	Bytes int64 // body bytes downloaded (all attempts)
}

// FetchSubscription tries: direct -> via connected proxy (if any) -> jsDelivr mirror (direct, then proxy).
func FetchSubscription(ctx context.Context, rawURL, proxy string) FetchResult {
	type attempt struct{ label, url, proxy string }
	var atts []attempt
	atts = append(atts, attempt{"direct", rawURL, ""})
	if proxy != "" {
		atts = append(atts, attempt{"proxy", rawURL, proxy})
	}
	if m := JsDelivrMirror(rawURL); m != "" {
		atts = append(atts, attempt{"jsdelivr", m, ""})
		if proxy != "" {
			atts = append(atts, attempt{"jsdelivr+proxy", m, proxy})
		}
	}
	var errs []string
	var nbytes int64
	for _, a := range atts {
		if ctx.Err() != nil {
			return FetchResult{URL: rawURL, Err: ctx.Err()}
		}
		timeout := 20 * time.Second
		if a.label == "direct" {
			timeout = 12 * time.Second
		}
		body, err := get(ctx, httpClient(a.proxy, timeout), a.url)
		nbytes += int64(len(body)) + 6000 // + TLS handshake / headers estimate
		if err == nil {
			links := DecodeSubscription(body)
			if len(links) > 0 {
				return FetchResult{URL: rawURL, Links: links, Via: a.label, Bytes: nbytes}
			}
			err = fmt.Errorf("no links in response")
		}
		errs = append(errs, a.label+": "+shortErr(err))
	}
	return FetchResult{URL: rawURL, Err: fmt.Errorf("%s", strings.Join(errs, "; ")), Bytes: nbytes}
}

func shortErr(err error) string {
	s := err.Error()
	if len(s) > 120 {
		s = s[:120] + "…"
	}
	return s
}

// FetchAll fetches enabled subscriptions concurrently.
func FetchAll(ctx context.Context, subs []Subscription, proxy string, onDone func(i int, r FetchResult)) []FetchResult {
	res := make([]FetchResult, len(subs))
	var wg sync.WaitGroup
	for i, s := range subs {
		if !s.Enabled {
			continue
		}
		wg.Add(1)
		go func(i int, s Subscription) {
			defer wg.Done()
			res[i] = FetchSubscription(ctx, s.URL, proxy)
			if onDone != nil {
				onDone(i, res[i])
			}
		}(i, s)
	}
	wg.Wait()
	return res
}
