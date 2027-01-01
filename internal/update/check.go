// Package update checks the latest bridgeSwarm release and caches it locally.
package update

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	defaultEndpoint = "https://api.github.com/repos/cooodyli/bridgeSwarm/releases/latest"
	cacheName       = "update-check.json"
	cacheTTL        = 24 * time.Hour
)

type CheckResult struct {
	Current         string `json:"current"`
	Latest          string `json:"latest"`
	UpdateAvailable bool   `json:"update_available"`
	ReleaseURL      string `json:"release_url"`
	CheckedAt       string `json:"checked_at"`
	FromCache       bool   `json:"from_cache"`
}

// Checker optionally overrides the release endpoint. Its zero value uses GitHub.
type Checker struct {
	Endpoint string
}

type release struct {
	Tag string `json:"tag_name"`
	URL string `json:"html_url"`
}

type cacheEntry struct {
	release
	CheckedAt time.Time `json:"checked_at"`
}

var (
	semver = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)
	digits = regexp.MustCompile(`^[0-9]+$`)
)

func parseVersion(version string) []string {
	cleaned := strings.TrimSuffix(strings.TrimSpace(version), "-dirty")
	parts := semver.FindStringSubmatch(cleaned)
	if parts == nil {
		return nil
	}
	for _, id := range strings.Split(parts[4], ".") {
		if len(id) > 1 && id[0] == '0' && digits.MatchString(id) {
			return nil
		}
	}
	return parts
}

// IsNewer reports whether latest has higher semantic version precedence.
func IsNewer(current, latest string) bool {
	a, b := parseVersion(current), parseVersion(latest)
	if a == nil || b == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		if a[i] != b[i] {
			return numberLess(a[i], b[i])
		}
	}
	if a[4] == "" || b[4] == "" {
		return a[4] != "" && b[4] == ""
	}
	preA, preB := strings.Split(a[4], "."), strings.Split(b[4], ".")
	for i := 0; i < min(len(preA), len(preB)); i++ {
		x, y := preA[i], preB[i]
		if x == y {
			continue
		}
		numX, numY := digits.MatchString(x), digits.MatchString(y)
		switch {
		case numX && numY:
			return numberLess(x, y)
		case numX != numY:
			return numX
		default:
			return x < y
		}
	}
	return len(preA) < len(preB)
}

func numberLess(a, b string) bool {
	if len(a) != len(b) {
		return len(a) < len(b)
	}
	return a < b
}

func enabled(current string) bool {
	return os.Getenv("BSWARM_NO_UPDATE_CHECK") != "1" && parseVersion(current) != nil
}

// CheckCached reads a fresh cached release without making a network request.
func CheckCached(home, current string) CheckResult {
	if enabled(current) {
		if entry := readCache(home); entry.fresh() {
			return entry.result(current, true)
		}
	}
	return CheckResult{Current: current}
}

// Check uses the default release endpoint and falls back to cached data on failure.
func Check(ctx context.Context, home, current string, force bool) CheckResult {
	return (Checker{}).Check(ctx, home, current, force)
}

func (c Checker) Check(ctx context.Context, home, current string, force bool) CheckResult {
	if !enabled(current) {
		return CheckResult{Current: current}
	}
	entry := readCache(home)
	if !force && entry.fresh() {
		return entry.result(current, true)
	}
	if latest, ok := c.fetch(ctx); ok {
		entry = cacheEntry{release: latest, CheckedAt: time.Now().UTC()}
		writeCache(home, entry)
		return entry.result(current, false)
	}
	return entry.result(current, true)
}

func (c Checker) fetch(ctx context.Context) (release, bool) {
	endpoint := c.Endpoint
	if endpoint == "" {
		endpoint = defaultEndpoint
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return release{}, false
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	client := http.Client{Timeout: 2 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return release{}, false
	}
	defer resp.Body.Close()
	var latest release
	if resp.StatusCode != http.StatusOK ||
		json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&latest) != nil ||
		parseVersion(latest.Tag) == nil {
		return release{}, false
	}
	return latest, true
}

func readCache(home string) cacheEntry {
	var entry cacheEntry
	if home == "" {
		return entry
	}
	data, err := os.ReadFile(filepath.Join(home, cacheName))
	if err != nil || json.Unmarshal(data, &entry) != nil ||
		parseVersion(entry.Tag) == nil || entry.CheckedAt.IsZero() {
		return cacheEntry{}
	}
	return entry
}

func writeCache(home string, entry cacheEntry) {
	if home == "" || os.MkdirAll(home, 0700) != nil {
		return
	}
	f, err := os.CreateTemp(home, ".update-check-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	writeErr := json.NewEncoder(f).Encode(entry)
	closeErr := f.Close()
	if writeErr == nil && closeErr == nil {
		_ = os.Rename(f.Name(), filepath.Join(home, cacheName))
	}
}

func (entry cacheEntry) fresh() bool {
	age := time.Since(entry.CheckedAt)
	return age >= 0 && age < cacheTTL
}

func (entry cacheEntry) result(current string, cached bool) CheckResult {
	if entry.CheckedAt.IsZero() {
		return CheckResult{Current: current}
	}
	return CheckResult{
		Current: current, Latest: entry.Tag, UpdateAvailable: IsNewer(current, entry.Tag),
		ReleaseURL: entry.URL, CheckedAt: entry.CheckedAt.Format(time.RFC3339Nano), FromCache: cached,
	}
}
