package api

import (
	"compress/gzip"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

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
		version:    "1.0.0",
	}
	s.scheduler = scheduler.New(database, sc.IsActive, func(path string) error {
		return s.ExecuteScan(path, nil)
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
	s.mux.HandleFunc("/api/export", s.handleExport)
	s.mux.HandleFunc("/api/health", s.handleHealth)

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

type gzipResponseWriter struct {
	io.Writer
	http.ResponseWriter
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) {
	return g.Writer.Write(b)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")

	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// Skip gzip for SSE stream (needs immediate flush) and already-compressed binaries
	if r.URL.Path != "/api/scan/events" && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Add("Vary", "Accept-Encoding")
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		defer gz.Close()
		s.mux.ServeHTTP(&gzipResponseWriter{Writer: gz, ResponseWriter: w}, r)
		return
	}

	s.mux.ServeHTTP(w, r)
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
	settings := models.DefaultSettings()
	if s.db != nil {
		if loaded, err := s.db.GetSettings(); err == nil {
			settings = loaded
		}
	}
	opts := models.ScanOptions{
		SkipSnapshots: settings.SkipSnapshots,
		OneFilesystem: settings.OneFilesystem,
	}
	if optsOverride != nil {
		opts = *optsOverride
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
			SkipSnapshots: settings.SkipSnapshots,
			OneFilesystem: settings.OneFilesystem,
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
		summaries, err := s.db.ListSnapshots(1)
		if err == nil && len(summaries) > 0 {
			res, _ = s.db.GetSnapshot(summaries[0].ID)
		}
	}
	if res == nil {
		writeError(w, http.StatusNotFound, "No scan result available yet")
		return
	}
	writeJSON(w, http.StatusOK, res)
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
		snapshot, err := s.db.GetSnapshot(id)
		if err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, snapshot)
	case http.MethodDelete:
		if err := s.db.DeleteSnapshot(id); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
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
			var dumpNode func(n *models.FileNode)
			dumpNode = func(n *models.FileNode) {
				nodeType := "Directory"
				if !n.IsDir {
					nodeType = n.Ext
				}
				_ = writer.Write([]string{
					n.Path,
					n.Name,
					nodeType,
					strconv.FormatInt(n.Size, 10),
					strconv.FormatInt(n.Allocated, 10),
					strconv.FormatInt(n.Files, 10),
					strconv.FormatInt(n.Dirs, 10),
					time.Unix(n.Mtime, 0).UTC().Format(time.RFC3339),
				})
				for _, child := range n.Children {
					dumpNode(child)
				}
			}
			dumpNode(snapshot.Root)
		}
		writer.Flush()
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s.json\"", filename))
	_ = json.NewEncoder(w).Encode(snapshot)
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
