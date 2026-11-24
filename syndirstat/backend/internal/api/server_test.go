package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"syndirstat/internal/db"
	"syndirstat/internal/models"
	"syndirstat/internal/scanner"
)

func setupTestServer(t *testing.T) (*Server, *db.Database) {
	t.Helper()
	database, err := db.NewDatabase(t.TempDir())
	if err != nil {
		t.Fatalf("NewDatabase failed: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	webFS := fstest.MapFS{
		"index.html":        {Data: []byte("<html><body>SynDirStat</body></html>")},
		"assets/app.js":     {Data: []byte("console.log('ok')")},
	}

	srv := NewServer(scanner.NewScanner(), database, webFS)
	srv.SetVersion("1.0.0-test")
	return srv, database
}

func TestHealthAndSPAFallback(t *testing.T) {
	srv, _ := setupTestServer(t)

	// Health endpoint
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "1.0.0-test") {
		t.Errorf("expected custom version in health output, got %s", rec.Body.String())
	}

	// Unknown /api/* must return JSON 404, not SPA HTML
	req = httptest.NewRequest(http.MethodGet, "/api/does-not-exist", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404 for unknown API endpoint, got %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Errorf("expected JSON content-type for unknown API path")
	}

	// SPA route must return 200 index.html without 301 redirect loop
	req = httptest.NewRequest(http.MethodGet, "/treemap", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200 for SPA route fallback, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "SynDirStat") {
		t.Errorf("expected index.html body, got %s", rec.Body.String())
	}

	// Gzip compression check
	req = httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip Content-Encoding header")
	}
	gr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip reader failed: %v", err)
	}
	plain, _ := io.ReadAll(gr)
	_ = gr.Close()
	if !strings.Contains(string(plain), `"status":"healthy"`) {
		t.Errorf("unexpected decompressed payload: %s", string(plain))
	}
}

func TestScanAndSettingsLifecycle(t *testing.T) {
	srv, _ := setupTestServer(t)

	// Invalid path rejected synchronously with 400
	req := httptest.NewRequest(http.MethodPost, "/api/scan", strings.NewReader(`{"path":"/definitely/missing/path"}`))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for nonexistent scan path, got %d", rec.Code)
	}

	// Settings GET/POST
	req = httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"retention_days":14,"max_snapshots":12,"theme":"light","treemap_shading":"flat","treemap_color_by":"folder","min_rect_size":16,"skip_snapshots":true,"one_filesystem":true}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings POST failed: %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var s models.AppSettings
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatalf("decode settings failed: %v", err)
	}
	if s.Theme != "light" || s.MinRectSize != 16 {
		t.Errorf("unexpected settings: %+v", s)
	}

	// Real scan lifecycle
	scanDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(scanDir, "alpha.mkv"), make([]byte, 4096), 0644)

	body, _ := json.Marshal(map[string]string{"path": scanDir})
	req = httptest.NewRequest(http.MethodPost, "/api/scan", bytes.NewReader(body))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("scan start failed: %d %s", rec.Code, rec.Body.String())
	}

	// Poll /api/scan/latest until completed
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		req = httptest.NewRequest(http.MethodGet, "/api/scan/latest", nil)
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected scan result, got %d", rec.Code)
	}

	// Export CSV
	req = httptest.NewRequest(http.MethodGet, "/api/export?format=csv", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "alpha.mkv") {
		t.Errorf("CSV export failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Schedules CRUD
	schedBody, _ := json.Marshal(map[string]interface{}{
		"path":      scanDir,
		"frequency": "daily",
		"hour":      2,
		"minute":    30,
		"enabled":   true,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/schedules", bytes.NewReader(schedBody))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/schedules failed: %d %s", rec.Code, rec.Body.String())
	}
	var schedResp struct {
		Schedule models.ScanSchedule `json:"schedule"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &schedResp)
	if schedResp.Schedule.ID == "" || schedResp.Schedule.NextRunAt == nil {
		t.Fatalf("expected created schedule with ID and NextRunAt, got %+v", schedResp.Schedule)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/schedules", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), schedResp.Schedule.ID) {
		t.Errorf("GET /api/schedules failed: %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/schedules/"+schedResp.Schedule.ID, nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("DELETE /api/schedules failed: %d", rec.Code)
	}
}
