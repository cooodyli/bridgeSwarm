package board

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/cooodyli/bridgeSwarm/internal/update"
)

const DefaultAddr = "127.0.0.1:19388"

// Config configures the unified Hive Board HTTP server.
type Config struct {
	// Addr is the listen address (default "127.0.0.1:19388").
	Addr string
	// BridgeSwarmRoot is the root directory containing bridgeSwarm swarms
	// (default "~/.bridgeswarm/swarms" or "$BSWARM_HOME/swarms").
	BridgeSwarmRoot string
	// UpdateHome is the bridgeSwarm data root for the shared release cache.
	UpdateHome string
	// Version is the running bridgeSwarm build version.
	Version string
	// UpdateChecker optionally configures the release endpoint.
	UpdateChecker update.Checker
	// AGYBrainRoots overrides the AGY brain directories scanned for native AGY swarms.
	// When nil, DefaultAGYBrainRoots() is used. Set to []string{} to disable AGY scanning.
	AGYBrainRoots []string
	// LiveStatus is an optional provider for real-time member status (e.g. T3 SQLite reader).
	LiveStatus LiveStatusProvider
	// BuiltinOverview enables the built-in Overview tab (default true).
	BuiltinOverview *bool
	// GraphTab enables the Graph/Hive tab (default true).
	GraphTab *bool
	// RawTab enables the Raw tab (default true).
	RawTab *bool
	// StallIdleThreshold is the idle duration after the latest non-control board
	// message before a swarm is classified as stalled (default 3m).
	StallIdleThreshold time.Duration
	// StallCheckInterval enables the optional background stall watcher during
	// ListenAndServe when > 0 (default 0 = passive/on-demand only).
	StallCheckInterval time.Duration
	// StallCooldown is the minimum duration between repeated stall notifications
	// for the same unchanged stall signature (default 10m).
	StallCooldown time.Duration
	// StallMaxNudges is the maximum number of notifications per unchanged stall
	// signature before backing off completely (default 3).
	StallMaxNudges int
	// OnStall is an optional callback invoked by the background stall watcher
	// whenever a stall passes backoff/dedup checks.
	OnStall func(ctx context.Context, report StallReport)
}

// Server is the unified Hive Board HTTP server.
type Server struct {
	cfg           Config
	assets        map[string]cachedAsset
	mux           *http.ServeMux
	stallDetector *StallDetector
}

// NewServer creates a new Board HTTP server with the given config.
func NewServer(cfg Config) *Server {
	if cfg.Addr == "" {
		cfg.Addr = DefaultAddr
	}
	s := &Server{
		cfg:    cfg,
		assets: loadStaticAssets(),
		mux:    http.NewServeMux(),
		stallDetector: NewStallDetector(StallDetectorConfig{
			IdleThreshold: cfg.StallIdleThreshold,
			Cooldown:      cfg.StallCooldown,
			MaxNudges:     cfg.StallMaxNudges,
		}),
	}
	s.registerRoutes()
	return s
}

func (s *Server) builtinOverview() bool {
	if s.cfg.BuiltinOverview == nil {
		return true
	}
	return *s.cfg.BuiltinOverview
}

func (s *Server) graphTab() bool {
	if s.cfg.GraphTab == nil {
		return true
	}
	return *s.cfg.GraphTab
}

func (s *Server) rawTab() bool {
	if s.cfg.RawTab == nil {
		return true
	}
	return *s.cfg.RawTab
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("/health", s.handleHealth)
	s.mux.HandleFunc("/preload.js", s.handlePreload)
	s.mux.HandleFunc("/api/update", s.handleUpdate)
	s.mux.HandleFunc("/api/swarms", s.handleSwarms)
	s.mux.HandleFunc("/api/swarm", s.handleSwarm)
	s.mux.HandleFunc("/api/swarm/stall", s.handleSwarmStall)
	s.mux.HandleFunc("/api/swarm/raw", s.handleSwarmRaw)
	s.mux.HandleFunc("/api/swarm/messages", s.handleSwarmMessages)
	s.mux.HandleFunc("/", s.handleStatic)
}

// Handler returns the http.Handler with CORS middleware for embedding or testing.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		s.mux.ServeHTTP(w, r)
	})
}

// ListenAndServe starts the HTTP server on cfg.Addr and blocks until ctx is
// canceled or the server returns an unexpected error.
func (s *Server) ListenAndServe(ctx context.Context) error {
	if s.cfg.StallCheckInterval > 0 {
		watchCtx, watchCancel := context.WithCancel(ctx)
		defer watchCancel()
		s.StartStallWatcher(watchCtx, s.cfg.StallCheckInterval, s.cfg.OnStall)
	}

	httpSrv := &http.Server{
		Addr:              s.cfg.Addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		err := httpSrv.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
		return nil
	case err := <-errCh:
		return err
	}
}

func setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, If-None-Match")
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	result := s.cfg.UpdateChecker.Check(r.Context(), s.cfg.UpdateHome, s.cfg.Version, r.URL.Query().Get("refresh") == "1")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"service": "bridgeswarm-board",
	})
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	asset, ok := s.assets[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	serveStaticAsset(w, r, asset)
}

func (s *Server) handleSwarms(w http.ResponseWriter, r *http.Request) {
	swarms := s.DiscoverSwarms(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"swarms": swarms,
	})
}

func querySwarmID(r *http.Request) string {
	q := r.URL.Query()
	if id := q.Get("conversationId"); id != "" {
		return id
	}
	return q.Get("id")
}

func (s *Server) handleSwarm(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	convID := querySwarmID(r)
	if !isValidSwarmID(convID) {
		var cid *string
		if convID != "" {
			cid = &convID
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"conversationId": cid,
			"swarm":          nil,
			"member":         nil,
		})
		return
	}

	loc, member, found := s.ResolveSwarm(convID)
	if !found {
		writeJSON(w, http.StatusOK, map[string]any{
			"conversationId": convID,
			"swarm":          nil,
			"member":         nil,
		})
		return
	}

	omitRaw := q.Get("omitRaw") == "1" || q.Get("omitRaw") == "true"
	snap := s.buildSnapshot(r.Context(), loc, convID, member, !omitRaw)

	quotedETag := `"` + snap.ETag + `"`
	w.Header().Set("ETag", quotedETag)

	// Standard HTTP 304 Not Modified support.
	if inm := r.Header.Get("If-None-Match"); inm != "" && (inm == quotedETag || inm == snap.ETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	// AGY app.js query-param ETag polling support (?etag=...).
	if reqETag := q.Get("etag"); reqETag != "" && reqETag == snap.ETag {
		var memberPtr *string
		if member != "" {
			m := member
			memberPtr = &m
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"conversationId": convID,
			"swarm":          loc.ID,
			"member":         memberPtr,
			"unchanged":      true,
			"etag":           snap.ETag,
		})
		return
	}

	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleSwarmStall(w http.ResponseWriter, r *http.Request) {
	convID := querySwarmID(r)
	if !isValidSwarmID(convID) {
		var cid *string
		if convID != "" {
			cid = &convID
		}
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error":          "swarm not found",
			"conversationId": cid,
			"stalled":        false,
		})
		return
	}

	loc, _, found := s.ResolveSwarm(convID)
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error":          "swarm not found",
			"conversationId": convID,
			"stalled":        false,
		})
		return
	}

	swarmSnap := s.buildEnrichedSwarmSnapshot(r.Context(), loc)
	report := AnalyzeStall(swarmSnap, StallOptions{
		IdleThreshold: s.stallIdleThreshold(),
	})
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleSwarmRaw(w http.ResponseWriter, r *http.Request) {
	convID := querySwarmID(r)
	if !isValidSwarmID(convID) {
		var cid *string
		if convID != "" {
			cid = &convID
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"conversationId": cid,
			"swarm":          nil,
			"raw":            nil,
		})
		return
	}

	loc, _, found := s.ResolveSwarm(convID)
	if !found {
		writeJSON(w, http.StatusOK, map[string]any{
			"conversationId": convID,
			"swarm":          nil,
			"raw":            nil,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"conversationId": convID,
		"swarm":          loc.ID,
		"raw":            readRawFiles(loc),
	})
}

func (s *Server) handleSwarmMessages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	convID := querySwarmID(r)
	if !isValidSwarmID(convID) {
		var cid *string
		if convID != "" {
			cid = &convID
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"conversationId": cid,
			"swarm":          nil,
			"messages":       []MessageSnapshot{},
		})
		return
	}

	loc, member, found := s.ResolveSwarm(convID)
	if !found {
		writeJSON(w, http.StatusOK, map[string]any{
			"conversationId": convID,
			"swarm":          nil,
			"messages":       []MessageSnapshot{},
		})
		return
	}

	snap := s.buildSnapshot(r.Context(), loc, convID, member, false)
	before, _ := strconv.Atoi(q.Get("before"))
	beforeSeq, _ := strconv.Atoi(q.Get("beforeSeq"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	rosterKey := q.Get("rosterKey")

	if rosterKey == "" || rosterKey != snap.RosterKey || before <= 0 || before >= len(snap.Messages) || snap.Messages[before].Seq != beforeSeq {
		writeJSON(w, http.StatusOK, map[string]any{
			"conversationId": convID,
			"swarm":          loc.ID,
			"stale":          true,
			"rosterKey":      snap.RosterKey,
		})
		return
	}

	start := 0
	if limit > 0 && before-limit > 0 {
		start = before - limit
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"conversationId": convID,
		"swarm":          loc.ID,
		"rosterKey":      snap.RosterKey,
		"offset":         start,
		"before":         before,
		"totalMessages":  len(snap.Messages),
		"messages":       snap.Messages[start:before],
	})
}
