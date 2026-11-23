//go:build live

package core

import (
	"context"
	"testing"
	"time"
)

func TestLiveScan(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	r := ScanCleanIPs(ctx, 40, nil, nil, 16, nil)
	t.Logf("found %d: %+v", len(r), r[:min(5, len(r))])
}

func TestLiveWarp(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	a, err := RegisterWarp(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %s %v %s", a.AddrV4, a.AddrV6, a.Reserved, a.Endpoint)
}
