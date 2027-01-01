package board

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/cooodyli/bridgeSwarm/internal/update"
)

func TestUpdateEndpoint(t *testing.T) {
	t.Setenv("BSWARM_NO_UPDATE_CHECK", "")
	var requests atomic.Int32
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"tag_name":"v1.%d.0","html_url":"https://example.com/release"}`, requests.Add(1))
	}))
	defer releases.Close()
	handler := NewServer(Config{
		UpdateHome: t.TempDir(), Version: "1.0.0",
		UpdateChecker: update.Checker{Endpoint: releases.URL},
	}).Handler()

	for _, tt := range []struct {
		path, latest string
		cached       bool
	}{
		{"/api/update", "v1.1.0", false},
		{"/api/update", "v1.1.0", true},
		{"/api/update?refresh=1", "v1.2.0", false},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tt.path, nil))
		var got update.CheckResult
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("%s: %v", tt.path, err)
		}
		if w.Code != http.StatusOK || got.Current != "1.0.0" || got.Latest != tt.latest ||
			!got.UpdateAvailable || got.FromCache != tt.cached || got.CheckedAt == "" || got.ReleaseURL == "" {
			t.Errorf("%s: status %d, result %+v", tt.path, w.Code, got)
		}
	}
	if got := requests.Load(); got != 2 {
		t.Errorf("release requests = %d, want 2", got)
	}
}
