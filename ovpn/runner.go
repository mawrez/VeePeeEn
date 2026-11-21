package ovpn

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"veepeeen/core"
)

// State is the OpenVPN connection state pushed to the UI ("ovpn:conn").
type State struct {
	State      string          `json:"state"`           // disconnected|connecting|connected|error
	Stage      string          `json:"stage,omitempty"` // openvpn's own state name while connecting
	Error      string          `json:"error,omitempty"`
	ProfileID  string          `json:"profileId,omitempty"`
	Name       string          `json:"name,omitempty"`
	CC         string          `json:"cc,omitempty"`
	Proto      string          `json:"proto,omitempty"`
	Port       int             `json:"port,omitempty"`
	Source     string          `json:"source,omitempty"`
	Driver     string          `json:"driver,omitempty"`
	Adapter    string          `json:"adapter,omitempty"`
	LocalIP    string          `json:"localIp,omitempty"`
	RemoteIP   string          `json:"remoteIp,omitempty"`
	Since      int64           `json:"since,omitempty"`
	ExitIP     string          `json:"exitIp,omitempty"`
	ExitCC     string          `json:"exitCc,omitempty"`
	TunnelDNS  bool            `json:"tunnelDns"`
	Up         int64           `json:"up"`
	Down       int64           `json:"down"`
	TotalUp    int64           `json:"totalUp"`
	TotalDown  int64           `json:"totalDown"`
	Clean      int             `json:"clean"`
	CleanLabel string          `json:"cleanLabel,omitempty"`
	Fraud      *core.FraudInfo `json:"fraud,omitempty"`
	Checking   bool            `json:"checking,omitempty"`
}

// Settings are the OpenVPN knobs (part of core.Settings, copied here by the app).
type Settings struct {
	Driver    string // auto | tap | dco
	TunnelDNS bool
	RemoteDNS string
	LegacyTLS bool
	// NoRedirect brings the tunnel up without taking the default route (cmd/ovpncheck on CI).
	NoRedirect bool
}

// Runner runs one openvpn.exe at a time.
type Runner struct {
	BinDir  string // folder with openvpn.exe (+ tapctl.exe, drivers/)
	WorkDir string // runtime files (config, auth, management password); cleaned on disconnect
	OnState func(State)
	OnLog   func(string)

	mu     sync.Mutex
	cmd    *exec.Cmd
	mgmt   net.Conn
	cancel context.CancelFunc
	st     State
	gen    int // process lifecycle (bumped by Connect and Disconnect)
	cgen   int // connect attempts (bumped by Connect only)
	done   chan struct{}
	tail   []string
}

func (r *Runner) exe() string {
	name := "openvpn"
	if runtime.GOOS == "windows" {
		name = "openvpn.exe"
	}
	return filepath.Join(r.BinDir, name)
}

// Available reports whether the bundled OpenVPN is present.
func (r *Runner) Available() (bool, string) {
	if _, err := os.Stat(r.exe()); err != nil {
		if runtime.GOOS != "windows" {
			if p, err := exec.LookPath("openvpn"); err == nil {
				r.BinDir = filepath.Dir(p)
				return true, ""
			}
		}
		return false, "OpenVPN is not installed next to VeePeeEn (" + r.exe() + "). Reinstall VeePeeEn 1.3.0+."
	}
	return true, ""
}

// Version returns "OpenVPN 2.6.x" (cached).
var verOnce sync.Once
var verStr string

func (r *Runner) Version() string {
	verOnce.Do(func() {
		if ok, _ := r.Available(); !ok {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, r.exe(), "--version")
		core.PrepareChild(cmd)
		out, _ := cmd.CombinedOutput()
		f := strings.Fields(string(out))
		if len(f) >= 2 && strings.EqualFold(f[0], "OpenVPN") {
			verStr = "OpenVPN " + f[1]
		}
	})
	return verStr
}

// State returns the current state.
func (r *Runner) State() State {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.st
}

func (r *Runner) push(f func(*State)) {
	r.mu.Lock()
	f(&r.st)
	st := r.st
	r.mu.Unlock()
	if r.OnState != nil {
		r.OnState(st)
	}
}

func (r *Runner) logf(f string, a ...any) {
	if r.OnLog != nil {
		r.OnLog(fmt.Sprintf(f, a...))
	}
}

// Active reports whether a connection is up or being set up.
func (r *Runner) Active() bool {
	s := r.State().State
	return s == "connected" || s == "connecting"
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// PickDriver decides tap-windows6 vs ovpn-dco for a profile. ovpn-dco only does AEAD ciphers, so
// servers that insist on CBC (all of VPN Gate) always get tap-windows6.
func PickDriver(pref string, in *Info) string {
	if pref == "dco" && in.LegacyCipher() == "" {
		return "ovpn-dco"
	}
	return "tap-windows6"
}

// Connect starts openvpn.exe for p. Progress and the result arrive through OnState.
func (r *Runner) Connect(p *Profile, s Settings) error {
	r.Disconnect()
	r.mu.Lock()
	r.gen++
	r.cgen++
	gen, cg := r.gen, r.cgen
	r.tail = nil
	r.mu.Unlock()
	r.push(func(st *State) {
		*st = State{State: "connecting", Stage: "starting", ProfileID: p.ID, Name: p.Name, CC: p.CC, Proto: p.Proto,
			Port: p.Port, Source: p.Source, TunnelDNS: s.TunnelDNS, Clean: -1}
	})
	fail := func(err error) error {
		r.push(func(st *State) {
			// a user Disconnect (gen bump) or a newer Connect (cgen bump) wins over this error
			if r.gen == gen && r.cgen == cg {
				st.State, st.Error = "error", err.Error()
			}
		})
		r.logf("OpenVPN connect failed: %v", err)
		r.cleanupFiles()
		return err
	}
	if ok, msg := r.Available(); !ok {
		return fail(fmt.Errorf("%s", msg))
	}
	if runtime.GOOS == "windows" && !core.IsElevated() {
		return fail(fmt.Errorf("OpenVPN needs administrator rights (it creates a network adapter and routes): restart VeePeeEn as administrator"))
	}
	in, err := ParseInfo(p.Config)
	if err != nil {
		return fail(fmt.Errorf("bad profile: %v", err))
	}
	if (in.AuthUserPass || p.NeedsAuth) && (p.User == "" || p.Pass == "") {
		return fail(fmt.Errorf("this server needs a username and password: set them in the server details"))
	}
	driver := PickDriver(s.Driver, in)
	if s.Driver == "dco" && driver != "ovpn-dco" {
		r.logf("OpenVPN: %s needs cipher %s, which ovpn-dco can't do: using tap-windows6", p.Name, in.LegacyCipher())
	}
	opts := ConnectOptions{Driver: driver, TunnelDNS: s.TunnelDNS, RemoteDNS: s.RemoteDNS, Windows: runtime.GOOS == "windows",
		LegacyTLS: s.LegacyTLS && (p.Source == "vpngate" || in.LegacyCipher() != ""), NoRedirect: s.NoRedirect}
	if opts.Windows {
		r.push(func(st *State) { st.Stage = "preparing adapter" })
		name, drv, err := EnsureAdapter(r.BinDir, driver, r.logf)
		if err != nil && driver == "ovpn-dco" {
			r.logf("OpenVPN: ovpn-dco adapter failed (%v), falling back to tap-windows6", err)
			driver = "tap-windows6"
			opts.Driver = driver
			name, drv, err = EnsureAdapter(r.BinDir, driver, r.logf)
		}
		if err != nil {
			return fail(err)
		}
		opts.DevNode, opts.Driver = name, drv
		r.push(func(st *State) { st.Adapter, st.Driver = name, drv })
	} else {
		opts.Driver = ""
	}
	if err := os.MkdirAll(r.WorkDir, 0o700); err != nil {
		return fail(err)
	}
	opts.MgmtPort, err = freePort()
	if err != nil {
		return fail(err)
	}
	mgmtPw := randHex(16)
	opts.MgmtPwFile = filepath.Join(r.WorkDir, "mgmt.pw")
	if err := os.WriteFile(opts.MgmtPwFile, []byte(mgmtPw+"\n"), 0o600); err != nil {
		return fail(err)
	}
	if in.AuthUserPass || p.NeedsAuth {
		opts.AuthFile = filepath.Join(r.WorkDir, "auth.txt")
		if err := os.WriteFile(opts.AuthFile, []byte(p.User+"\n"+p.Pass+"\n"), 0o600); err != nil {
			return fail(err)
		}
	}
	cfgPath := filepath.Join(r.WorkDir, "connect.ovpn")
	if err := os.WriteFile(cfgPath, []byte(BuildConfig(p, in, opts)), 0o600); err != nil {
		return fail(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.Command(r.exe(), "--config", cfgPath)
	cmd.Dir = r.WorkDir
	cmd.Env = append(os.Environ(), "OPENSSL_MODULES="+r.BinDir)
	core.PrepareChild(cmd)
	stdout, _ := cmd.StdoutPipe()
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		cancel()
		return fail(fmt.Errorf("cannot start openvpn: %v", err))
	}
	core.AttachChild(cmd)
	savePID(r.WorkDir, cmd.Process.Pid)
	done := make(chan struct{})
	r.mu.Lock()
	r.cmd, r.cancel, r.done = cmd, cancel, done
	r.mu.Unlock()
	r.logf("OpenVPN: starting %s (%s %s:%d, %s, adapter %q)", p.Name, strings.ToUpper(p.Proto), p.Host, p.Port, firstNonEmpty(opts.Driver, "default driver"), opts.DevNode)

	connected := make(chan struct{}, 1)
	failed := make(chan string, 1)
	sendFail := func(m string) {
		select {
		case failed <- m:
		default:
		}
	}
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := strings.TrimRight(sc.Text(), "\r")
			if line == "" {
				continue
			}
			r.addTail(line)
			r.logf("[openvpn] %s", stripTS(line))
			switch {
			case strings.Contains(line, "Initialization Sequence Completed"):
				select {
				case connected <- struct{}{}:
				default:
				}
			case strings.Contains(line, "AUTH_FAILED"):
				sendFail("authentication failed (wrong username/password; VPNBook rotates its password: refresh the list)")
			case strings.Contains(line, "All TAP-Windows adapters on this system are currently in use"),
				strings.Contains(line, "All ovpn-dco adapters on this system are currently in use"):
				sendFail("the VPN adapter is in use by another VPN app: disconnect it and retry")
			case strings.Contains(line, "TLS handshake failed"), strings.Contains(line, "TLS Error: TLS key negotiation failed"):
				sendFail("TLS handshake failed: the server did not finish the handshake (blocked or overloaded)")
			case strings.Contains(line, "Exiting due to fatal error"):
				sendFail("openvpn stopped: " + lastMeaningful(r.tailCopy()))
			}
		}
	}()
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	go r.manage(ctx, gen, opts.MgmtPort, mgmtPw, connected)

	timeout := time.NewTimer(75 * time.Second)
	defer timeout.Stop()
	select {
	case <-connected:
	case msg := <-failed:
		err := fail(fmt.Errorf("%s", msg))
		r.stopProc(gen)
		return err
	case <-done:
		err := fail(fmt.Errorf("openvpn exited: %s", lastMeaningful(r.tailCopy())))
		r.stopProc(gen)
		return err
	case <-timeout.C:
		err := fail(fmt.Errorf("timed out after 75 s (%s)", lastMeaningful(r.tailCopy())))
		r.stopProc(gen)
		return err
	case <-ctx.Done():
		return fmt.Errorf("cancelled")
	}
	// the secrets are not needed once the tunnel is up (auth-nocache)
	if opts.AuthFile != "" {
		_ = os.Remove(opts.AuthFile)
	}
	r.push(func(st *State) {
		if r.gen == gen {
			st.State, st.Stage, st.Since, st.Error = "connected", "CONNECTED", time.Now().Unix(), ""
		}
	})
	r.logf("OpenVPN connected via %s (%s, DNS: %s)", p.Name, opts.Driver, map[bool]string{true: "tunnel + block-outside-dns", false: "system"}[s.TunnelDNS])

	// exit IP (tiny request; direct = through the tunnel now)
	go func() {
		time.Sleep(1500 * time.Millisecond)
		for i := 0; i < 3 && ctx.Err() == nil; i++ {
			c, cc := func() (string, string) {
				cctx, ccancel := context.WithTimeout(ctx, 10*time.Second)
				defer ccancel()
				ip, cc, err := core.ExitTrace(cctx, "")
				if err != nil {
					return "", ""
				}
				return ip, cc
			}()
			if c != "" {
				r.push(func(st *State) {
					if r.gen == gen {
						st.ExitIP, st.ExitCC = c, cc
					}
				})
				r.logf("OpenVPN exit IP %s (%s)", c, cc)
				return
			}
			time.Sleep(2 * time.Second)
		}
	}()
	// crash watcher
	go func() {
		select {
		case <-ctx.Done():
		case <-done:
			r.mu.Lock()
			same := r.gen == gen
			r.mu.Unlock()
			if same {
				r.logf("openvpn exited unexpectedly")
				msg := "the OpenVPN connection dropped: " + lastMeaningful(r.tailCopy())
				r.stopProc(gen)
				r.push(func(st *State) {
					st.State, st.Error, st.Up, st.Down = "error", msg, 0, 0
				})
			}
		}
	}()
	return nil
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

// stripTS removes openvpn's own "2026-11-21 12:00:00 " prefix.
func stripTS(l string) string {
	if len(l) > 20 && l[4] == '-' && l[7] == '-' && l[10] == ' ' && l[13] == ':' {
		return l[20:]
	}
	return l
}

func (r *Runner) addTail(l string) {
	r.mu.Lock()
	r.tail = append(r.tail, stripTS(l))
	if len(r.tail) > 40 {
		r.tail = r.tail[len(r.tail)-40:]
	}
	r.mu.Unlock()
}

func (r *Runner) tailCopy() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.tail...)
}

func lastMeaningful(t []string) string {
	for i := len(t) - 1; i >= 0; i-- {
		l := t[i]
		if strings.Contains(l, "SIGTERM") || strings.Contains(l, "Closing TUN") || strings.Contains(l, "process exiting") ||
			strings.HasPrefix(l, "MANAGEMENT:") || strings.Contains(l, "Restart pause") {
			continue
		}
		if len(l) > 160 {
			l = l[:160]
		}
		return l
	}
	return "no output"
}

// manage talks to openvpn's management interface: state changes and byte counters.
func (r *Runner) manage(ctx context.Context, gen, port int, pw string, connected chan struct{}) {
	var c net.Conn
	var err error
	for i := 0; i < 50 && ctx.Err() == nil; i++ {
		c, err = net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
		if err == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if c == nil {
		r.logf("OpenVPN management interface unreachable: %v", err)
		return
	}
	r.mu.Lock()
	if r.gen != gen {
		r.mu.Unlock()
		c.Close()
		return
	}
	r.mgmt = c
	r.mu.Unlock()
	defer c.Close()
	go func() { <-ctx.Done(); c.SetDeadline(time.Now().Add(3 * time.Second)) }()
	_, _ = fmt.Fprintf(c, "%s\nstate on\nbytecount 1\n", pw)
	sc := bufio.NewScanner(c)
	var lastIn, lastOut int64
	var lastT time.Time
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(l, ">STATE:"):
			f := strings.Split(strings.TrimPrefix(l, ">STATE:"), ",")
			if len(f) >= 2 {
				name := f[1]
				r.push(func(st *State) {
					if r.gen != gen {
						return
					}
					if st.State == "connecting" {
						st.Stage = name
					}
					if len(f) >= 4 && f[3] != "" {
						st.LocalIP = f[3]
					}
					if len(f) >= 5 && f[4] != "" {
						st.RemoteIP = f[4]
					}
				})
				if name == "CONNECTED" {
					select {
					case connected <- struct{}{}:
					default:
					}
				}
			}
		case strings.HasPrefix(l, ">BYTECOUNT:"):
			f := strings.Split(strings.TrimPrefix(l, ">BYTECOUNT:"), ",")
			if len(f) == 2 {
				in, _ := strconv.ParseInt(f[0], 10, 64)
				out, _ := strconv.ParseInt(f[1], 10, 64)
				now := time.Now()
				var up, down int64
				if !lastT.IsZero() {
					dt := now.Sub(lastT).Seconds()
					if dt > 0 {
						down = int64(float64(in-lastIn) / dt)
						up = int64(float64(out-lastOut) / dt)
					}
				}
				lastIn, lastOut, lastT = in, out, now
				r.push(func(st *State) {
					if r.gen == gen && st.State == "connected" {
						st.Up, st.Down, st.TotalUp, st.TotalDown = max(up, 0), max(down, 0), out, in
					}
				})
			}
		case strings.HasPrefix(l, ">PASSWORD:Verification Failed"):
			r.logf("OpenVPN: server rejected the username/password")
		}
	}
}

// Disconnect stops openvpn cleanly (SIGTERM via management, then kill).
func (r *Runner) Disconnect() {
	r.mu.Lock()
	wasActive := r.st.State == "connected" || r.st.State == "connecting"
	r.mu.Unlock()
	had := r.stopProc(-1)
	if wasActive || had {
		r.push(func(st *State) { *st = State{State: "disconnected", Clean: -1} })
	}
}

// stopProc stops the process (if gen matches, or always for -1) without touching the UI state.
func (r *Runner) stopProc(gen int) bool {
	r.mu.Lock()
	if gen >= 0 && r.gen != gen {
		r.mu.Unlock()
		return false
	}
	cmd, cancel, mg, done := r.cmd, r.cancel, r.mgmt, r.done
	r.cmd, r.cancel, r.mgmt, r.done = nil, nil, nil, nil
	r.gen++
	r.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		if mg != nil {
			_ = mg.SetWriteDeadline(time.Now().Add(time.Second))
			_, _ = fmt.Fprintf(mg, "signal SIGTERM\n")
		}
		if done != nil {
			select {
			case <-done:
			case <-time.After(6 * time.Second):
				_ = cmd.Process.Kill()
				<-done
			}
		} else {
			_ = cmd.Process.Kill()
		}
		r.logf("OpenVPN disconnected")
	}
	if cancel != nil {
		cancel()
	}
	r.cleanupFiles()
	return cmd != nil
}

func (r *Runner) cleanupFiles() {
	for _, f := range []string{"auth.txt", "mgmt.pw", "connect.ovpn", "openvpn.pid"} {
		_ = os.Remove(filepath.Join(r.WorkDir, f))
	}
}

// SetExitCheck stores an on-demand cleanliness result.
func (r *Runner) SetExitCheck(fi *core.FraudInfo, checking bool) {
	r.push(func(st *State) {
		st.Checking = checking
		if fi != nil {
			st.Fraud, st.Clean, st.CleanLabel = fi, fi.Score, fi.Label
		}
	})
}

func savePID(dir string, pid int) {
	_ = os.WriteFile(filepath.Join(dir, "openvpn.pid"), []byte(strconv.Itoa(pid)), 0o600)
}

// KillOrphan kills an openvpn.exe left running by a crashed VeePeeEn (only if its image lives in BinDir).
func (r *Runner) KillOrphan() bool {
	b, err := os.ReadFile(filepath.Join(r.WorkDir, "openvpn.pid"))
	if err != nil {
		return false
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	r.cleanupFiles()
	return pid > 0 && killIfOurOpenVPN(pid, r.BinDir)
}
