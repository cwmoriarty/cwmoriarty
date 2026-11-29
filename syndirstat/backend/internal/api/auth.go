package api

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"syndirstat/internal/db"
)

const (
	authKVKey        = "access_auth"
	sessionSecretKey = "session_secret"
	sessionCookie    = "sds_session"
	sessionTTL       = 30 * 24 * time.Hour
	pbkdf2Iterations = 100_000
	minPasswordLen   = 6
	maxFailures      = 8
	lockoutDuration  = 60 * time.Second
)

type storedAuth struct {
	Salt       string `json:"salt"`
	Hash       string `json:"hash"`
	Iterations int    `json:"iterations"`
}

type failState struct {
	count int
	until time.Time
}

// authManager implements an optional access password. When no password is set the app
// stays open (the DSM default); when set, every /api route except auth and health
// requires a signed, HttpOnly, SameSite=Strict session cookie.
type authManager struct {
	db *db.Database

	mu     sync.RWMutex
	cred   *storedAuth
	secret []byte

	failMu sync.Mutex
	fails  map[string]*failState
}

func newAuthManager(database *db.Database) *authManager {
	a := &authManager{db: database, fails: map[string]*failState{}}
	if database == nil {
		a.secret = randomBytes(32)
		return a
	}
	if raw, ok, err := database.GetKV(authKVKey); err == nil && ok {
		var c storedAuth
		if json.Unmarshal([]byte(raw), &c) == nil && c.Hash != "" && c.Salt != "" {
			a.cred = &c
		}
	}
	if raw, ok, err := database.GetKV(sessionSecretKey); err == nil && ok {
		if sec, err := hex.DecodeString(raw); err == nil && len(sec) >= 32 {
			a.secret = sec
		}
	}
	if a.secret == nil {
		a.rotateSecretLocked()
	}
	return a
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

func (a *authManager) rotateSecretLocked() {
	a.secret = randomBytes(32)
	if a.db != nil {
		_ = a.db.SetKV(sessionSecretKey, hex.EncodeToString(a.secret))
	}
}

func (a *authManager) enabled() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cred != nil
}

func derive(password string, salt []byte, iter int) []byte {
	key, err := pbkdf2.Key(sha256.New, password, salt, iter, 32)
	if err != nil {
		return nil
	}
	return key
}

func (a *authManager) verify(password string) bool {
	a.mu.RLock()
	cred := a.cred
	a.mu.RUnlock()
	if cred == nil {
		return false
	}
	salt, err1 := hex.DecodeString(cred.Salt)
	want, err2 := hex.DecodeString(cred.Hash)
	if err1 != nil || err2 != nil {
		return false
	}
	iter := cred.Iterations
	if iter <= 0 {
		iter = pbkdf2Iterations
	}
	got := derive(password, salt, iter)
	return got != nil && subtle.ConstantTimeCompare(got, want) == 1
}

// setPassword stores a new password, or removes protection when password is empty.
// Either way the session secret rotates, signing out every other browser.
func (a *authManager) setPassword(password string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if password == "" {
		a.cred = nil
		if a.db != nil {
			if err := a.db.DeleteKV(authKVKey); err != nil {
				return err
			}
		}
		a.rotateSecretLocked()
		return nil
	}

	salt := randomBytes(16)
	c := &storedAuth{
		Salt:       hex.EncodeToString(salt),
		Hash:       hex.EncodeToString(derive(password, salt, pbkdf2Iterations)),
		Iterations: pbkdf2Iterations,
	}
	if a.db != nil {
		raw, _ := json.Marshal(c)
		if err := a.db.SetKV(authKVKey, string(raw)); err != nil {
			return err
		}
	}
	a.cred = c
	a.rotateSecretLocked()
	return nil
}

func (a *authManager) sign(payload string) string {
	a.mu.RLock()
	mac := hmac.New(sha256.New, a.secret)
	a.mu.RUnlock()
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (a *authManager) issueCookie(w http.ResponseWriter, r *http.Request) {
	exp := time.Now().Add(sessionTTL)
	payload := strconv.FormatInt(exp.Unix(), 10)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    payload + "." + a.sign(payload),
		Path:     "/",
		Expires:  exp,
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
	})
}

func clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

func (a *authManager) authenticated(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	payload, sig, ok := strings.Cut(c.Value, ".")
	if !ok {
		return false
	}
	exp, err := strconv.ParseInt(payload, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(a.sign(payload)))
}

// allow reports whether a request may proceed past the access lock.
func (a *authManager) allow(r *http.Request) bool {
	if !a.enabled() {
		return true
	}
	p := r.URL.Path
	if !strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/api/auth/") || p == "/api/health" {
		return true // static UI shell, login endpoints, and health checks carry no NAS data
	}
	return a.authenticated(r)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (a *authManager) lockedOut(ip string) bool {
	a.failMu.Lock()
	defer a.failMu.Unlock()
	f := a.fails[ip]
	return f != nil && time.Now().Before(f.until)
}

func (a *authManager) recordFailure(ip string) {
	a.failMu.Lock()
	defer a.failMu.Unlock()
	f := a.fails[ip]
	if f == nil {
		f = &failState{}
		a.fails[ip] = f
	}
	f.count++
	if f.count >= maxFailures {
		f.until = time.Now().Add(lockoutDuration)
		f.count = 0
	}
}

func (a *authManager) clearFailures(ip string) {
	a.failMu.Lock()
	delete(a.fails, ip)
	a.failMu.Unlock()
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	enabled := s.auth.enabled()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"enabled":       enabled,
		"authenticated": !enabled || s.auth.authenticated(r),
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if !s.auth.enabled() {
		writeJSON(w, http.StatusOK, map[string]interface{}{"success": true})
		return
	}
	ip := clientIP(r)
	if s.auth.lockedOut(ip) {
		writeError(w, http.StatusTooManyRequests, "Too many attempts. Try again in a minute.")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		Password string `json:"password"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	if !s.auth.verify(req.Password) {
		s.auth.recordFailure(ip)
		time.Sleep(300 * time.Millisecond)
		writeError(w, http.StatusUnauthorized, "Incorrect password")
		return
	}
	s.auth.clearFailures(ip)
	s.auth.issueCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]interface{}{"success": true})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	clearCookie(w)
	writeJSON(w, http.StatusOK, map[string]interface{}{"success": true})
}

func (s *Server) handleAuthPassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request")
		return
	}

	if s.auth.enabled() {
		ip := clientIP(r)
		if s.auth.lockedOut(ip) {
			writeError(w, http.StatusTooManyRequests, "Too many attempts. Try again in a minute.")
			return
		}
		if !s.auth.authenticated(r) || !s.auth.verify(req.CurrentPassword) {
			s.auth.recordFailure(ip)
			writeError(w, http.StatusUnauthorized, "Current password is incorrect")
			return
		}
		s.auth.clearFailures(ip)
	}

	if req.NewPassword != "" && len([]rune(req.NewPassword)) < minPasswordLen {
		writeError(w, http.StatusBadRequest, "Password must be at least 6 characters")
		return
	}
	if err := s.auth.setPassword(req.NewPassword); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.NewPassword != "" {
		s.auth.issueCookie(w, r)
	} else {
		clearCookie(w)
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"enabled": req.NewPassword != "",
	})
}
