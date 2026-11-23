//go:build live

package vpncore

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"veepeeen/core"
)

func TestWarpDirect(t *testing.T) {
	ctx := context.Background()
	acc, err := core.RegisterWarp(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("acc v4=%s v6=%s peer=%s reserved=%v", acc.AddrV4, acc.AddrV6, acc.PeerPublic, acc.Reserved)
	for _, ep := range []string{"162.159.192.1:2408", "engage.cloudflareclient.com:2408", "162.159.193.10:500"} {
		ept := core.WarpEndpointForTest(acc, ep, "")
		cfg := map[string]any{
			"log":       map[string]any{"level": "debug"},
			"inbounds":  []any{map[string]any{"type": "mixed", "tag": "in", "listen": "127.0.0.1", "listen_port": 43999}},
			"endpoints": []any{ept},
			"outbounds": []any{map[string]any{"type": "direct", "tag": "direct"}},
			"route":     map[string]any{"final": "warp", "default_domain_resolver": "local"},
			"dns":       map[string]any{"servers": []any{map[string]any{"type": "local", "tag": "local"}}},
		}
		e := testEngine(t)
		inst, err := e.Start(cfg, 0, "", func(l string) {
			if len(l) < 200 {
				t.Log(l)
			}
		})
		if err != nil || inst.WaitReady(ctx, 3*time.Second) != nil {
			t.Fatalf("start: %v %v", err, inst.WaitReady(ctx, time.Second))
		}
		u, _ := url.Parse("http://127.0.0.1:43999")
		cl := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(u)}, Timeout: 12 * time.Second}
		resp, err := cl.Get("https://www.cloudflare.com/cdn-cgi/trace")
		if err != nil {
			t.Logf("%s: FAIL %v", ep, err)
		} else {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			t.Logf("%s: OK\n%s", ep, b)
		}
		inst.Stop()
	}
}
