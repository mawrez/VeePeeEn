//go:build live

package vpncore

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"veepeeen/core"
)

// In-process client chained through an external socks relay on 127.0.0.1:44011.
func TestWarpChainExternal(t *testing.T) {
	ctx := context.Background()
	acc, err := core.RegisterWarp(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	cli := map[string]any{
		"log":       map[string]any{"level": "info"},
		"inbounds":  []any{map[string]any{"type": "mixed", "tag": "m", "listen": "127.0.0.1", "listen_port": 43997}},
		"endpoints": []any{core.WarpEndpointForTest(acc, "", "proxy")},
		"outbounds": []any{map[string]any{"type": "socks", "tag": "proxy", "server": "127.0.0.1", "server_port": 44011}},
		"route":     map[string]any{"final": "warp", "default_domain_resolver": "local"},
		"dns":       map[string]any{"servers": []any{map[string]any{"type": "local", "tag": "local"}}},
	}
	c, _ := testEngine(t).Start(cli, 0, "", func(l string) {})
	if err := c.WaitReady(ctx, time.Second); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	u, _ := url.Parse("http://127.0.0.1:43997")
	cl := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(u)}, Timeout: 12 * time.Second}
	resp, err := cl.Get("https://www.cloudflare.com/cdn-cgi/trace")
	if err != nil {
		t.Fatalf("FAIL %v", err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	t.Logf("OK warp=on: %v", strings.Contains(string(b), "warp=on"))
}
