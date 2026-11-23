package core

// Auto-failover. The live config holds the chosen server (p0) plus the best tested backups
// (p1..pN) behind a sing-box selector called "proxy". A watchdog checks the active server through the
// clash API; when it stops answering twice in a row it measures the backups and switches the selector
// to the fastest one that answers. Switching is live: no restart, the VPN interface stays up.
// Health checks are skipped while download traffic is flowing (traffic proves the server works),
// so an active connection costs no extra data.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func clashAPIBody(ctx context.Context, port int, secret, method, path string, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req, err := http.NewRequestWithContext(ctx, method, fmt.Sprintf("http://127.0.0.1:%d%s", port, path), rd)
	if err != nil {
		return nil, err
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return apiClient.Do(req)
}

// clashSelect switches a selector outbound to member.
func clashSelect(ctx context.Context, port int, secret, selector, member string) error {
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	resp, err := clashAPIBody(c, port, secret, "PUT", "/proxies/"+selector, map[string]string{"name": member})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("select %s/%s: %d %s", selector, member, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// clashDelay measures one outbound of a running instance (clash API /proxies/{tag}/delay).
func clashDelay(ctx context.Context, port int, secret, tag, testURL string, timeoutMs int) (int, error) {
	p := &Proc{APIPort: port, Secret: secret}
	return p.Delay(ctx, tag, testURL, timeoutMs)
}

func (c *Connector) watchdog(ctx context.Context, gen, apiPort int, secret string, chosen *Result, backups []*Result, s Settings, lastDown *atomic.Int64) {
	members := append([]*Result{chosen}, backups...)
	active := 0
	failures := 0
	interval := time.Duration(s.FailoverCheckSec) * time.Second
	alive := func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.gen == gen && ctx.Err() == nil
	}
	for {
		wait := interval
		if failures > 0 {
			wait = 4 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if !alive() {
			return
		}
		if failures == 0 && time.Now().Unix()-lastDown.Load() < int64(s.FailoverCheckSec) {
			continue // traffic is flowing: the server works, no probe needed
		}
		tag := fmt.Sprintf("p%d", active)
		if _, err := clashDelay(ctx, apiPort, secret, tag, s.TestURL, s.DelayTimeoutMs); err == nil {
			failures = 0
			continue
		}
		failures++
		if failures < 2 {
			continue
		}
		// active server is down: measure every other member at once, take the fastest
		c.logf("failover: %s stopped answering, checking %d backups", members[active].Name, len(members)-1)
		type res struct{ i, ms int }
		var wg sync.WaitGroup
		var mu sync.Mutex
		best := res{-1, 1 << 30}
		for i := range members {
			if i == active {
				continue
			}
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				ms, err := clashDelay(ctx, apiPort, secret, fmt.Sprintf("p%d", i), s.TestURL, s.DelayTimeoutMs)
				if err != nil {
					return
				}
				mu.Lock()
				if ms < best.ms {
					best = res{i, ms}
				}
				mu.Unlock()
			}(i)
		}
		wg.Wait()
		if !alive() {
			return
		}
		if best.i < 0 {
			c.logf("failover: no backup answers either; will keep checking")
			failures = 1 // retry soon
			continue
		}
		if err := clashSelect(ctx, apiPort, secret, "proxy", fmt.Sprintf("p%d", best.i)); err != nil {
			c.logf("failover: switch failed: %v", err)
			continue
		}
		from := members[active]
		active, failures = best.i, 0
		m := members[active]
		c.logf("failover: switched from %s to %s (%d ms)", from.Name, m.Name, best.ms)
		c.push(func(st *ConnState) {
			st.ServerID, st.ServerName, st.Proto, st.CC = m.ID, m.Name, m.Proto, m.CC
			st.Latency, st.ColdLatency, st.ExitIP, st.ExitCC = best.ms, 0, "", ""
			st.Switches++
			st.CleanIP = ""
			if m.OrigServer != "" {
				st.CleanIP = m.Server
			}
			st.Note = fmt.Sprintf("Switched automatically from %s, which stopped answering.", from.Name)
		})
		go func() {
			cl := proxyClient(nil, s.Port, 0, 8*time.Second)
			defer closeClient(cl)
			if ip, cc, err := cfTrace(ctx, cl); err == nil && alive() {
				c.push(func(st *ConnState) { st.ExitIP, st.ExitCC = ip, cc })
			}
		}()
	}
}
