package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"syndirstat/internal/alerts"
	"syndirstat/internal/db"
	"syndirstat/internal/dsm"
	"syndirstat/internal/models"
	"syndirstat/internal/scanner"
	"syndirstat/internal/scheduler"
)

var unsafeFilenameRe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// Server coordinates HTTP endpoints, database access, scheduling, and scanning engines.
type Server struct {
	scanner    *scanner.Scanner
	db         *db.Database
	scheduler  *scheduler.Scheduler
	auth       *authManager
	frontendFS fs.FS
	mux        *http.ServeMux
	version    string
}

// NewServer configures a new Server instance.
func NewServer(sc *scanner.Scanner, database *db.Database, frontendFS fs.FS) *Server {
	s := &Server{
		scanner:    sc,
		db:         database,
		frontendFS: frontendFS,
		mux:        http.NewServeMux(),
		version:    "1.2.0",
	}
	s.auth = newAuthManager(database)
	s.scheduler = scheduler.New(database, sc.IsActive, func(path string) error {
		return s.executeScan(path, nil, true)
	})
	s.registerRoutes()
	return s
}

// StartScheduler launches the recurring background scan loop until ctx is cancelled.
func (s *Server) StartScheduler(ctx context.Context) {
	if s.scheduler != nil {
		s.scheduler.Start(ctx)
	}
}

// SetVersion sets the build version reported by /api/health.
func (s *Server) SetVersion(version string) {
	if version != "" {
		s.version = version
	}
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("/api/volumes", s.handleVolumes)
	s.mux.HandleFunc("/api/scan", s.handleScan)
	s.mux.HandleFunc("/api/scan/cancel", s.handleScanCancel)
	s.mux.HandleFunc("/api/scan/status", s.handleScanStatus)
	s.mux.HandleFunc("/api/scan/events", s.handleScanEvents)
	s.mux.HandleFunc("/api/scan/latest", s.handleScanLatest)
	s.mux.HandleFunc("/api/history", s.handleHistoryList)
	s.mux.HandleFunc("/api/history/compare", s.handleHistoryCompare)
	s.mux.HandleFunc("/api/history/prune", s.handleHistoryPrune)
	s.mux.HandleFunc("/api/history/", s.handleHistoryItem)
	s.mux.HandleFunc("/api/schedules", s.handleSchedules)
	s.mux.HandleFunc("/api/schedules/", s.handleScheduleItem)
	s.mux.HandleFunc("/api/settings", s.handleSettings)
	s.mux.HandleFunc("/api/duplicates", s.handleDuplicates)
	s.mux.HandleFunc("/api/alerts/test", s.handleAlertsTest)
	s.mux.HandleFunc("/api/export", s.handleExport)
	s.mux.HandleFunc("/api/health", s.handleHealth)
	s.mux.HandleFunc("/api/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("/api/auth/login", s.handleAuthLogin)
	s.mux.HandleFunc("/api/auth/logout", s.handleAuthLogout)
	s.mux.HandleFunc("/api/auth/password", s.handleAuthPassword)

	// Return JSON 404 for unknown API paths
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "API endpoint not found")
	})

	if s.frontendFS != nil {
		fileServer := http.FileServer(http.FS(s.frontendFS))
		s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			reqPath := strings.TrimPrefix(filepath.Clean("/"+r.URL.Path), "/")
			if reqPath != "" && reqPath != "index.html" {
				if f, err := s.frontendFS.Open(reqPath); err == nil {
					stat, statErr := f.Stat()
					f.Close()
					if statErr == nil && !stat.IsDir() {
						if strings.HasPrefix(reqPath, "assets/") {
							w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
						}
						fileServer.ServeHTTP(w, r)
						return
					}
				}
			}

			// Serve SPA index.html directly without http.FileServer's /index.html -> ./ redirect
			indexBytes, err := fs.ReadFile(s.frontendFS, "index.html")
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(indexBytes)
		})
	}
}

// sameOrigin rejects cross-site state changes. Hostnames are compared without ports so
// the Vite dev proxy and DSM (same host, other port) keep working.
func sameOrigin(r *http.Request) bool {
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil {
			return false
		}
		return hostOnly(u.Host) == hostOnly(r.Host)
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "same-site", "none":
		return true
	}
	return false
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return strings.ToLower(h)
	}
	return strings.ToLower(strings.Trim(hostport, "[]"))
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Referrer-Policy", "same-origin")

	// No CORS headers: the UI is served from this origin. The previous wildcard
	// Access-Control-Allow-Origin let any web page a LAN user visited read the NAS file
	// listing and delete history.
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
		writeError(w, http.StatusForbidden, "Cross-origin request rejected")
		return
	}

	if !s.auth.allow(r) {
		writeError(w, http.StatusUnauthorized, "auth_required")
		return
	}

	if r.URL.Path != "/api/scan/events" && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		gw := &gzipResponseWriter{ResponseWriter: w}
		defer gw.close()
		s.mux.ServeHTTP(gw, r)
		return
	}

	s.mux.ServeHTTP(w, r)
}

// writeSnapshot streams a snapshot with a version-scoped ETag. Snapshots are immutable,
// so repeat loads of the same scan cost a 304 instead of re-sending the tree.
func (s *Server) writeSnapshot(w http.ResponseWriter, r *http.Request, snap *models.ScanSnapshot) {
	if snap.ID != "" {
		w.Header().Set("ETag", s.snapshotETag(snap.ID))
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = writeSnapshotJSON(w, snap, treeWriteOptions{MaxChildren: MaxChildrenPerDir})
}

func (s *Server) snapshotETag(id string) string {
	return `W/"` + s.version + "-" + id + `"`
}

func (s *Server) notModified(w http.ResponseWriter, r *http.Request, id string) bool {
	if id == "" {
		return false
	}
	match := r.Header.Get("If-None-Match")
	if match == "" || !strings.Contains(match, `"`+s.version+"-"+id+`"`) {
		return false
	}
	w.Header().Set("ETag", s.snapshotETag(id))
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusNotModified)
	return true
}

func writeJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]interface{}{
		"success": false,
		"error":   message,
	})
}

func (s *Server) handleVolumes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	volumes := dsm.DiscoverVolumes()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"volumes": volumes,
	})
}

// ExecuteScan runs a synchronous scan, enriches volume/Btrfs metadata, persists the snapshot,
// and applies configured retention limits.
func (s *Server) ExecuteScan(targetPath string, optsOverride *models.ScanOptions) error {
	return s.executeScan(targetPath, optsOverride, false)
}

func (s *Server) executeScan(targetPath string, optsOverride *models.ScanOptions, scheduled bool) error {
	settings := models.DefaultSettings()
	if s.db != nil {
		if loaded, err := s.db.GetSettings(); err == nil {
			settings = loaded
		}
	}
	opts := models.ScanOptions{
		SkipSnapshots:   settings.SkipSnapshots,
		OneFilesystem:   settings.OneFilesystem,
		ExcludePatterns: settings.ExcludePatterns,
	}
	if optsOverride != nil {
		opts = *optsOverride
	}

	// Progress hint and previous baseline for growth alerts.
	var prevSnap *models.SnapshotSummary
	if s.db != nil {
		if prev, err := s.db.LatestSnapshotForRoot(filepath.Clean(targetPath)); err == nil && prev != nil {
			prevSnap = prev
			opts.EstimatedBytes = prev.TotalBytes
		}
	}
	if opts.EstimatedBytes == 0 && dsm.IsMountRoot(targetPath) {
		opts.EstimatedBytes = int64(dsm.GetVolumeCapacity(targetPath).UsedBytes)
	}

	_, err := s.scanner.ScanPathWithHook(targetPath, opts, func(snapshot *models.ScanSnapshot) {
		if snapshot == nil {
			return
		}
		volInfo := dsm.GetVolumeCapacity(targetPath)
		snapshot.VolumeInfo = &volInfo
		snapshot.BtrfsInfo = dsm.InspectBtrfs(targetPath, snapshot.VolumeInfo, snapshot.TotalAllocated)
		if s.db != nil {
			if snapshotID, saveErr := s.db.SaveSnapshot(snapshot); saveErr == nil {
				snapshot.ID = snapshotID
			}
			if settings.RetentionDays > 0 || settings.MaxSnapshots > 0 {
				_, _ = s.db.PruneRetention(settings.RetentionDays, settings.MaxSnapshots)
			}
		}
		if scheduled && settings.Alerts.WebhookURL != "" {
			go func(cfg models.AlertConfig, cur *models.ScanSnapshot, prev *models.SnapshotSummary) {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				if sent, alertErr := alerts.EvaluateAndSend(ctx, cfg, cur, prev); alertErr != nil {
					log.Printf("[Alerts] Webhook delivery failed for %s: %v", cur.RootPath, alertErr)
				} else if sent {
					log.Printf("[Alerts] Threshold alert delivered for %s", cur.RootPath)
				}
			}(settings.Alerts, snapshot, prevSnap)
		}
	})
	return err
}

func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		Path          string `json:"path"`
		SkipSnapshots *bool  `json:"skip_snapshots,omitempty"`
		OneFilesystem *bool  `json:"one_filesystem,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Path) == "" {
		writeError(w, http.StatusBadRequest, "Invalid request: 'path' is required")
		return
	}

	cleanPath := filepath.Clean(strings.TrimSpace(req.Path))
	if !filepath.IsAbs(cleanPath) {
		writeError(w, http.StatusBadRequest, "Path must be absolute")
		return
	}

	fi, err := os.Stat(cleanPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("Target path does not exist or is inaccessible: %s", cleanPath))
		return
	}
	if !fi.IsDir() {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("Target path is not a directory: %s", cleanPath))
		return
	}

	if s.scanner.IsActive() {
		writeError(w, http.StatusConflict, "A scan is already in progress")
		return
	}

	var optsOverride *models.ScanOptions
	if req.SkipSnapshots != nil || req.OneFilesystem != nil {
		settings := models.DefaultSettings()
		if s.db != nil {
			if loaded, err := s.db.GetSettings(); err == nil {
				settings = loaded
			}
		}
		o := models.ScanOptions{
			SkipSnapshots:   settings.SkipSnapshots,
			OneFilesystem:   settings.OneFilesystem,
			ExcludePatterns: settings.ExcludePatterns,
		}
		if req.SkipSnapshots != nil {
			o.SkipSnapshots = *req.SkipSnapshots
		}
		if req.OneFilesystem != nil {
			o.OneFilesystem = *req.OneFilesystem
		}
		optsOverride = &o
	}

	go func(targetPath string, o *models.ScanOptions) {
		_ = s.ExecuteScan(targetPath, o)
	}(cleanPath, optsOverride)

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": fmt.Sprintf("Scan initiated for %s", cleanPath),
		"status":  s.scanner.GetStatus(),
	})
}

func (s *Server) handleScanCancel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	s.scanner.Cancel()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "Scan cancellation requested",
	})
}

func (s *Server) handleScanStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, s.scanner.GetStatus())
}

func (s *Server) handleScanEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}

	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch := s.scanner.SubscribeProgress()
	defer s.scanner.UnsubscribeProgress(ch)

	initial, _ := json.Marshal(s.scanner.GetStatus())
	fmt.Fprintf(w, "data: %s\n\n", initial)
	flusher.Flush()

	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()

	notify := r.Context().Done()
	for {
		select {
		case <-notify:
			return
		case <-keepalive.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		case prog, open := <-ch:
			if !open {
				return
			}
			data, _ := json.Marshal(prog)
			fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
		}
	}
}

func (s *Server) handleScanLatest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	res := s.scanner.GetLatestResult()
	if res == nil && s.db != nil {
		if summaries, err := s.db.ListSnapshots(1); err == nil && len(summaries) > 0 {
			if s.notModified(w, r, summaries[0].ID) {
				return
			}
			if loaded, err := s.db.GetSnapshot(summaries[0].ID); err == nil {
				s.scanner.CacheLatestResult(loaded)
				res = s.scanner.GetLatestResult()
			}
		}
	}
	if res == nil {
		writeError(w, http.StatusNotFound, "No scan result available yet")
		return
	}
	if s.notModified(w, r, res.ID) {
		return
	}
	s.writeSnapshot(w, r, res)
}

func (s *Server) handleHistoryList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	limit := 100
	if l := r.URL.Query().Get("limit"); l != "" {
		if parsed, err := strconv.Atoi(l); err == nil && parsed > 0 && parsed <= 500 {
			limit = parsed
		}
	}
	summaries, err := s.db.ListSnapshots(limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"success":   true,
		"snapshots": summaries,
	})
}

func (s *Server) handleHistoryItem(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/history/")
	if id == "" || id == "compare" || id == "prune" {
		writeError(w, http.StatusBadRequest, "Invalid snapshot ID")
		return
	}

	switch r.Method {
	case http.MethodGet:
		if s.notModified(w, r, id) {
			return
		}
		snapshot, err := s.db.GetSnapshot(id)
		if err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		s.writeSnapshot(w, r, snapshot)
	case http.MethodDelete:
		if err := s.db.DeleteSnapshot(id); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.scanner.ForgetLatestIfID(id)
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"success": true,
			"message": "Snapshot deleted",
		})
	default:
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
	}
}

func (s *Server) handleHistoryCompare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	var req struct {
		BaseID   string `json:"base_id"`
		TargetID string `json:"target_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.BaseID == "" || req.TargetID == "" {
		writeError(w, http.StatusBadRequest, "Both 'base_id' and 'target_id' are required")
		return
	}

	diff, err := s.db.CompareSnapshots(req.BaseID, req.TargetID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, diff)
}

func (s *Server) handleHistoryPrune(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	settings, err := s.db.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var req struct {
		RetentionDays *int `json:"retention_days,omitempty"`
		MaxSnapshots  *int `json:"max_snapshots,omitempty"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	days := settings.RetentionDays
	count := settings.MaxSnapshots
	if req.RetentionDays != nil {
		days = *req.RetentionDays
	}
	if req.MaxSnapshots != nil {
		count = *req.MaxSnapshots
	}

	deleted, err := s.db.PruneRetention(days, count)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"deleted": deleted,
	})
}

func (s *Server) handleSchedules(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.db.ListSchedules()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"success":   true,
			"schedules": list,
		})
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		var sched models.ScanSchedule
		if err := json.NewDecoder(r.Body).Decode(&sched); err != nil {
			writeError(w, http.StatusBadRequest, "Invalid schedule payload")
			return
		}
		sched.Path = filepath.Clean(strings.TrimSpace(sched.Path))
		if !filepath.IsAbs(sched.Path) {
			writeError(w, http.StatusBadRequest, "Schedule path must be absolute")
			return
		}
		if fi, err := os.Stat(sched.Path); err != nil || !fi.IsDir() {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("Directory does not exist: %s", sched.Path))
			return
		}
		if sched.Frequency != "hourly" && sched.Frequency != "daily" && sched.Frequency != "weekly" {
			sched.Frequency = "daily"
		}
		if sched.Hour < 0 || sched.Hour > 23 {
			sched.Hour = 3
		}
		if sched.Minute < 0 || sched.Minute > 59 {
			sched.Minute = 0
		}
		if sched.Weekday < 0 || sched.Weekday > 6 {
			sched.Weekday = 0
		}
		if sched.Enabled {
			next := scheduler.ComputeNextRun(sched, time.Now())
			sched.NextRunAt = &next
		} else {
			sched.NextRunAt = nil
		}
		if err := s.db.SaveSchedule(&sched); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"success":  true,
			"schedule": sched,
		})
	default:
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
	}
}

func (s *Server) handleScheduleItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/schedules/")
	if rest == "" {
		writeError(w, http.StatusBadRequest, "Invalid schedule ID")
		return
	}

	if strings.HasSuffix(rest, "/run") && r.Method == http.MethodPost {
		id := strings.TrimSuffix(rest, "/run")
		if s.scanner.IsActive() {
			writeError(w, http.StatusConflict, "A scan is already in progress")
			return
		}
		if err := s.scheduler.TriggerNow(id); err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"success": true,
			"message": "Scheduled scan triggered",
		})
		return
	}

	if r.Method == http.MethodDelete {
		if err := s.db.DeleteSchedule(rest); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"success": true,
			"message": "Schedule deleted",
		})
		return
	}

	writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		settings, err := s.db.GetSettings()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, settings)
	case http.MethodPost, http.MethodPut:
		var incoming models.AppSettings
		if err := json.NewDecoder(r.Body).Decode(&incoming); err != nil {
			writeError(w, http.StatusBadRequest, "Invalid settings payload")
			return
		}
		if incoming.MinRectSize < 1 {
			incoming.MinRectSize = 1
		}
		if incoming.Theme != "dark" && incoming.Theme != "light" {
			incoming.Theme = "dark"
		}
		if incoming.TreemapShading != "cushion" && incoming.TreemapShading != "flat" {
			incoming.TreemapShading = "cushion"
		}
		if incoming.TreemapColorBy != "extension" && incoming.TreemapColorBy != "folder" && incoming.TreemapColorBy != "depth" {
			incoming.TreemapColorBy = "extension"
		}
		cleanExcludes := make([]string, 0, len(incoming.ExcludePatterns))
		seenExcludes := make(map[string]struct{}, len(incoming.ExcludePatterns))
		for _, raw := range incoming.ExcludePatterns {
			p := strings.TrimSpace(raw)
			if p == "" {
				continue
			}
			if _, dup := seenExcludes[p]; dup {
				continue
			}
			seenExcludes[p] = struct{}{}
			cleanExcludes = append(cleanExcludes, p)
			if len(cleanExcludes) >= 100 {
				break
			}
		}
		incoming.ExcludePatterns = cleanExcludes

		if cleanURL, err := alerts.ValidateWebhookURL(incoming.Alerts.WebhookURL); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		} else {
			incoming.Alerts.WebhookURL = cleanURL
		}
		if incoming.Alerts.VolumePercentThreshold < 0 {
			incoming.Alerts.VolumePercentThreshold = 0
		} else if incoming.Alerts.VolumePercentThreshold > 100 {
			incoming.Alerts.VolumePercentThreshold = 100
		}
		if incoming.Alerts.GrowthGBThreshold < 0 {
			incoming.Alerts.GrowthGBThreshold = 0
		}
		if err := s.db.SaveSettings(incoming); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"success":  true,
			"settings": incoming,
		})
	default:
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
	}
}

func (s *Server) handleDuplicates(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		SnapshotID   string `json:"snapshot_id,omitempty"`
		MinSizeBytes int64  `json:"min_size_bytes"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	var snap *models.ScanSnapshot
	var err error
	if req.SnapshotID != "" && s.db != nil {
		snap, err = s.db.GetSnapshot(req.SnapshotID)
	} else {
		snap = s.scanner.GetLatestResult()
		if snap == nil && s.db != nil {
			if summaries, listErr := s.db.ListSnapshots(1); listErr == nil && len(summaries) > 0 {
				snap, err = s.db.GetSnapshot(summaries[0].ID)
			}
		}
	}
	if err != nil || snap == nil {
		writeError(w, http.StatusNotFound, "No scan snapshot available for duplicate analysis")
		return
	}

	report, err := scanner.FindDuplicates(r.Context(), snap, req.MinSizeBytes)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleAlertsTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		WebhookURL string `json:"webhook_url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	target := strings.TrimSpace(req.WebhookURL)
	if target == "" && s.db != nil {
		if settings, err := s.db.GetSettings(); err == nil {
			target = settings.Alerts.WebhookURL
		}
	}
	if err := alerts.SendTest(r.Context(), target); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "Test notification delivered",
	})
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	id := r.URL.Query().Get("id")
	format := strings.ToLower(r.URL.Query().Get("format"))
	if format == "" {
		format = "json"
	}

	var snapshot *models.ScanSnapshot
	var err error
	if id != "" {
		snapshot, err = s.db.GetSnapshot(id)
	} else {
		snapshot = s.scanner.GetLatestResult()
		if snapshot == nil && s.db != nil {
			if summaries, listErr := s.db.ListSnapshots(1); listErr == nil && len(summaries) > 0 {
				snapshot, _ = s.db.GetSnapshot(summaries[0].ID)
			}
		}
	}
	if err != nil || snapshot == nil {
		writeError(w, http.StatusNotFound, "Snapshot not found for export")
		return
	}

	baseName := unsafeFilenameRe.ReplaceAllString(filepath.Base(snapshot.RootPath), "_")
	if baseName == "" || baseName == "_" {
		baseName = "root"
	}
	filename := fmt.Sprintf("syndirstat_%s_%d", baseName, time.Now().Unix())

	if format == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s.csv\"", filename))
		writer := csv.NewWriter(w)
		_ = writer.Write([]string{"Path", "Name", "Type", "Size_Bytes", "Allocated_Bytes", "Files", "Folders", "Modified"})

		if snapshot.Root != nil {
			var dumpNode func(n *models.FileNode, path string)
			dumpNode = func(n *models.FileNode, path string) {
				nodeType := "Directory"
				if !n.IsDir {
					nodeType = n.Ext
				}
				_ = writer.Write([]string{
					path,
					n.Name,
					nodeType,
					strconv.FormatInt(n.Size, 10),
					strconv.FormatInt(n.Allocated, 10),
					strconv.FormatInt(n.Files, 10),
					strconv.FormatInt(n.Dirs, 10),
					time.Unix(n.Mtime, 0).UTC().Format(time.RFC3339),
				})
				for _, child := range n.Children {
					dumpNode(child, models.JoinPath(path, child.Name))
				}
			}
			dumpNode(snapshot.Root, snapshot.RootPath)
		}
		writer.Flush()
		return
	}

	// Full-fidelity export: every node, with paths, streamed.
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s.json\"", filename))
	_ = writeSnapshotJSON(w, snapshot, treeWriteOptions{IncludePaths: true})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status":    "healthy",
		"app":       "SynDirStat",
		"version":   s.version,
		"timestamp": time.Now().Unix(),
	})
}
