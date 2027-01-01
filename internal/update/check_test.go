package update

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestIsNewer(t *testing.T) {
	for _, tt := range []struct {
		current, latest string
		want            bool
	}{
		{"0.1.0", "v0.1.1", true},
		{"v0.1.1", "0.1.1", false},
		{"1.10.0", "1.9.0", false},
		{"1.0.0-rc.9", "1.0.0-rc.10", true},
		{"1.0.0-rc.10", "1.0.0", true},
		{"1.0.0+old", "1.0.0+new", false},
		{"1.0.0-rc.01", "1.0.0", false},
		{"1.0.0", "1.0", false},
		{"dev", "v0.1.1", false},
		{"v0.1.1-dirty", "v0.1.1", false},
		{"v0.1.1-dirty", "v0.1.2", true},
		{"f8b17f2-dirty", "v0.1.1", false},
	} {
		if got := IsNewer(tt.current, tt.latest); got != tt.want {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", tt.current, tt.latest, got, tt.want)
		}
	}
}

func TestCheckCacheAndRefresh(t *testing.T) {
	t.Setenv("BSWARM_NO_UPDATE_CHECK", "")
	home := t.TempDir()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch requests.Add(1) {
		case 1:
			fmt.Fprint(w, `{"tag_name":"v1.2.0","html_url":"https://example.com/release"}`)
		case 2:
			fmt.Fprint(w, `{"tag_name":"v1.3.0","html_url":"https://example.com/new"}`)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	checker := Checker{Endpoint: server.URL}
	ctx := context.Background()

	if got := CheckCached(home, "1.0.0"); got != (CheckResult{Current: "1.0.0"}) {
		t.Fatalf("empty cache = %+v", got)
	}
	first := checker.Check(ctx, home, "1.0.0", false)
	if first.Latest != "v1.2.0" || !first.UpdateAvailable || first.FromCache || first.ReleaseURL == "" || first.CheckedAt == "" {
		t.Fatalf("first check = %+v", first)
	}
	cached := checker.Check(ctx, home, "1.2.0", false)
	if !cached.FromCache || cached.UpdateAvailable || cached.CheckedAt != first.CheckedAt || requests.Load() != 1 {
		t.Fatalf("cache for upgraded build = %+v, requests = %d", cached, requests.Load())
	}
	refreshed := checker.Check(ctx, home, "1.2.0", true)
	if refreshed.Latest != "v1.3.0" || refreshed.FromCache || !refreshed.UpdateAvailable {
		t.Fatalf("forced refresh = %+v", refreshed)
	}
	writeCache(home, cacheEntry{release: release{Tag: refreshed.Latest}, CheckedAt: time.Now().Add(-cacheTTL)})
	if got := CheckCached(home, "1.2.0"); got.Latest != "" {
		t.Fatalf("expired cache = %+v", got)
	}
	fallback := checker.Check(ctx, home, "1.2.0", false)
	if !fallback.FromCache || fallback.Latest != "v1.3.0" || requests.Load() != 3 {
		t.Fatalf("fallback = %+v, requests = %d", fallback, requests.Load())
	}
	if got := checker.Check(ctx, home, "dev", true); got != (CheckResult{Current: "dev"}) || requests.Load() != 3 {
		t.Fatalf("dev check = %+v, requests = %d", got, requests.Load())
	}
	t.Setenv("BSWARM_NO_UPDATE_CHECK", "1")
	if got := checker.Check(ctx, home, "1.2.0", true); got != (CheckResult{Current: "1.2.0"}) || requests.Load() != 3 {
		t.Fatalf("disabled check = %+v, requests = %d", got, requests.Load())
	}
}
