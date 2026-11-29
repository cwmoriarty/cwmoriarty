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
		"index.html":    {Data: []byte("<html><body>SynDirStat</body></html>")},
		"assets/app.js": {Data: []byte("console.log('ok')")},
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

func TestCrossOriginAndCaching(t *testing.T) {
	srv, database := setupTestServer(t)

	// No wildcard CORS header on any response
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if v := rec.Header().Get("Access-Control-Allow-Origin"); v != "" {
		t.Errorf("unexpected CORS header %q", v)
	}

	// Cross-site state change is rejected
	req = httptest.NewRequest(http.MethodPost, "/api/scan/cancel", nil)
	req.Header.Set("Origin", "http://evil.example")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("expected 403 for cross-origin POST, got %d", rec.Code)
	}

	// Same host, different port (Vite dev proxy / DSM) is allowed
	req = httptest.NewRequest(http.MethodPost, "/api/scan/cancel", nil)
	req.Host = "nas.local:8742"
	req.Header.Set("Origin", "http://nas.local:5000")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("expected same-host POST to pass, got %d", rec.Code)
	}

	// ETag: second fetch of an immutable snapshot is a 304 with no body, even with gzip
	snap := &models.ScanSnapshot{RootPath: "/v", Root: &models.FileNode{Name: "v", IsDir: true}}
	id, err := database.SaveSnapshot(snap)
	if err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/history/"+id, nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	etag := rec.Header().Get("ETag")
	if rec.Code != http.StatusOK || etag == "" {
		t.Fatalf("expected 200 with ETag, got %d %q", rec.Code, etag)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/history/"+id, nil)
	req.Header.Set("If-None-Match", etag)
	req.Header.Set("Accept-Encoding", "gzip")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 || rec.Header().Get("Content-Encoding") != "" {
		t.Errorf("expected clean 304, got %d len=%d enc=%q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Encoding"))
	}
}

func TestAccessPasswordFlow(t *testing.T) {
	srv, _ := setupTestServer(t)

	do := func(method, path, body string, cookies []*http.Cookie) *httptest.ResponseRecorder {
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, path, rdr)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// Open by default
	if rec := do(http.MethodGet, "/api/volumes", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("expected open access by default, got %d", rec.Code)
	}

	// Too-short password rejected
	if rec := do(http.MethodPost, "/api/auth/password", `{"new_password":"abc"}`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for short password, got %d", rec.Code)
	}

	// Enable protection; caller receives a session
	rec := do(http.MethodPost, "/api/auth/password", `{"new_password":"correct horse"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("enable failed: %d %s", rec.Code, rec.Body.String())
	}
	session := rec.Result().Cookies()
	if len(session) == 0 || session[0].Value == "" || !session[0].HttpOnly {
		t.Fatalf("expected HttpOnly session cookie, got %+v", session)
	}

	// Anonymous requests are now blocked from data, but the UI shell and status stay reachable
	if rec := do(http.MethodGet, "/api/volumes", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 without session, got %d", rec.Code)
	}
	if rec := do(http.MethodGet, "/", "", nil); rec.Code != http.StatusOK {
		t.Errorf("UI shell must load without session, got %d", rec.Code)
	}
	if rec := do(http.MethodGet, "/api/auth/status", "", nil); !strings.Contains(rec.Body.String(), `"authenticated":false`) {
		t.Errorf("status should report unauthenticated: %s", rec.Body.String())
	}

	// Session works
	if rec := do(http.MethodGet, "/api/volumes", "", session); rec.Code != http.StatusOK {
		t.Errorf("expected 200 with session, got %d", rec.Code)
	}

	// Wrong password fails, right password logs in
	if rec := do(http.MethodPost, "/api/auth/login", `{"password":"nope"}`, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 for wrong password, got %d", rec.Code)
	}
	rec = do(http.MethodPost, "/api/auth/login", `{"password":"correct horse"}`, nil)
	if rec.Code != http.StatusOK || len(rec.Result().Cookies()) == 0 {
		t.Fatalf("login failed: %d", rec.Code)
	}
	login := rec.Result().Cookies()

	// Removing the password requires the current one and reopens access
	if rec := do(http.MethodPost, "/api/auth/password", `{"current_password":"bad","new_password":""}`, login); rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 for wrong current password, got %d", rec.Code)
	}
	if rec := do(http.MethodPost, "/api/auth/password", `{"current_password":"correct horse","new_password":""}`, login); rec.Code != http.StatusOK {
		t.Fatalf("disable failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodGet, "/api/volumes", "", nil); rec.Code != http.StatusOK {
		t.Errorf("expected open access after removal, got %d", rec.Code)
	}
}
