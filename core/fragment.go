package core

import "sync/atomic"

// TLS fragment: splits the TLS ClientHello into small TCP segments so SNI-matching DPI
// (common in Iran) can't read the server name from one packet. Costs a few ms per handshake,
// no throughput change. Only plain TLS outbounds (not REALITY, not QUIC-based protocols).
var tlsFragment atomic.Bool

// SetTLSFragment switches fragmenting on/off for every outbound built from now on.
func SetTLSFragment(on bool) { tlsFragment.Store(on) }

// applyFragment marks the outbound's TLS block for fragmenting when the setting is on.
// The map is modified in place; tls blocks are copied first so shared node data stays clean.
func applyFragment(ob map[string]any) {
	if !tlsFragment.Load() || ob == nil {
		return
	}
	switch ob["type"] {
	case "hysteria", "hysteria2", "tuic", "wireguard", "shadowsocks", "socks", "http", "direct":
		return
	}
	t, ok := ob["tls"].(map[string]any)
	if !ok || t["enabled"] != true {
		return
	}
	if r, ok := t["reality"].(map[string]any); ok && r["enabled"] == true {
		return
	}
	c := make(map[string]any, len(t)+1)
	for k, v := range t {
		c[k] = v
	}
	c["fragment"] = true
	ob["tls"] = c
}
