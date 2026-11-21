package ovpn

import (
	"context"
	"os"
	"sort"
	"testing"
	"time"
)

// LIVE=1 go test ./ovpn -run TestLive -v   (network: fetches the real lists and probes them)
func TestLiveSources(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	ctx := context.Background()
	vg, via, n, err := FetchVPNGate(ctx, "")
	t.Logf("VPN Gate: %d servers via %s (%d bytes) err=%v", len(vg), via, n, err)
	vbd, via2, n2, err2 := FetchVPNBook(ctx, "", nil)
	vb := VPNBookProfiles(vbd)
	t.Logf("VPNBook: %d profiles via %s (%d bytes) err=%v pass=%q", len(vb), via2, n2, err2, func() string {
		if vbd != nil {
			return vbd.Password
		}
		return ""
	}())
	all := append(vg, vb...)
	ps := make([]*Profile, len(all))
	for i := range all {
		ps[i] = &all[i]
	}
	res := ProbeAll(ctx, ps, 32, 4*time.Second, nil, nil)
	t.Logf("probe: %d/%d ok, %d bytes, %.1fs", res.OK, res.Total, res.Bytes, res.Elapsed)
	sort.Slice(ps, func(i, j int) bool { return ps[i].OK && (!ps[j].OK || ps[i].RTT < ps[j].RTT) })
	bySrc := map[string][2]int{}
	errs := map[string]int{}
	for _, p := range ps {
		v := bySrc[p.Source+"/"+p.Proto]
		v[0]++
		if p.OK {
			v[1]++
		} else {
			errs[p.Err]++
		}
		bySrc[p.Source+"/"+p.Proto] = v
	}
	t.Logf("by source/proto [total ok]: %v", bySrc)
	t.Logf("errors: %v", errs)
	for i, p := range ps {
		if i >= 12 {
			break
		}
		t.Logf("  %-40s %s %s:%d ok=%v rtt=%d tcp=%d %s", p.Name, p.CC, p.Proto, p.Port, p.OK, p.RTT, p.TCPMs, p.Err)
	}
}

func TestLiveMirrors(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	for _, m := range vpnGateMirrors {
		var n int
		_, nb, err := tryAll(context.Background(), []attempt{m}, 16<<20, func(b []byte) error {
			ps, err := ParseVPNGateCSV(b)
			n = len(ps)
			return err
		})
		t.Logf("%-16s %3d servers %7d bytes err=%v", m.label, n, nb, err)
		if err != nil {
			t.Errorf("mirror %s failed", m.label)
		}
	}
}
