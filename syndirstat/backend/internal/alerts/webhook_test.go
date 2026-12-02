package alerts

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"syndirstat/internal/models"
)

func TestValidateWebhookURL(t *testing.T) {
	if _, err := ValidateWebhookURL("https://hooks.example.com/abc"); err != nil {
		t.Fatalf("expected valid https URL, got %v", err)
	}
	if _, err := ValidateWebhookURL("file:///etc/passwd"); err == nil {
		t.Fatal("expected file:// scheme to be rejected")
	}
	if _, err := ValidateWebhookURL("ftp://example.com"); err == nil {
		t.Fatal("expected ftp:// scheme to be rejected")
	}
}

func TestEvaluateAndSendWebhook(t *testing.T) {
	var received Payload
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Errorf("decode body failed: %v", err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	cfg := models.AlertConfig{
		WebhookURL:             srv.URL,
		VolumePercentThreshold: 85,
		GrowthGBThreshold:      10,
	}
	prev := &models.SnapshotSummary{
		RootPath:   "/volume1",
		TotalBytes: 100 * 1024 * 1024 * 1024,
	}
	snap := &models.ScanSnapshot{
		RootPath:   "/volume1",
		TotalBytes: 115 * 1024 * 1024 * 1024, // +15 GB
		VolumeInfo: &models.VolumeInfo{PercentUsed: 88.5},
	}

	sent, err := EvaluateAndSend(context.Background(), cfg, snap, prev)
	if err != nil {
		t.Fatalf("EvaluateAndSend failed: %v", err)
	}
	if !sent {
		t.Fatal("expected alert to be sent")
	}
	if len(received.Reasons) != 2 {
		t.Fatalf("expected 2 triggered reasons, got %+v", received.Reasons)
	}
	if received.Text == "" || received.Content == "" {
		t.Fatalf("expected Slack/Discord compatible text+content fields, got %+v", received)
	}

	// Below thresholds -> should not send
	snapLow := &models.ScanSnapshot{
		RootPath:   "/volume1",
		TotalBytes: 101 * 1024 * 1024 * 1024, // +1 GB
		VolumeInfo: &models.VolumeInfo{PercentUsed: 50.0},
	}
	sent, err = EvaluateAndSend(context.Background(), cfg, snapLow, prev)
	if err != nil || sent {
		t.Fatalf("expected no alert below thresholds, got sent=%v err=%v", sent, err)
	}
}
