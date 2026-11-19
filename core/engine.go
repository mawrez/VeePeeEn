package core

import (
	"context"
	"time"
)

// Engine runs sing-box configs. On Windows it is the sing-box.exe sidecar (*SingBox); on Android it is
// an in-process sing-box (see the mobile module), so the tester and connector work unchanged on both.
type Engine interface {
	// Check validates a config the way `sing-box check` does; the error names the bad outbound
	// ("outbounds[3]" / "[n12]") so callers can drop it and retry.
	Check(ctx context.Context, cfg any) error
	// Start runs a config. Startup failures may be reported by Instance.WaitReady instead.
	Start(cfg map[string]any, apiPort int, secret string, onLog func(string)) (Instance, error)
	Version() string
}

// Instance is one running sing-box config.
type Instance interface {
	WaitReady(ctx context.Context, timeout time.Duration) error
	Stop()
	Done() <-chan struct{}
	Tail() string
	Traffic(ctx context.Context, fn func(up, down int64)) error
}

var _ Engine = (*SingBox)(nil)
var _ Instance = (*Proc)(nil)
