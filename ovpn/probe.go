package ovpn

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// OpenVPN opcodes (high 5 bits of the first byte).
const (
	opControlHardResetClientV2 = 7
	opControlHardResetServerV2 = 8
	opAckV1                    = 5
	opControlV1                = 4
)

// ProbeResult is the outcome of one handshake probe.
type ProbeResult struct {
	OK    bool
	RTT   int // ms from sending the reset to the server's answer
	TCPMs int
	Bytes int // bytes sent + received (excl. IP/TCP headers)
	Err   string
}

func digestFor(name string) (func() hash.Hash, int) {
	switch strings.ToUpper(name) {
	case "SHA256":
		return sha256.New, 32
	case "SHA384":
		return sha512.New384, 48
	case "SHA512":
		return sha512.New, 64
	case "MD5":
		return nil, 0 // not supported by the probe; fall back to TCP-only / no wrap
	}
	return sha1.New, 20
}

// BuildHardReset builds a P_CONTROL_HARD_RESET_CLIENT_V2 packet (without the TCP length prefix),
// wrapped with tls-auth or tls-crypt when the config uses them.
func BuildHardReset(in *Info, sid [8]byte, now time.Time) ([]byte, error) {
	op := byte(opControlHardResetClientV2<<3 | 0)
	// plain part after the session id: ack array length 0 + message packet id 0
	plain := []byte{0, 0, 0, 0, 0}
	switch {
	case in != nil && in.TLSCrypt != nil:
		pid := make([]byte, 8)
		binary.BigEndian.PutUint32(pid[0:4], 1)
		binary.BigEndian.PutUint32(pid[4:8], uint32(now.Unix()))
		header := append([]byte{op}, sid[:]...)
		header = append(header, pid...)
		// client sends with key direction "inverse": key[1] (cipher 128.., hmac 192..)
		ke, kh := in.TLSCrypt[128:160], in.TLSCrypt[192:224]
		m := hmac.New(sha256.New, kh)
		m.Write(header)
		m.Write(plain)
		tag := m.Sum(nil)
		blk, err := aes.NewCipher(ke)
		if err != nil {
			return nil, err
		}
		ct := make([]byte, len(plain))
		cipher.NewCTR(blk, tag[:16]).XORKeyStream(ct, plain)
		out := append(header, tag...)
		return append(out, ct...), nil
	case in != nil && in.TLSAuth != nil:
		hf, hl := digestFor(in.Auth)
		if hf == nil {
			return nil, fmt.Errorf("tls-auth digest %s not supported by the probe", in.Auth)
		}
		off := 64 // keys[0].hmac
		if in.KeyDirection == 1 {
			off = 192 // keys[1].hmac
		}
		key := in.TLSAuth[off : off+hl]
		pid := make([]byte, 8)
		binary.BigEndian.PutUint32(pid[0:4], 1)
		binary.BigEndian.PutUint32(pid[4:8], uint32(now.Unix()))
		m := hmac.New(hf, key)
		m.Write(pid)
		m.Write([]byte{op})
		m.Write(sid[:])
		m.Write(plain)
		mac := m.Sum(nil)
		out := append([]byte{op}, sid[:]...)
		out = append(out, mac...)
		out = append(out, pid...)
		return append(out, plain...), nil
	}
	out := append([]byte{op}, sid[:]...)
	return append(out, plain...), nil
}

func validReply(b []byte) bool {
	if len(b) < 9 {
		return false
	}
	op := b[0] >> 3
	return op == opControlHardResetServerV2 || op == opAckV1 || op == opControlV1
}

// Probe sends one OpenVPN hard reset to the remote and waits for the server's reset/ack.
// TCP remotes are TCP-connected first (that alone filters dead hosts cheaply).
func Probe(ctx context.Context, r Remote, in *Info, timeout time.Duration) ProbeResult {
	var sid [8]byte
	_, _ = rand.Read(sid[:])
	if in != nil && in.TLSCryptV2 {
		if r.Proto != "tcp" {
			return ProbeResult{Err: "tls-crypt-v2 profiles can't be probed over UDP"}
		}
		t0 := time.Now()
		c, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp", net.JoinHostPort(r.Host, fmt.Sprint(r.Port)))
		if err != nil {
			return ProbeResult{Err: "tcp: " + shortNetErr(err)}
		}
		c.Close()
		ms := int(time.Since(t0).Milliseconds())
		return ProbeResult{OK: true, RTT: ms, TCPMs: ms, Bytes: 120}
	}
	pkt, err := BuildHardReset(in, sid, time.Now())
	if err != nil {
		return ProbeResult{Err: err.Error()}
	}
	addr := net.JoinHostPort(r.Host, fmt.Sprint(r.Port))
	if r.Proto == "tcp" {
		t0 := time.Now()
		c, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp", addr)
		if err != nil {
			return ProbeResult{Err: "tcp: " + shortNetErr(err)}
		}
		defer c.Close()
		tcpMs := int(time.Since(t0).Milliseconds())
		stop := context.AfterFunc(ctx, func() { c.SetDeadline(time.Now()) })
		defer stop()
		_ = c.SetDeadline(time.Now().Add(timeout))
		frame := make([]byte, 2+len(pkt))
		binary.BigEndian.PutUint16(frame, uint16(len(pkt)))
		copy(frame[2:], pkt)
		t1 := time.Now()
		if _, err := c.Write(frame); err != nil {
			return ProbeResult{TCPMs: tcpMs, Err: "write: " + shortNetErr(err)}
		}
		var lb [2]byte
		if _, err := io.ReadFull(c, lb[:]); err != nil {
			return ProbeResult{TCPMs: tcpMs, Bytes: len(frame), Err: "no OpenVPN answer (" + shortNetErr(err) + ")"}
		}
		n := int(binary.BigEndian.Uint16(lb[:]))
		if n < 9 || n > 2048 {
			return ProbeResult{TCPMs: tcpMs, Bytes: len(frame) + 2, Err: "not an OpenVPN server"}
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(c, buf); err != nil {
			return ProbeResult{TCPMs: tcpMs, Bytes: len(frame) + 2, Err: "short answer"}
		}
		rtt := int(time.Since(t1).Milliseconds())
		if !validReply(buf) {
			return ProbeResult{TCPMs: tcpMs, Bytes: len(frame) + 2 + n, Err: fmt.Sprintf("unexpected opcode %d", buf[0]>>3)}
		}
		return ProbeResult{OK: true, RTT: max(rtt, 1), TCPMs: tcpMs, Bytes: len(frame) + 2 + n}
	}
	// UDP: send, retransmit once after ~40% of the timeout
	c, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "udp", addr)
	if err != nil {
		return ProbeResult{Err: "udp: " + shortNetErr(err)}
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.SetDeadline(time.Now()) })
	defer stop()
	deadline := time.Now().Add(timeout)
	sent := 0
	t1 := time.Now()
	buf := make([]byte, 2048)
	for attempt := 0; attempt < 2; attempt++ {
		ts := time.Now()
		if attempt == 0 {
			t1 = ts
		}
		if _, err := c.Write(pkt); err != nil {
			return ProbeResult{Bytes: sent, Err: "udp write: " + shortNetErr(err)}
		}
		sent += len(pkt)
		wait := deadline
		if attempt == 0 {
			wait = time.Now().Add(timeout * 2 / 5)
			if wait.After(deadline) {
				wait = deadline
			}
		}
		for {
			_ = c.SetReadDeadline(wait)
			n, err := c.Read(buf)
			if err != nil {
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() {
					break
				}
				return ProbeResult{Bytes: sent, Err: "no OpenVPN answer (" + shortNetErr(err) + ")"}
			}
			if validReply(buf[:n]) {
				return ProbeResult{OK: true, RTT: max(int(time.Since(t1).Milliseconds()), 1), Bytes: sent + n}
			}
		}
		if ctx.Err() != nil {
			return ProbeResult{Bytes: sent, Err: "cancelled"}
		}
	}
	return ProbeResult{Bytes: sent, Err: "no OpenVPN answer (timeout)"}
}

func shortNetErr(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "i/o timeout"), strings.Contains(s, "deadline"):
		return "timeout"
	case strings.Contains(s, "refused"):
		return "refused"
	case strings.Contains(s, "reset"):
		return "reset by peer"
	case strings.Contains(s, "no such host"):
		return "DNS failed"
	case strings.Contains(s, "unreachable"):
		return "unreachable"
	case strings.Contains(s, "EOF"):
		return "closed by server"
	}
	if i := strings.LastIndex(s, ": "); i >= 0 && i+2 < len(s) {
		s = s[i+2:]
	}
	if len(s) > 60 {
		s = s[:60]
	}
	return s
}

// ProbeProgress is emitted while probing.
type ProbeProgress struct {
	Done    int     `json:"done"`
	Total   int     `json:"total"`
	OK      int     `json:"ok"`
	Bytes   int64   `json:"bytes"`
	Elapsed float64 `json:"elapsed"`
}

// ProbeAll probes every profile (concurrency at once) and calls onResult for each.
func ProbeAll(ctx context.Context, ps []*Profile, concurrency int, timeout time.Duration, onResult func(p *Profile), onProgress func(ProbeProgress)) ProbeProgress {
	if concurrency <= 0 {
		concurrency = 32
	}
	t0 := time.Now()
	var done, ok int32
	var nbytes int64
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	var lastEmit atomic.Int64
	emit := func(force bool) {
		now := time.Now().UnixMilli()
		if !force && now-lastEmit.Load() < 120 {
			return
		}
		lastEmit.Store(now)
		if onProgress != nil {
			onProgress(ProbeProgress{Done: int(atomic.LoadInt32(&done)), Total: len(ps), OK: int(atomic.LoadInt32(&ok)),
				Bytes: atomic.LoadInt64(&nbytes), Elapsed: time.Since(t0).Seconds()})
		}
	}
	for _, p := range ps {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(p *Profile) {
			defer func() { <-sem; wg.Done() }()
			in, err := ParseInfo(p.Config)
			var res ProbeResult
			if err != nil {
				res = ProbeResult{Err: err.Error()}
			} else {
				res = Probe(ctx, Remote{Host: p.Host, Port: p.Port, Proto: p.Proto}, in, timeout)
			}
			if ctx.Err() != nil && !res.OK {
				return
			}
			p.Tested, p.OK, p.RTT, p.TCPMs, p.Err, p.TestedAt = true, res.OK, res.RTT, res.TCPMs, res.Err, time.Now().Unix()
			if !res.OK {
				p.RTT = 0
			}
			atomic.AddInt64(&nbytes, int64(res.Bytes)+80) // + IP/UDP/TCP headers & handshake estimate
			atomic.AddInt32(&done, 1)
			if res.OK {
				atomic.AddInt32(&ok, 1)
			}
			if onResult != nil {
				onResult(p)
			}
			emit(false)
		}(p)
	}
	wg.Wait()
	emit(true)
	return ProbeProgress{Done: int(done), Total: len(ps), OK: int(ok), Bytes: nbytes, Elapsed: time.Since(t0).Seconds()}
}
