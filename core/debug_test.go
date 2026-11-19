package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// go test ./core -run TestDebugSamples -v  (SUBDIR=dir with raw subscription files)
func TestDebugSamples(t *testing.T) {
	dir := os.Getenv("SUBDIR")
	if dir == "" {
		t.Skip("SUBDIR not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	shown := map[string]int{}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for _, l := range DecodeSubscription(b) {
			_, err := ParseLink(l)
			if err == nil {
				continue
			}
			k := err.Error()
			if len(k) > 40 {
				k = k[:40]
			}
			if strings.HasPrefix(k, "unsupported: transport:xhttp") || strings.HasPrefix(k, "unsupported: vless-enc") {
				continue
			}
			if shown[k] < 2 {
				shown[k]++
				fmt.Printf("ERR %s\n   %.220s\n", err, l)
			}
		}
	}
}
