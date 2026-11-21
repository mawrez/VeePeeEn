package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.2.0", "1.1.1", 1}, {"v1.2.0", "1.2.0", 0}, {"1.10.0", "1.9.9", 1}, {"1.2", "1.2.0", 0},
		{"1.2.0-beta.1", "1.2.0", -1}, {"1.2.0", "1.2.0-rc.1", 1}, {"garbage", "1.0.0", -1}, {"2.0.0", "", 1},
	}
	for _, c := range cases {
		if got := CompareSemver(c.a, c.b); got != c.want {
			t.Errorf("CompareSemver(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

var modTime = time.Unix(1700000000, 0)

// fakeReleases serves latest.json, the release by tag, a release asset that redirects to another
// host (which must not see the token) and the committed copy.
func fakeReleases(t *testing.T, payload []byte, assetOK bool) (*httptest.Server, *httptest.Server) {
	sum := sha256.Sum256(payload)
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("token leaked to redirect host")
		}
		http.ServeContent(w, r, "setup.exe", modTime, strings.NewReader(string(payload)))
	}))
	var api *httptest.Server
	api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/contents/latest.json":
			fmt.Fprintf(w, `{"version":"9.9.9","notes":"n","windows":{"name":"VeePeeEn-9.9.9-setup.exe","sha256":"%s","size":%d}}`, hex.EncodeToString(sum[:]), len(payload))
		case "/releases/tags/v9.9.9":
			fmt.Fprint(w, `{"assets":[{"id":7,"name":"VeePeeEn-9.9.9-setup.exe"}]}`)
		case "/releases/assets/7":
			if !assetOK {
				w.WriteHeader(502)
				return
			}
			http.Redirect(w, r, cdn.URL+"/signed", http.StatusFound)
		case "/contents/v9.9.9/VeePeeEn-9.9.9-setup.exe":
			http.ServeContent(w, r, "setup.exe", modTime, strings.NewReader(string(payload)))
		default:
			w.WriteHeader(404)
		}
	}))
	return api, cdn
}

func TestCheckAndDownload(t *testing.T) {
	payload := []byte(strings.Repeat("VeePeeEn installer bytes ", 20000))
	for _, assetOK := range []bool{true, false} {
		api, cdn := fakeReleases(t, payload, assetOK)
		old := updateAPIBase
		updateAPIBase = api.URL
		ctx := context.Background()
		if _, err := CheckUpdate(ctx, "1.2.0", "", ""); err != ErrUpdaterDisabled {
			t.Fatalf("empty token should disable: %v", err)
		}
		info, err := CheckUpdate(ctx, "1.2.0", "tok", "")
		if err != nil || !info.Available || info.Version != "9.9.9" || info.Path != "v9.9.9/VeePeeEn-9.9.9-setup.exe" {
			t.Fatalf("check: %+v %v", info, err)
		}
		dir := t.TempDir()
		// simulate an interrupted earlier download to exercise Range resume
		_ = os.WriteFile(dir+"/VeePeeEn-9.9.9-setup.exe.part", payload[:1000], 0o644)
		var last DownloadProgress
		p, err := DownloadUpdate(ctx, info, "tok", dir, "", func(d DownloadProgress) { last = d })
		if err != nil {
			t.Fatalf("download (assetOK=%v): %v", assetOK, err)
		}
		if last.Done != int64(len(payload)) {
			t.Errorf("progress %+v", last)
		}
		b, _ := os.ReadFile(p)
		if string(b) != string(payload) {
			t.Fatal("payload mismatch")
		}
		// bad checksum must be refused
		bad := info
		bad.SHA256 = strings.Repeat("0", 64)
		bad.Version = "9.9.8"
		if _, err := DownloadUpdate(ctx, bad, "tok", t.TempDir(), "", nil); err == nil || !strings.Contains(err.Error(), "checksum") {
			t.Errorf("want checksum error, got %v", err)
		}
		updateAPIBase = old
		api.Close()
		cdn.Close()
	}
}
