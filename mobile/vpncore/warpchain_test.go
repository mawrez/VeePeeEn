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

// WARP chained through a local proxy known to relay UDP: proves the detour mechanism itself.
func TestWarpChainLocal(t *testing.T) {
	ctx := context.Background()
	acc, err := core.RegisterWarp(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	relays := map[string][2]map[string]any{
		"socks": {
			{"type": "socks", "tag": "in", "listen": "127.0.0.1", "listen_port": 44001},
			{"type": "socks", "tag": "proxy", "server": "127.0.0.1", "server_port": 44001},
		},
		"shadowsocks": {
			{"type": "shadowsocks", "tag": "in", "listen": "127.0.0.1", "listen_port": 44002, "method": "aes-128-gcm", "password": "testtesttest"},
			{"type": "shadowsocks", "tag": "proxy", "server": "127.0.0.1", "server_port": 44002, "method": "aes-128-gcm", "password": "testtesttest"},
		},
	}
	for name, pair := range relays {
		srv := map[string]any{
			"log":       map[string]any{"level": "trace"},
			"inbounds":  []any{pair[0]},
			"outbounds": []any{map[string]any{"type": "direct", "tag": "direct"}},
		}
		e := testEngine(t)
		s, _ := e.Start(srv, 0, "", func(l string) {})
		if err := s.WaitReady(ctx, time.Second); err != nil {
			t.Fatal(err)
		}
		cli := map[string]any{
			"log":       map[string]any{"level": "info"},
			"inbounds":  []any{map[string]any{"type": "mixed", "tag": "m", "listen": "127.0.0.1", "listen_port": 43999}},
			"endpoints": []any{core.WarpEndpointForTest(acc, "", "proxy")},
			"outbounds": []any{pair[1]},
			"route":     map[string]any{"final": "warp", "default_domain_resolver": "local"},
			"dns":       map[string]any{"servers": []any{map[string]any{"type": "local", "tag": "local"}}},
		}
		c, _ := testEngine(t).Start(cli, 0, "", func(l string) {
			if strings.Contains(l, "ERROR") || strings.Contains(l, "packet") {
				t.Log(l)
			}
		})
		if err := c.WaitReady(ctx, time.Second); err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse("http://127.0.0.1:43999")
		cl := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(u)}, Timeout: 12 * time.Second}
		resp, err := cl.Get("https://www.cloudflare.com/cdn-cgi/trace")
		if err != nil {
			t.Logf("%s chain: FAIL %v", name, err)
		} else {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			t.Logf("%s chain: OK warp line: %v", name, strings.Contains(string(b), "warp=on"))
		}
		c.Stop()
		s.Stop()
	}
}
