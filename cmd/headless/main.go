// Headless harness: fetch default subs -> parse -> stage 1..4 -> generate connect configs and `sing-box check` them.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"veepeeen/core"
)

func main() {
	sb := flag.String("singbox", "sing-box", "path to sing-box binary")
	limit := flag.Int("limit", 0, "test at most N parsed nodes (0 = all)")
	out := flag.String("out", "headless-report.json", "write JSON report here")
	noDeep := flag.Bool("nodeep", false, "skip stage 3/4")
	tunnelDNS := flag.Bool("tunneldns", true, "in-app (tunnel) DNS on/off")
	inFlight := flag.Int("inflight", 0, "override InFlight (0 = default)")
	speedN := flag.Int("speedn", 10, "on-demand speed test for the top N after the run (0 = skip)")
	testURL := flag.String("testurl", "", "override test URL")
	flag.Parse()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	work, _ := os.MkdirTemp("", "veepeeen-")
	defer os.RemoveAll(work)
	s := &core.SingBox{Bin: *sb, WorkDir: work}
	fmt.Println("sing-box:", s.Version())

	t0 := time.Now()
	subs := core.DefaultSubscriptions()
	res := core.FetchAll(ctx, subs, "", func(i int, r core.FetchResult) {
		if r.Err != nil {
			fmt.Printf("  fetch FAIL %s: %v\n", subs[i].Name, r.Err)
		} else {
			fmt.Printf("  fetch ok   %-48s %5d links via %s\n", subs[i].Name, len(r.Links), r.Via)
		}
	})
	var links []string
	var srcs []core.SourceLinks
	var fetched int64
	for i, r := range res {
		links = append(links, r.Links...)
		fetched += r.Bytes
		if subs[i].Enabled {
			srcs = append(srcs, core.SourceLinks{Name: subs[i].Name, Links: r.Links})
		}
	}
	fmt.Printf("FETCH: %d links from %d subs in %s\n", len(links), countOK(res), time.Since(t0).Round(time.Millisecond))

	nodes, st, perSub := core.ParseSources(srcs)
	fmt.Printf("PARSE: %d lines -> %d unique nodes, %d duplicates\n", st.Lines, st.Parsed, st.Duplicates)
	type kv struct {
		k string
		v int
	}
	var un []kv
	for k, v := range st.Unsupported {
		un = append(un, kv{k, v})
	}
	sort.Slice(un, func(i, j int) bool { return un[i].v > un[j].v })
	for _, x := range un {
		fmt.Printf("  skipped %-28s %d\n", x.k, x.v)
	}
	protos := map[string]int{}
	for _, n := range nodes {
		protos[n.Proto]++
	}
	fmt.Println("  by protocol:", protos)
	if *limit > 0 && len(nodes) > *limit {
		nodes = nodes[:*limit]
	}

	settings := core.DefaultSettings()
	settings.TunnelDNS = *tunnelDNS
	if *inFlight > 0 {
		settings.InFlight = *inFlight
	}
	if *testURL != "" {
		settings.TestURL = *testURL
	}
	fmt.Printf("SETTINGS: tunnelDNS=%v inFlight=%d parallelBatches=%d batch=%d warm=%d testURL=%s confirm=%s maxDeep=%d speedSample=%dKB\n",
		settings.TunnelDNS, settings.InFlight, settings.ParallelBatches, settings.BatchSize, settings.Rounds, settings.TestURL, settings.ConfirmURL,
		settings.MaxDeep, settings.SpeedBytes/1024)
	meter := &core.Meter{}
	meter.AddPayload(fetched)
	last := map[string]string{}
	tester := &core.Tester{SB: s, S: settings, Meter: meter,
		Emit: func(p core.Progress) {
			line := fmt.Sprintf("  [%s] %d/%d alive=%d %.1fs %s", p.Stage, p.Done, p.Total, p.Alive, p.Elapsed, p.Message)
			if p.Done == p.Total || last[p.Stage] == "" {
				fmt.Println(line)
			}
			last[p.Stage] = line
		},
		Log: func(l string) {
			if strings.HasPrefix(l, "Stage") {
				fmt.Println("LOG:", l)
			}
		},
	}
	if *noDeep {
		tester.S.MaxDeep = 1 << 30
		tester.S.FraudCheck = false
	}
	tStart := time.Now()
	results, sc := tester.Run(ctx, nodes)
	fmt.Printf("\nSTAGE1: %d/%d alive (%s)\nSTAGE2: %d working, %d rejected by sing-box check (%s)\nSTAGE3/4: %d with exit IP, %d clean-scored (%s)\nTOTAL test time: %s\n",
		sc.Stage1Alive, sc.Input, sc.Stage1Time.Round(time.Millisecond), sc.Stage2Work, sc.Invalid, sc.Stage2Time.Round(time.Millisecond),
		sc.Stage3Exit, sc.Fraud, sc.Stage3Time.Round(time.Millisecond),
		time.Since(tStart).Round(time.Millisecond))
	fmt.Printf("DATA: ~%s this run (exact payload %s incl. %s subscription bodies; %d tunnels carried data)\n",
		core.FmtMB(sc.Bytes), core.FmtMB(sc.PayloadBytes), core.FmtMB(fetched), sc.Tunnels)
	var warm, cold, reusedAll []int
	labels := map[string]int{}
	for _, r := range results {
		warm = append(warm, r.Delay)
		cold = append(cold, r.ColdMs)
		if r.Reused == len(r.Delays) {
			reusedAll = append(reusedAll, 1)
		}
		if r.CleanLabel != "" {
			labels[r.CleanLabel]++
		}
	}
	fmt.Printf("LATENCY (working=%d): warm p10/median/p90 = %s   cold p10/median/p90 = %s   all-warm-reused %d/%d\n",
		len(results), pct(warm), pct(cold), len(reusedAll), len(results))
	fmt.Println("CLEAN labels:", labels)
	stats := core.ComputeSubStats(perSub, sc.AliveIDs, results, time.Now().Unix())
	fmt.Printf("\nPER-SUBSCRIPTION (servers in several subs count for each):\n  %-48s %6s %6s %6s %7s %6s %5s %5s %5s\n", "source", "links", "parsed", "TCP", "working", "rate", "clean", "med", "dirty")
	for _, p := range perSub {
		x := stats[p.Name]
		fmt.Printf("  %-48.48s %6d %6d %6d %7d %5.1f%% %5d %5d %5d\n", p.Name, x.Links, x.Parsed, x.Alive, x.Working, x.Rate, x.Clean, x.Medium, x.Dirty)
	}
	multi := 0
	for _, n := range nodes {
		if len(n.Sources) > 1 {
			multi++
		}
	}
	fmt.Printf("  (%d servers appear in more than one subscription)\n", multi)
	if *speedN > 0 && len(results) > 0 {
		top := results
		if len(top) > *speedN {
			top = top[:*speedN]
		}
		m := &core.Meter{}
		st0 := time.Now()
		est := int64(len(top)) * int64(settings.SpeedBytes+core.SpeedOverheadEstimate)
		err := core.SpeedBatch(ctx, s, top, settings, m, nil)
		ok := 0
		for _, r := range top {
			if r.SpeedTested && r.SpeedErr == "" {
				ok++
			}
		}
		fmt.Printf("SPEED (on demand, top %d, parallel 2): %d ok in %s, used ~%s (UI pre-estimate ~%s) err=%v\n",
			len(top), ok, time.Since(st0).Round(time.Millisecond), core.FmtMB(m.Total()), core.FmtMB(est), err)
		// cancellation check
		cctx, ccancel := context.WithTimeout(ctx, 300*time.Millisecond)
		m2 := &core.Meter{}
		t1 := time.Now()
		cp := make([]*core.Result, len(top))
		for i, r := range top {
			c := *r
			c.SpeedTested = false
			cp[i] = &c
		}
		err = core.SpeedBatch(cctx, s, cp, settings, m2, nil)
		ccancel()
		fmt.Printf("SPEED cancel check: returned %v after %s\n", err, time.Since(t1).Round(time.Millisecond))
	}

	fmt.Println("\nTop results:")
	for i, r := range results {
		if i >= 25 {
			break
		}
		sp := "     —"
		if r.SpeedTested {
			sp = fmt.Sprintf("%6.0f", r.SpeedKBps)
		}
		fmt.Printf("  %-9s warm %4dms cold %4dms %-2s %-15s %-24.24s speed=%sKB/s clean=%3d %-7s %s\n", r.Proto, r.Delay, r.ColdMs, r.CC, r.ExitIP, r.ISP, sp, r.Clean, r.CleanLabel, trunc(r.Name, 26))
	}
	if len(results) > 0 {
		best := results[0]
		if best.Fraud != nil {
			b, _ := json.MarshalIndent(best.Fraud, "  ", " ")
			fmt.Println("\nFraud detail for best:\n ", string(b))
		}
		for _, dns := range []bool{true, false} {
			for _, mode := range []string{"tun", "proxy"} {
				cfg := core.ConnectConfig(best.Outbound, core.ConnectOptions{Mode: mode, Port: 10809, APIPort: 9090, Secret: "x", TunnelDNS: dns,
					RemoteDNS: "1.1.1.1", ServerIPs: []string{"203.0.113.7"}, SelfExe: []string{"VeePeeEn.exe", "sing-box.exe"}})
				err := s.Check(ctx, cfg)
				fmt.Printf("CONNECT CONFIG (%s, tunnelDNS=%v) sing-box check: %v\n", mode, dns, okErr(err))
				b, _ := json.MarshalIndent(cfg, "", "  ")
				_ = os.WriteFile(filepath.Join(filepath.Dir(*out), fmt.Sprintf("connect-%s-dns%v.sample.json", mode, dns)), b, 0o644)
			}
		}
		// one working server per protocol/transport/security shape (+ the top 20), in each connect combination
		var sample []*core.Result
		seen := map[string]bool{}
		for i, r := range results {
			tl, _ := r.Outbound["tls"].(map[string]any)
			_, reality := tl["reality"]
			tr, _ := r.Outbound["transport"].(map[string]any)
			k := fmt.Sprint(r.Proto, tr["type"], tl["enabled"], reality, r.Outbound["flow"])
			if i < 20 || !seen[k] {
				sample = append(sample, r)
			}
			seen[k] = true
		}
		bad := 0
		for _, dns := range []bool{true, false} {
			for _, mode := range []string{"tun", "proxy"} {
				for _, r := range sample {
					cfg := core.ConnectConfig(r.Outbound, core.ConnectOptions{Mode: mode, Port: 10809, APIPort: 9090, Secret: "x", TunnelDNS: dns,
						RemoteDNS: "1.1.1.1", SelfExe: []string{"VeePeeEn.exe", "sing-box.exe"}})
					if err := s.Check(ctx, cfg); err != nil {
						bad++
						fmt.Printf("  check FAIL %s %s dns=%v: %v\n", r.Name, mode, dns, err)
					}
				}
			}
		}
		fmt.Printf("CONNECT CONFIGS for %d working servers (%d distinct shapes) x {tun,proxy} x {dns on,off}: %d failed sing-box check\n", len(sample), len(seen), bad)
	}
	b, _ := json.MarshalIndent(map[string]any{"counts": sc, "parse": st, "results": results}, "", " ")
	_ = os.WriteFile(*out, b, 0o644)
}

func pct(v []int) string {
	if len(v) == 0 {
		return "-"
	}
	s := append([]int{}, v...)
	sort.Ints(s)
	at := func(p float64) int { return s[int(p*float64(len(s)-1))] }
	return fmt.Sprintf("%d/%d/%d ms", at(0.1), at(0.5), at(0.9))
}

func okErr(err error) string {
	if err == nil {
		return "OK"
	}
	return "FAIL " + err.Error()
}

func countOK(r []core.FetchResult) int {
	n := 0
	for _, x := range r {
		if x.Err == nil && len(x.Links) > 0 {
			n++
		}
	}
	return n
}

func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
