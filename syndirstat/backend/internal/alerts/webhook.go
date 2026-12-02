package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"syndirstat/internal/models"
)

const maxResponsePreview = 256

// ValidateWebhookURL ensures the configured webhook uses an http or https URL with a host.
func ValidateWebhookURL(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return "", nil
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return "", fmt.Errorf("invalid webhook URL: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", errors.New("webhook URL must start with http:// or https://")
	}
	if parsed.Host == "" {
		return "", errors.New("webhook URL must include a hostname")
	}
	return u, nil
}

// Payload is compatible with generic JSON receivers, Slack (text), and Discord (content).
type Payload struct {
	Event         string    `json:"event"`
	App           string    `json:"app"`
	Path          string    `json:"path,omitempty"`
	Reasons       []string  `json:"reasons,omitempty"`
	VolumePercent float64   `json:"volume_percent,omitempty"`
	GrowthBytes   int64     `json:"growth_bytes,omitempty"`
	TotalBytes    int64     `json:"total_bytes,omitempty"`
	Timestamp     time.Time `json:"timestamp"`
	Text          string    `json:"text"`
	Content       string    `json:"content"`
}

// Evaluate inspects a completed scan against configured thresholds and returns triggered reasons.
func Evaluate(cfg models.AlertConfig, snap *models.ScanSnapshot, prev *models.SnapshotSummary) (reasons []string, volPct float64, growthBytes int64) {
	if snap == nil || strings.TrimSpace(cfg.WebhookURL) == "" {
		return nil, 0, 0
	}
	if snap.VolumeInfo != nil {
		volPct = snap.VolumeInfo.PercentUsed
		if cfg.VolumePercentThreshold > 0 && volPct >= float64(cfg.VolumePercentThreshold) {
			reasons = append(reasons, fmt.Sprintf("volume usage %.1f%% reached %d%% threshold", volPct, cfg.VolumePercentThreshold))
		}
	}
	if prev != nil {
		growthBytes = snap.TotalBytes - prev.TotalBytes
		thresholdBytes := int64(cfg.GrowthGBThreshold) * 1024 * 1024 * 1024
		if cfg.GrowthGBThreshold > 0 && growthBytes >= thresholdBytes {
			reasons = append(reasons, fmt.Sprintf("grew by %s since previous scan (threshold %d GB)", formatBytes(growthBytes), cfg.GrowthGBThreshold))
		}
	}
	return reasons, volPct, growthBytes
}

// EvaluateAndSend posts a webhook notification when any threshold in cfg is breached.
// Returns (sent, err).
func EvaluateAndSend(ctx context.Context, cfg models.AlertConfig, snap *models.ScanSnapshot, prev *models.SnapshotSummary) (bool, error) {
	reasons, volPct, growthBytes := Evaluate(cfg, snap, prev)
	if len(reasons) == 0 {
		return false, nil
	}
	msg := fmt.Sprintf("SynDirStat alert for %s: %s (total scanned: %s).",
		snap.RootPath, strings.Join(reasons, "; "), formatBytes(snap.TotalBytes))
	payload := Payload{
		Event:         "storage_threshold",
		App:           "SynDirStat",
		Path:          snap.RootPath,
		Reasons:       reasons,
		VolumePercent: volPct,
		GrowthBytes:   growthBytes,
		TotalBytes:    snap.TotalBytes,
		Timestamp:     time.Now().UTC(),
		Text:          msg,
		Content:       msg,
	}
	if err := postJSON(ctx, cfg.WebhookURL, payload); err != nil {
		return false, err
	}
	return true, nil
}

// SendTest dispatches a test webhook message to verify connectivity and formatting.
func SendTest(ctx context.Context, rawURL string) error {
	clean, err := ValidateWebhookURL(rawURL)
	if err != nil {
		return err
	}
	if clean == "" {
		return errors.New("webhook URL is required")
	}
	msg := "SynDirStat test alert: webhook delivery is configured and reachable."
	return postJSON(ctx, clean, Payload{
		Event:     "test",
		App:       "SynDirStat",
		Timestamp: time.Now().UTC(),
		Text:      msg,
		Content:   msg,
	})
}

func postJSON(ctx context.Context, targetURL string, payload Payload) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "SynDirStat/1.2.0")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		preview, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponsePreview))
		detail := strings.TrimSpace(string(preview))
		if detail != "" {
			return fmt.Errorf("webhook returned HTTP %d: %s", resp.StatusCode, detail)
		}
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}
