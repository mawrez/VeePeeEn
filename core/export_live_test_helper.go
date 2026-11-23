//go:build live

package core

// WarpEndpointForTest exposes warpEndpoint to the mobile live test.
func WarpEndpointForTest(acc *WarpAccount, ep, detour string) map[string]any {
	return warpEndpoint(acc, ep, detour)
}
