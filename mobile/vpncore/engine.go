package vpncore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	sjson "github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/service"
	"github.com/sagernet/sing/service/filemanager"

	"veepeeen/core"
)

// inprocEngine runs sing-box configs inside this process (Android has no sidecar binary).
// It implements core.Engine, so the shared tester and connector work unchanged.
type inprocEngine struct {
	dataDir string
	tmpDir  string
	// platform is the adapter.PlatformInterface handed to sing-box. Test instances get a stub
	// (no TUN); the live connection gets one that opens the TUN through the VpnService.
	platform func() adapter.PlatformInterface
}

var _ core.Engine = (*inprocEngine)(nil)

func (e *inprocEngine) baseContext() context.Context {
	dnsRegistry := include.DNSTransportRegistry()
	// Android has no /etc/resolv.conf: sing-box's "local" DNS server would fail there. Replace it
	// with one that asks the system resolver (bionic getaddrinfo through Go's cgo resolver), which
	// uses the phone's own DNS on the underlying network (our app is excluded from the VPN).
	dns.RegisterTransport[option.LocalDNSServerOptions](dnsRegistry, C.DNSTypeLocal, newSystemDNSTransport)
	ctx := context.Background()
	ctx = filemanager.WithDefault(ctx, e.dataDir, e.tmpDir, os.Getuid(), os.Getgid())
	ctx = box.Context(ctx, include.InboundRegistry(), include.OutboundRegistry(), include.EndpointRegistry(),
		dnsRegistry, include.ServiceRegistry(), include.CertificateProviderRegistry())
	ctx = service.ContextWith[adapter.PlatformInterface](ctx, e.platform())
	return ctx
}

var cacheSeq atomic.Int64

// parse decodes cfg. sing-box always opens a cache file when a PlatformLogWriter is set, and that
// file remembers selector choices across boxes: a WARP fallback or a failover switch would then
// carry over to the next connection (even to a different server). Every box therefore gets its
// own throw-away cache file, returned so the caller can delete it.
func (e *inprocEngine) parse(ctx context.Context, cfg any) (option.Options, string, error) {
	b, err := json.Marshal(cfg)
	if err != nil {
		return option.Options{}, "", err
	}
	opts, err := sjson.UnmarshalExtendedContext[option.Options](ctx, b)
	if err != nil {
		return option.Options{}, "", fmt.Errorf("decode config: %w", err)
	}
	dir := e.tmpDir
	if dir == "" {
		dir = os.TempDir()
	}
	path := filepath.Join(dir, fmt.Sprintf("sbcache-%d-%d.db", os.Getpid(), cacheSeq.Add(1)))
	_ = os.Remove(path)
	if opts.Experimental == nil {
		opts.Experimental = &option.ExperimentalOptions{}
	}
	opts.Experimental.CacheFile = &option.CacheFileOptions{Path: path}
	return opts, path, nil
}

// Check builds (but does not start) a box from cfg, like `sing-box check`.
func (e *inprocEngine) Check(ctx context.Context, cfg any) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("sing-box panic: %v", r)
		}
	}()
	bctx, cancel := context.WithCancel(e.baseContext())
	defer cancel()
	opts, cachePath, err := e.parse(bctx, cfg)
	if err != nil {
		return err
	}
	defer os.Remove(cachePath)
	instance, err := box.New(box.Options{Context: bctx, Options: opts, PlatformLogWriter: discardWriter{}})
	if err != nil {
		return err
	}
	_ = instance.Close()
	return nil
}

func (e *inprocEngine) Version() string { return "sing-box " + C.Version + " (in-process)" }

// Start creates and starts a box. Startup errors are returned by WaitReady (like a sidecar that exits
// at startup), so the tester's "drop the outbound that broke it and retry" logic keeps working.
func (e *inprocEngine) Start(cfg map[string]any, apiPort int, secret string, onLog func(string)) (core.Instance, error) {
	inst := &instance{apiPort: apiPort, secret: secret, done: make(chan struct{}), onLog: onLog}
	func() {
		defer func() {
			if r := recover(); r != nil {
				inst.startErr = fmt.Errorf("sing-box panic: %v", r)
			}
		}()
		bctx, cancel := context.WithCancel(e.baseContext())
		inst.cancel = cancel
		opts, cachePath, err := e.parse(bctx, cfg)
		if err != nil {
			inst.startErr = err
			return
		}
		inst.cachePath = cachePath
		b, err := box.New(box.Options{Context: bctx, Options: opts, PlatformLogWriter: inst})
		if err != nil {
			inst.startErr = err
			return
		}
		if err := b.Start(); err != nil {
			_ = b.Close()
			inst.startErr = err
			return
		}
		inst.box = b
	}()
	if inst.startErr != nil {
		if inst.cancel != nil {
			inst.cancel()
		}
		if inst.cachePath != "" {
			_ = os.Remove(inst.cachePath)
		}
		inst.closeDone()
	}
	return inst, nil
}

type discardWriter struct{}

func (discardWriter) WriteMessage(level log.Level, message string) {}

// instance is one running in-process box.
type instance struct {
	box       *box.Box
	cancel    context.CancelFunc
	cachePath string
	startErr  error
	apiPort   int
	secret    string
	onLog     func(string)

	mu       sync.Mutex
	tail     []string
	done     chan struct{}
	doneOnce sync.Once
	stopOnce sync.Once
}

var _ core.Instance = (*instance)(nil)

func (i *instance) WriteMessage(level log.Level, message string) {
	line := strings.TrimRight(message, "\r\n")
	i.mu.Lock()
	i.tail = append(i.tail, line)
	if len(i.tail) > 60 {
		i.tail = i.tail[len(i.tail)-60:]
	}
	cb := i.onLog
	i.mu.Unlock()
	if cb != nil {
		cb(line)
	}
}

func (i *instance) closeDone() { i.doneOnce.Do(func() { close(i.done) }) }

func (i *instance) WaitReady(ctx context.Context, timeout time.Duration) error {
	if i.startErr != nil {
		return fmt.Errorf("sing-box failed to start: %v", i.startErr)
	}
	if i.box == nil {
		return errors.New("sing-box not running")
	}
	return nil
}

func (i *instance) Stop() {
	i.stopOnce.Do(func() {
		if i.box != nil {
			done := make(chan struct{})
			go func() {
				defer func() { _ = recover(); close(done) }()
				_ = i.box.Close()
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
			}
		}
		if i.cancel != nil {
			i.cancel()
		}
		if i.cachePath != "" {
			_ = os.Remove(i.cachePath)
		}
		i.closeDone()
	})
}

func (i *instance) Done() <-chan struct{} { return i.done }

func (i *instance) Tail() string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return strings.Join(i.tail, "\n")
}

func (i *instance) Traffic(ctx context.Context, fn func(up, down int64)) error {
	if i.box == nil {
		return errors.New("not running")
	}
	return core.ClashTraffic(ctx, i.apiPort, i.secret, fn)
}
