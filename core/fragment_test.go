package core

import "testing"

func TestApplyFragment(t *testing.T) {
	SetTLSFragment(true)
	defer SetTLSFragment(false)
	shared := map[string]any{"enabled": true, "server_name": "a.com"}
	ob := map[string]any{"type": "vless", "tls": shared}
	applyFragment(ob)
	if ob["tls"].(map[string]any)["fragment"] != true || shared["fragment"] != nil {
		t.Fatalf("tls not fragmented or shared map mutated: %v %v", ob, shared)
	}
	re := map[string]any{"type": "vless", "tls": map[string]any{"enabled": true, "reality": map[string]any{"enabled": true}}}
	applyFragment(re)
	if re["tls"].(map[string]any)["fragment"] != nil {
		t.Fatal("reality must not be fragmented")
	}
	hy := map[string]any{"type": "hysteria2", "tls": map[string]any{"enabled": true}}
	applyFragment(hy)
	if hy["tls"].(map[string]any)["fragment"] != nil {
		t.Fatal("hysteria2 must not be fragmented")
	}
}
