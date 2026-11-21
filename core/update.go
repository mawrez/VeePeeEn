package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Release channel: the PRIVATE repo mawrez/VeePeeEn-releases. Every release is mirrored there
// (GitHub release assets + the same files committed under v<ver>/ + latest.json on main). The app
// reads it through the GitHub API with a read-only fine-grained token baked in at build time; a
// build without the token has the updater disabled.
const (
	ReleasesOwner = "mawrez"
	ReleasesRepo  = "VeePeeEn-releases"
)

var updateAPIBase = "https://api.github.com/repos/" + ReleasesOwner + "/" + ReleasesRepo

// ReleaseAsset is one downloadable file in latest.json.
type ReleaseAsset struct {
	Name    string `json:"name"`               // release asset name, e.g. VeePeeEn-1.2.0-setup.exe
	AssetID int64  `json:"asset_id,omitempty"` // optional; resolved by name from the release when absent
	Path    string `json:"path,omitempty"`     // repo path of the committed copy, e.g. v1.2.0/VeePeeEn-1.2.0-setup.exe
	URL     string `json:"url,omitempty"`      // informational (browser URL, needs repo access)
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
}

// ReleaseManifest is latest.json in the releases repo.
type ReleaseManifest struct {
	Version   string          `json:"version"`
	Notes     string          `json:"notes"`
	Published string          `json:"published"`
	Tag       string          `json:"tag,omitempty"`
	Windows   *ReleaseAsset   `json:"windows,omitempty"`
	Android   json.RawMessage `json:"android,omitempty"`
}

// UpdateInfo is what the UI shows.
type UpdateInfo struct {
	Current   string `json:"current"`
	Enabled   bool   `json:"enabled"` // false when this build has no update token
	Available bool   `json:"available"`
	Version   string `json:"version"`
	Notes     string `json:"notes"`
	Published string `json:"published"`
	Tag       string `json:"tag"`
	AssetName string `json:"assetName"`
	AssetID   int64  `json:"assetId"`
	Path      string `json:"path"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
	Via       string `json:"via"` // proxy | direct
	CheckedAt int64  `json:"checkedAt"`
	Error     string `json:"error,omitempty"`
}

// ---------- semver ----------

// ParseSemver parses "v1.2.3", "1.2", "1.2.3-beta.1" into numeric parts + prerelease.
func ParseSemver(v string) ([3]int, string, bool) {
	var out [3]int
	v = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(v), "v"), "V"))
	if v == "" {
		return out, "", false
	}
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	pre := ""
	if i := strings.IndexByte(v, '-'); i >= 0 {
		v, pre = v[:i], v[i+1:]
	}
	parts := strings.Split(v, ".")
	if len(parts) > 3 {
		return out, "", false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, "", false
		}
		out[i] = n
	}
	return out, pre, true
}

// CompareSemver returns -1, 0, 1 (a<b, a==b, a>b). Unparsable versions compare as lowest.
func CompareSemver(a, b string) int {
	va, pa, oka := ParseSemver(a)
	vb, pb, okb := ParseSemver(b)
	switch {
	case !oka && !okb:
		return 0
	case !oka:
		return -1
	case !okb:
		return 1
	}
	for i := 0; i < 3; i++ {
		if va[i] != vb[i] {
			if va[i] < vb[i] {
				return -1
			}
			return 1
		}
	}
	// a release beats its prereleases
	switch {
	case pa == pb:
		return 0
	case pa == "":
		return 1
	case pb == "":
		return -1
	case pa < pb:
		return -1
	default:
		return 1
	}
}

// ---------- check ----------

// ghClient is an HTTP client for api.github.com that never forwards the token to another host
// (asset downloads redirect to a signed objects.githubusercontent.com URL).
func ghClient(proxy string, timeout time.Duration) *http.Client {
	c := httpClient(proxy, timeout)
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if req.URL.Host != via[0].URL.Host {
			req.Header.Del("Authorization")
		}
		return nil
	}
	return c
}

func apiGet(ctx context.Context, c *http.Client, token, path, accept string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", updateAPIBase+path, nil)
	if err != nil {
		return nil, err
	}
	setAPIHeaders(req, token, accept)
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, apiStatusErr(resp)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

func setAPIHeaders(req *http.Request, token, accept string) {
	req.Header.Set("User-Agent", "VeePeeEn-updater")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Authorization", "Bearer "+token)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
}

func apiStatusErr(resp *http.Response) error {
	switch resp.StatusCode {
	case 401:
		return errors.New("update token rejected (HTTP 401) - it may have expired")
	case 403, 429:
		if resp.Header.Get("X-RateLimit-Remaining") == "0" {
			return fmt.Errorf("GitHub rate limit reached (HTTP %d), try later", resp.StatusCode)
		}
		return fmt.Errorf("access denied (HTTP %d)", resp.StatusCode)
	case 404:
		return errors.New("not found (HTTP 404) - no release published yet, or the token cannot read the releases repo")
	}
	return fmt.Errorf("HTTP %d", resp.StatusCode)
}

func checkVia(ctx context.Context, current, token, proxy string) (UpdateInfo, error) {
	c := ghClient(proxy, 20*time.Second)
	info := UpdateInfo{Current: current, Enabled: true}
	b, err := apiGet(ctx, c, token, "/contents/latest.json", "application/vnd.github.raw", 256*1024)
	if err != nil {
		return info, err
	}
	var m ReleaseManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return info, fmt.Errorf("latest.json: %w", err)
	}
	if m.Version == "" {
		return info, errors.New("latest.json has no version")
	}
	info.Version = strings.TrimPrefix(m.Version, "v")
	info.Notes, info.Published, info.Tag = m.Notes, m.Published, m.Tag
	if info.Tag == "" {
		info.Tag = "v" + info.Version
	}
	if w := m.Windows; w != nil {
		info.AssetName, info.AssetID, info.Path, info.Size = w.Name, w.AssetID, w.Path, w.Size
		info.SHA256 = strings.ToLower(strings.TrimSpace(w.SHA256))
		if info.AssetName == "" && w.URL != "" {
			info.AssetName = w.URL[strings.LastIndex(w.URL, "/")+1:]
		}
		if info.AssetName == "" {
			info.AssetName = "VeePeeEn-" + info.Version + "-setup.exe"
		}
		if info.Path == "" {
			info.Path = "v" + info.Version + "/" + info.AssetName
		}
	}
	info.Available = m.Windows != nil && CompareSemver(info.Version, current) > 0
	return info, nil
}

// CheckUpdate reads latest.json from the private releases repo. With a proxy it tries the proxy
// first and falls back to a direct connection. Only a few KB are transferred. An empty token
// means this build has no updater.
func CheckUpdate(ctx context.Context, current, token, proxy string) (UpdateInfo, error) {
	if token == "" {
		return UpdateInfo{Current: current}, ErrUpdaterDisabled
	}
	var lastErr error
	for _, p := range uniqueProxies(proxy) {
		info, err := checkVia(ctx, current, token, p)
		info.Via = map[bool]string{true: "proxy", false: "direct"}[p != ""]
		info.CheckedAt = time.Now().Unix()
		if err == nil {
			return info, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return UpdateInfo{Current: current, Enabled: true, CheckedAt: time.Now().Unix(), Error: lastErr.Error()}, lastErr
}

// ErrUpdaterDisabled is returned by builds without an update token.
var ErrUpdaterDisabled = errors.New("updates are not available in this build")

func uniqueProxies(proxy string) []string {
	if proxy == "" {
		return []string{""}
	}
	return []string{proxy, ""}
}

// resolveAssetID finds the installer's release asset id by name (latest.json may omit the id
// because the release is created after latest.json is pushed).
func resolveAssetID(ctx context.Context, c *http.Client, token string, info UpdateInfo) (int64, error) {
	if info.AssetID > 0 {
		return info.AssetID, nil
	}
	b, err := apiGet(ctx, c, token, "/releases/tags/"+info.Tag, "application/vnd.github+json", 2*1024*1024)
	if err != nil {
		return 0, err
	}
	var rel struct {
		Assets []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(b, &rel); err != nil {
		return 0, err
	}
	for _, a := range rel.Assets {
		if strings.EqualFold(a.Name, info.AssetName) {
			return a.ID, nil
		}
	}
	return 0, fmt.Errorf("release %s has no asset %s", info.Tag, info.AssetName)
}

// ---------- download ----------

// DownloadProgress is emitted while the installer downloads.
type DownloadProgress struct {
	Done   int64  `json:"done"`
	Total  int64  `json:"total"`
	Source string `json:"source"`
}

// ErrNoChecksum is returned when no sha256 is published for the installer.
var ErrNoChecksum = errors.New("the release publishes no SHA-256 for the installer, refusing to install an unverified file")

// DownloadUpdate fetches the installer into dir and verifies its SHA-256. Sources, each through
// the proxy first and then direct: the release asset (API, redirected to a signed download URL),
// then the copy committed under v<ver>/ (contents API, raw). Partial downloads resume with a Range
// request; a file already downloaded and verified is reused without any traffic.
func DownloadUpdate(ctx context.Context, info UpdateInfo, token, dir, proxy string, onProgress func(DownloadProgress)) (string, error) {
	if token == "" {
		return "", ErrUpdaterDisabled
	}
	want := strings.ToLower(strings.TrimSpace(info.SHA256))
	if len(want) != 64 {
		return "", ErrNoChecksum
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	final := filepath.Join(dir, "VeePeeEn-"+info.Version+"-setup.exe")
	part := final + ".part"
	if sum, err := fileSHA256(final); err == nil && sum == want {
		return final, nil
	}
	_ = os.Remove(final)

	var errs []string
	for _, p := range uniqueProxies(proxy) {
		via := map[bool]string{true: "proxy", false: "direct"}[p != ""]
		c := ghClient(p, 0) // no overall timeout: large file on a slow line; ctx + stall watchdog cancel
		c.Transport.(*http.Transport).ResponseHeaderTimeout = 30 * time.Second

		type source struct{ label, path, accept string }
		var sources []source
		if id, err := resolveAssetID(ctx, c, token, info); err == nil {
			sources = append(sources, source{"release asset", fmt.Sprintf("/releases/assets/%d", id), "application/octet-stream"})
		} else {
			errs = append(errs, fmt.Sprintf("release asset (%s): %v", via, err))
		}
		if info.Path != "" {
			sources = append(sources, source{"repo copy", "/contents/" + info.Path, "application/vnd.github.raw"})
		}
		for _, src := range sources {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			err := downloadOne(ctx, c, token, updateAPIBase+src.path, src.accept, part, info.Size, func(d DownloadProgress) {
				d.Source = src.label + " · " + via
				if onProgress != nil {
					onProgress(d)
				}
			})
			if err == nil {
				sum, serr := fileSHA256(part)
				if serr != nil {
					return "", serr
				}
				if sum != want {
					_ = os.Remove(part)
					errs = append(errs, fmt.Sprintf("%s (%s): checksum mismatch", src.label, via))
					continue
				}
				if err := os.Rename(part, final); err != nil {
					return "", err
				}
				return final, nil
			}
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			errs = append(errs, fmt.Sprintf("%s (%s): %v", src.label, via, err))
		}
	}
	return "", fmt.Errorf("download failed: %s", strings.Join(errs, "; "))
}

func downloadOne(ctx context.Context, c *http.Client, token, u, accept, part string, size int64, onProgress func(DownloadProgress)) error {
	var have int64
	if st, err := os.Stat(part); err == nil {
		have = st.Size()
		if size > 0 && have >= size {
			// complete (or oversized) leftover: verify happens in the caller; restart if oversized
			if have == size {
				return nil
			}
			_ = os.Remove(part)
			have = 0
		}
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return err
	}
	setAPIHeaders(req, token, accept)
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	switch {
	case resp.StatusCode == http.StatusPartialContent && have > 0:
		flags |= os.O_APPEND
	case resp.StatusCode == http.StatusOK:
		have = 0
		flags |= os.O_TRUNC
	default:
		if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
			_ = os.Remove(part)
		}
		return apiStatusErr(resp)
	}
	total := size
	if total <= 0 && resp.ContentLength > 0 {
		total = have + resp.ContentLength
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	done := have
	if onProgress != nil {
		onProgress(DownloadProgress{Done: done, Total: total})
	}
	// stall watchdog: abort if nothing arrives for 45s
	stall := time.AfterFunc(45*time.Second, func() { resp.Body.Close() })
	defer stall.Stop()
	buf := make([]byte, 64*1024)
	last := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			stall.Reset(45 * time.Second)
			if _, werr := f.Write(buf[:n]); werr != nil {
				return werr
			}
			done += int64(n)
			if total > 0 && done > total {
				_ = f.Close()
				_ = os.Remove(part)
				return errors.New("server sent more data than the published size")
			}
			if onProgress != nil && time.Since(last) > 150*time.Millisecond {
				last = time.Now()
				onProgress(DownloadProgress{Done: done, Total: total})
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("connection dropped at %s: %v", FmtMB(done), rerr)
		}
	}
	if onProgress != nil {
		onProgress(DownloadProgress{Done: done, Total: total})
	}
	if total > 0 && done < total {
		return fmt.Errorf("incomplete download (%d of %d bytes)", done, total)
	}
	return nil
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
