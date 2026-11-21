package core

import (
	"context"
	"os/exec"
	"time"
)

// PrepareChild hides the console window of a helper process (call before Start).
func PrepareChild(cmd *exec.Cmd) { hideWindow(cmd) }

// AttachChild puts a started helper process in VeePeeEn's kill-on-close job (Windows), so it dies
// with the app even after a crash.
func AttachChild(cmd *exec.Cmd) { attachChild(cmd) }

// ExitTrace asks Cloudflare which IP / country the traffic leaves from (~1 KB). proxy "" = direct
// (with an OpenVPN tunnel up that is the tunnel's exit).
func ExitTrace(ctx context.Context, proxy string) (ip, cc string, err error) {
	return cfTrace(ctx, httpClient(proxy, 10*time.Second))
}

// ExitFraud runs the same cleanliness check the tester uses on an exit IP (on demand).
func ExitFraud(ctx context.Context, proxy, ip string, keys FraudKeys) *FraudInfo {
	return CheckFraud(ctx, httpClient(proxy, 15*time.Second), ip, nil, keys)
}
