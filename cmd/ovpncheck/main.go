// ovpncheck: headless end-to-end check of the OpenVPN section.
//
//	go run ./cmd/ovpncheck -bin openvpn            # fetch + probe only
//	go run ./cmd/ovpncheck -bin openvpn -connect 3 # + connect (admin; no default route, safe on CI)
//
// It fetches VPN Gate + VPNBook, probes every server (handshake only), prints per-source stats and
// then tries to bring up a tunnel to the fastest few servers with the bundled openvpn.exe.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"time"

	"veepeeen/ovpn"
)

func main() {
	bin := flag.String("bin", "openvpn", "folder with openvpn(.exe), tapctl.exe and drivers/")
	connect := flag.Int("connect", 0, "try to connect to the N fastest servers (0 = probe only)")
	driver := flag.String("driver", "auto", "auto | dco")
	timeout := flag.Int("timeout", 3500, "probe timeout ms")
	badPass := flag.Bool("badpass", false, "use a wrong password (checks the AUTH_FAILED path)")
	only := flag.String("source", "", "connect only to this source (vpngate | vpnbook)")
	flag.Parse()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	t0 := time.Now()
	vg, via, n1, err := ovpn.FetchVPNGate(ctx, "")
	fmt.Printf("VPN Gate: %d servers via %s (%.1f MB) err=%v\n", len(vg), via, float64(n1)/1e6, err)
	vbd, via2, n2, err2 := ovpn.FetchVPNBook(ctx, "", nil)
	vb := ovpn.VPNBookProfiles(vbd)
	fmt.Printf("VPNBook: %d profiles via %s (%.1f KB) err=%v\n", len(vb), via2, float64(n2)/1e3, err2)
	all := append(vg, vb...)
	ps := make([]*ovpn.Profile, len(all))
	for i := range all {
		ps[i] = &all[i]
	}
	res := ovpn.ProbeAll(ctx, ps, 32, time.Duration(*timeout)*time.Millisecond, nil, nil)
	fmt.Printf("PROBE: %d/%d answered in %.1fs, %d bytes of probe traffic\n", res.OK, res.Total, res.Elapsed, res.Bytes)
	type st struct{ n, ok int }
	by := map[string]*st{}
	for _, p := range ps {
		k := p.Source + "/" + p.Proto
		if by[k] == nil {
			by[k] = &st{}
		}
		by[k].n++
		if p.OK {
			by[k].ok++
		}
	}
	for k, v := range by {
		fmt.Printf("  %-14s %3d/%3d\n", k, v.ok, v.n)
	}
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].OK && (!ps[j].OK || ps[i].RTT < ps[j].RTT) })
	if *connect <= 0 {
		fmt.Printf("done in %s\n", time.Since(t0).Round(time.Second))
		return
	}
	// alternate sources so both get a real connect attempt
	var picks []*ovpn.Profile
	seen := map[string]int{}
	for _, p := range ps {
		if *only != "" && p.Source != *only {
			continue
		}
		if p.OK && (*only != "" || seen[p.Source] < (*connect+1)/2) {
			picks = append(picks, p)
			seen[p.Source]++
		}
		if len(picks) >= *connect {
			break
		}
	}
	abs, _ := filepath.Abs(*bin)
	work, _ := os.MkdirTemp("", "ovpncheck-")
	defer os.RemoveAll(work)
	r := &ovpn.Runner{BinDir: abs, WorkDir: work, OnLog: func(l string) { fmt.Println("   ", l) }}
	fmt.Println("openvpn:", r.Version())
	okAny := false
	for _, p := range picks {
		if *badPass {
			p.Pass = "wrong-password"
		}
		fmt.Printf("CONNECT %s (%s %s:%d, probe %d ms)\n", p.Name, p.Proto, p.Host, p.Port, p.RTT)
		err := r.Connect(p, ovpn.Settings{Driver: *driver, TunnelDNS: false, LegacyTLS: true, NoRedirect: true})
		s := r.State()
		fmt.Printf("  -> state=%s driver=%s adapter=%q local=%s err=%v %s\n", s.State, s.Driver, s.Adapter, s.LocalIP, err, s.Error)
		if err == nil && s.State == "connected" {
			okAny = true
			time.Sleep(3 * time.Second)
			s = r.State()
			fmt.Printf("  -> bytes in=%d out=%d\n", s.TotalDown, s.TotalUp)
		}
		r.Disconnect()
		if okAny {
			break
		}
	}
	if !okAny {
		fmt.Println("RESULT: no tunnel came up")
		os.Exit(1)
	}
	fmt.Println("RESULT: tunnel OK")
}
