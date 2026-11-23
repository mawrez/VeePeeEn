package core

// WARP chaining: a Cloudflare WARP WireGuard tunnel carried *inside* the selected v2ray server
// (sing-box wireguard endpoint with detour = the proxy). Websites then see a Cloudflare egress IP
// instead of the free server's (often flagged) IP. The free server must relay UDP for this to work.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// WarpAccount is a WireGuard identity for WARP (registered by the app or imported from a .conf).
type WarpAccount struct {
	PrivateKey string `json:"privateKey"`
	PeerPublic string `json:"peerPublic"`
	AddrV4     string `json:"addrV4"`             // e.g. 172.16.0.2
	AddrV6     string `json:"addrV6,omitempty"`   // e.g. 2606:4700:110:...
	Reserved   []int  `json:"reserved,omitempty"` // 3 bytes from client_id
	Endpoint   string `json:"endpoint,omitempty"` // host:port given by the account / .conf
	Source     string `json:"source"`             // registered | imported
	ID         string `json:"id,omitempty"`
	CreatedAt  int64  `json:"createdAt"`
}

// WarpFile is where the account lives in the data dir.
const WarpFile = "warp.json"

// DefaultWarpEndpoint is a Cloudflare WARP anycast endpoint. Reached from the proxy server, not
// from the user's network, so Iran's blocking of WARP endpoints does not matter here.
const DefaultWarpEndpoint = "162.159.192.1:2408"

const warpPeerPublic = "bmXOC+F1FxEMF9dyiK2H5/1SUtzH0JuVo51h2wPfgyo="

// Valid reports whether the account has what the tunnel needs.
func (w *WarpAccount) Valid() bool {
	return w != nil && w.PrivateKey != "" && w.PeerPublic != "" && w.AddrV4 != ""
}

// RegisterWarp creates a free WARP account. proxyURL ("" = direct) is used when Cloudflare's
// API is blocked on the user's network (e.g. register through the live VeePeeEn connection).
func RegisterWarp(ctx context.Context, proxyURL string) (*WarpAccount, error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	pub := base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes())
	body, _ := json.Marshal(map[string]any{
		"install_id": "", "fcm_token": "", "tos": time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		"key": pub, "type": "Android", "model": "PC", "locale": "en_US", "warp_enabled": true,
	})
	tr := &http.Transport{Proxy: nil, TLSHandshakeTimeout: 10 * time.Second}
	if proxyURL != "" {
		u, err := url.Parse(proxyURL)
		if err != nil {
			return nil, err
		}
		tr.Proxy = http.ProxyURL(u)
	}
	cl := &http.Client{Transport: tr, Timeout: 20 * time.Second}
	defer tr.CloseIdleConnections()
	req, _ := http.NewRequestWithContext(ctx, "POST", "https://api.cloudflareclient.com/v0a2158/reg", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("User-Agent", "okhttp/3.12.1")
	req.Header.Set("CF-Client-Version", "a-6.11-2223")
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("cloudflare answered %d: %s", resp.StatusCode, firstLine(strings.TrimSpace(string(rb))))
	}
	var r struct {
		ID     string `json:"id"`
		Config struct {
			ClientID string `json:"client_id"`
			Peers    []struct {
				PublicKey string `json:"public_key"`
				Endpoint  struct {
					Host string `json:"host"`
					V4   string `json:"v4"`
				} `json:"endpoint"`
			} `json:"peers"`
			Interface struct {
				Addresses struct {
					V4 string `json:"v4"`
					V6 string `json:"v6"`
				} `json:"addresses"`
			} `json:"interface"`
		} `json:"config"`
	}
	if err := json.Unmarshal(rb, &r); err != nil {
		return nil, fmt.Errorf("bad answer from cloudflare: %v", err)
	}
	acc := &WarpAccount{
		PrivateKey: base64.StdEncoding.EncodeToString(priv.Bytes()),
		PeerPublic: warpPeerPublic,
		AddrV4:     r.Config.Interface.Addresses.V4,
		AddrV6:     r.Config.Interface.Addresses.V6,
		Source:     "registered",
		ID:         r.ID,
		CreatedAt:  time.Now().Unix(),
	}
	if len(r.Config.Peers) > 0 {
		if r.Config.Peers[0].PublicKey != "" {
			acc.PeerPublic = r.Config.Peers[0].PublicKey
		}
		acc.Endpoint = r.Config.Peers[0].Endpoint.Host
	}
	if b, err := base64.StdEncoding.DecodeString(r.Config.ClientID); err == nil && len(b) >= 3 {
		acc.Reserved = []int{int(b[0]), int(b[1]), int(b[2])}
	}
	if !acc.Valid() {
		return nil, fmt.Errorf("cloudflare answer is missing the tunnel address")
	}
	return acc, nil
}

// ParseWireGuardConf imports a WireGuard / WARP .conf (wgcf, warp-plus, a WARP+ key generator...).
func ParseWireGuardConf(text string) (*WarpAccount, error) {
	acc := &WarpAccount{Source: "imported", CreatedAt: time.Now().Unix()}
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "[") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		switch k {
		case "privatekey":
			acc.PrivateKey = v
		case "publickey":
			acc.PeerPublic = v
		case "endpoint":
			acc.Endpoint = v
		case "address":
			for _, a := range strings.Split(v, ",") {
				a = strings.TrimSpace(a)
				ip := strings.Split(a, "/")[0]
				if p := net.ParseIP(ip); p != nil {
					if p.To4() != nil {
						acc.AddrV4 = ip
					} else {
						acc.AddrV6 = ip
					}
				}
			}
		case "reserved":
			v = strings.Trim(v, "[] ")
			var res []int
			for _, s := range strings.Split(v, ",") {
				n, err := strconv.Atoi(strings.TrimSpace(s))
				if err == nil && n >= 0 && n < 256 {
					res = append(res, n)
				}
			}
			if len(res) == 3 {
				acc.Reserved = res
			} else if b, err := base64.StdEncoding.DecodeString(v); err == nil && len(b) >= 3 {
				acc.Reserved = []int{int(b[0]), int(b[1]), int(b[2])}
			}
		}
	}
	if acc.PeerPublic == "" {
		acc.PeerPublic = warpPeerPublic
	}
	if !acc.Valid() {
		return nil, fmt.Errorf("need at least PrivateKey and an IPv4 Address in the [Interface] section")
	}
	if _, err := base64.StdEncoding.DecodeString(acc.PrivateKey); err != nil {
		return nil, fmt.Errorf("PrivateKey is not valid base64")
	}
	return acc, nil
}

// warpEndpoint builds the sing-box wireguard endpoint, dialing through detour.
func warpEndpoint(acc *WarpAccount, endpointOverride, detour string) map[string]any {
	ep := endpointOverride
	if ep == "" {
		ep = DefaultWarpEndpoint
	}
	host, portS, err := net.SplitHostPort(ep)
	port, _ := strconv.Atoi(portS)
	if err != nil || port == 0 {
		host, port = "162.159.192.1", 2408
	}
	addr := []string{acc.AddrV4 + "/32"}
	if acc.AddrV6 != "" {
		addr = append(addr, acc.AddrV6+"/128")
	}
	peer := map[string]any{
		"address": host, "port": port, "public_key": acc.PeerPublic,
		"allowed_ips":                   []string{"0.0.0.0/0", "::/0"},
		"persistent_keepalive_interval": 25,
	}
	// The 3 "reserved" bytes (client id) are only sent on a direct path. sing-box 1.14 mangles them
	// when the endpoint is chained through a proxy detour, and Cloudflare then drops the handshake;
	// WARP accepts handshakes without them (verified live 2026-11-23).
	if len(acc.Reserved) == 3 && (detour == "" || detour == "direct") {
		peer["reserved"] = acc.Reserved
	}
	return map[string]any{
		"type": "wireguard", "tag": "warp", "mtu": 1280, "address": addr,
		"private_key": acc.PrivateKey, "peers": []any{peer}, "detour": detour,
	}
}
