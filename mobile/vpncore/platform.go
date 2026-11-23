package vpncore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"sync"
	"syscall"
	"unsafe"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	tun "github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/control"
	"github.com/sagernet/sing/common/logger"
	"github.com/sagernet/sing/common/x/list"
	"golang.org/x/sys/unix"
)

// TunBuilder is implemented on the Kotlin side by the VpnService. OpenTun receives the TUN
// settings as JSON and must return the file descriptor of the established interface
// (ParcelFileDescriptor.getFd(); Go dups it, the service keeps the original open until disconnect).
//
// JSON: {"mtu":9000,"inet4":["172.19.0.1/30"],"inet6":["fdfe:dcba:9876::1/126"],
// "routes4":["0.0.0.0/0"],"routes6":["::/0"],"dns":["172.19.0.2"]}
type TunBuilder interface {
	OpenTun(optionsJSON string) (int32, error)
}

type tunRequest struct {
	MTU     uint32   `json:"mtu"`
	Inet4   []string `json:"inet4"`
	Inet6   []string `json:"inet6"`
	Routes4 []string `json:"routes4"`
	Routes6 []string `json:"routes6"`
	DNS     []string `json:"dns"`
}

func prefixStrings(ps []netip.Prefix, want4 bool) []string {
	var out []string
	for _, p := range ps {
		if p.Addr().Is4() == want4 {
			out = append(out, p.String())
		}
	}
	return out
}

// platform implements sing-box's adapter.PlatformInterface for Android. With tb == nil it is the
// stub used by the in-process test instances (no TUN). Interface binding is never needed: the
// VpnService excludes this app from the VPN, so every socket we open uses the real network.
type platform struct {
	tb TunBuilder

	mu        sync.Mutex
	myAddress []netip.Addr
	monitor   *staticMonitor
}

var _ adapter.PlatformInterface = (*platform)(nil)

func (p *platform) Initialize(networkManager adapter.NetworkManager) error { return nil }

func (p *platform) UsePlatformAutoDetectInterfaceControl() bool { return false }
func (p *platform) AutoDetectInterfaceControl(fd int) error     { return nil }

func (p *platform) UsePlatformInterface() bool { return p.tb != nil }

func (p *platform) OpenInterface(options *tun.Options, platformOptions option.TunPlatformOptions) (tun.Tun, error) {
	if p.tb == nil {
		return nil, os.ErrInvalid
	}
	ranges, err := options.BuildAutoRouteRanges(true)
	if err != nil {
		return nil, err
	}
	req := tunRequest{
		MTU:     options.MTU,
		Inet4:   prefixStrings(options.Inet4Address, true),
		Inet6:   prefixStrings(options.Inet6Address, false),
		Routes4: prefixStrings(ranges, true),
		Routes6: prefixStrings(ranges, false),
	}
	if dnsAddrs, err := options.DNSServerAddress(); err == nil {
		for _, a := range dnsAddrs {
			req.DNS = append(req.DNS, a.String())
		}
	}
	b, _ := json.Marshal(req)
	fd, err := p.tb.OpenTun(string(b))
	if err != nil {
		return nil, fmt.Errorf("VpnService: %w", err)
	}
	if fd <= 0 {
		return nil, fmt.Errorf("VpnService returned no interface (fd %d)", fd)
	}
	name, err := tunnelName(int(fd))
	if err != nil {
		name = "tun0"
	}
	options.Name = name
	if options.InterfaceMonitor != nil {
		options.InterfaceMonitor.RegisterMyInterface(name)
	}
	dupFd, err := syscall.Dup(int(fd))
	if err != nil {
		return nil, fmt.Errorf("dup tun fd: %w", err)
	}
	options.FileDescriptor = dupFd
	var addrs []netip.Addr
	for _, pf := range options.Inet4Address {
		addrs = append(addrs, pf.Addr())
	}
	for _, pf := range options.Inet6Address {
		addrs = append(addrs, pf.Addr())
	}
	p.mu.Lock()
	p.myAddress = addrs
	p.mu.Unlock()
	return tun.New(*options)
}

func tunnelName(fd int) (string, error) {
	var ifr [unix.IFNAMSIZ + 64]byte
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(unix.TUNGETIFF), uintptr(unsafe.Pointer(&ifr[0])))
	if errno != 0 {
		return "", errno
	}
	return unix.ByteSliceToString(ifr[:]), nil
}

func (p *platform) ProcessPlatformOptions(options option.TunPlatformOptions) error { return nil }

func (p *platform) UsePlatformDefaultInterfaceMonitor() bool { return true }

func (p *platform) CreateDefaultInterfaceMonitor(l logger.Logger) tun.DefaultInterfaceMonitor {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.monitor == nil {
		p.monitor = &staticMonitor{}
	}
	return p.monitor
}

func (p *platform) UsePlatformNetworkInterfaces() bool { return false }
func (p *platform) NetworkInterfaces() ([]adapter.NetworkInterface, error) {
	return nil, os.ErrInvalid
}
func (p *platform) UnderNetworkExtension() bool              { return false }
func (p *platform) NetworkExtensionIncludeAllNetworks() bool { return false }
func (p *platform) ClearDNSCache()                           {}
func (p *platform) RequestPermissionForWIFIState() error     { return nil }
func (p *platform) ReadWIFIState(ctx context.Context) adapter.WIFIState {
	return adapter.WIFIState{}
}
func (p *platform) UsePlatformConnectionOwnerFinder() bool { return false }
func (p *platform) FindConnectionOwner(request *adapter.FindConnectionOwnerRequest) (*adapter.ConnectionOwner, error) {
	return nil, os.ErrInvalid
}
func (p *platform) UsePlatformWIFIMonitor() bool  { return false }
func (p *platform) UsePlatformNotification() bool { return false }
func (p *platform) SendNotification(notification *adapter.Notification) error {
	return nil
}
func (p *platform) CancelNotification(identifier string, typeID int32) error { return nil }
func (p *platform) MyInterfaceAddress() []netip.Addr {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.myAddress
}
func (p *platform) UsePlatformNeighborResolver() bool { return false }
func (p *platform) StartNeighborMonitor(listener adapter.NeighborUpdateListener) error {
	return os.ErrInvalid
}
func (p *platform) CloseNeighborMonitor(listener adapter.NeighborUpdateListener) error {
	return nil
}
func (p *platform) UsePlatformShell() bool    { return false }
func (p *platform) CheckPlatformShell() error { return os.ErrInvalid }
func (p *platform) OpenShellSession(user *adapter.PlatformUser, command string, env []string, term string, rows int32, cols int32) (adapter.ShellSession, error) {
	return nil, os.ErrInvalid
}
func (p *platform) LookupUser(username string) (*adapter.PlatformUser, error) {
	return nil, os.ErrInvalid
}
func (p *platform) LookupSFTPServer() (string, error)     { return "", os.ErrInvalid }
func (p *platform) ReadSystemSSHHostKey() ([]byte, error) { return nil, os.ErrInvalid }
func (p *platform) TailscaleHostname() string             { return "" }
func (p *platform) UsePlatformBridge() bool               { return false }
func (p *platform) CreateBridge(options adapter.BridgeOptions) (adapter.BridgeSession, error) {
	return nil, os.ErrInvalid
}

// staticMonitor is a minimal default-interface monitor. We never bind to an interface on Android
// (auto_detect_interface is off and VeePeeEn is excluded from its own VPN), but sing-box's network
// manager *pauses* the network when there is no default interface, which silently breaks every UDP
// flow through a proxy outbound (WARP chaining, QUIC, UDP games/calls). So it always reports a
// placeholder interface. Verified 2026-11-23: with nil, WARP-over-proxy never handshakes; with
// this, it does.
type staticMonitor struct {
	mu        sync.Mutex
	callbacks list.List[tun.DefaultInterfaceUpdateCallback]
	mine      []string
}

func (m *staticMonitor) Start() error { return nil }
func (m *staticMonitor) Close() error { return nil }
func (m *staticMonitor) DefaultInterface() *control.Interface {
	return &control.Interface{Index: 1, MTU: 1500, Name: "android-default"}
}
func (m *staticMonitor) OverrideAndroidVPN() bool { return false }
func (m *staticMonitor) AndroidVPNEnabled() bool  { return false }
func (m *staticMonitor) RegisterCallback(cb tun.DefaultInterfaceUpdateCallback) *list.Element[tun.DefaultInterfaceUpdateCallback] {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.callbacks.PushBack(cb)
}
func (m *staticMonitor) UnregisterCallback(e *list.Element[tun.DefaultInterfaceUpdateCallback]) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.callbacks.Remove(e)
}
func (m *staticMonitor) RegisterMyInterface(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mine = append(m.mine, name)
}
func (m *staticMonitor) MyInterfaces() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string{}, m.mine...)
}
