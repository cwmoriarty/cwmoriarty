package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"syndirstat/internal/models"
)

type decodedNode struct {
	Name        string        `json:"name"`
	Path        string        `json:"path"`
	IsDir       bool          `json:"is_dir"`
	Size        int64         `json:"size"`
	Files       int64         `json:"files"`
	Ext         string        `json:"ext"`
	IsAggregate bool          `json:"is_aggregate"`
	Children    []decodedNode `json:"children"`
}

func TestWriteSnapshotJSONEscapingAndRoundTrip(t *testing.T) {
	tricky := []string{`quote"name`, `back\slash`, "new\nline", "tab\tname", "ctl\x01x", "bad\xffutf8", "日本語.mkv", "sep\u2028x"}
	root := &models.FileNode{Name: "share", IsDir: true, Size: int64(len(tricky)), Files: int64(len(tricky))}
	for _, n := range tricky {
		root.Children = append(root.Children, &models.FileNode{Name: n, Size: 1, Ext: ".x"})
	}
	snap := &models.ScanSnapshot{ID: "abc", RootPath: "/volume1/share", Root: root, TotalFiles: 8}

	var buf bytes.Buffer
	if err := writeSnapshotJSON(&buf, snap, treeWriteOptions{IncludePaths: true}); err != nil {
		t.Fatalf("write failed: %v", err)
	}

	var out struct {
		ID         string      `json:"id"`
		TotalFiles int64       `json:"total_files"`
		Root       decodedNode `json:"root"`
	}
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, buf.String())
	}
	if out.ID != "abc" || out.TotalFiles != 8 {
		t.Errorf("snapshot header fields lost: %+v", out)
	}
	if out.Root.Path != "/volume1/share" || len(out.Root.Children) != len(tricky) {
		t.Fatalf("unexpected root: %+v", out.Root)
	}
	for i, c := range out.Root.Children {
		want := tricky[i]
		if want == "bad\xffutf8" {
			want = "bad\ufffdutf8"
		}
		if c.Name != want {
			t.Errorf("child %d name = %q, want %q", i, c.Name, want)
		}
		if c.Path != "/volume1/share/"+want {
			t.Errorf("child %d path = %q", i, c.Path)
		}
	}
}

func TestWriteSnapshotJSONAggregatesLargeDirectories(t *testing.T) {
	root := &models.FileNode{Name: "big", IsDir: true}
	for i := 0; i < 10; i++ {
		root.Children = append(root.Children, &models.FileNode{Name: fmt.Sprintf("f%d", i), Size: int64(100 - i)})
	}
	sub := &models.FileNode{Name: "tinydir", IsDir: true, Size: 1, Files: 7}
	root.Children = append(root.Children, sub)

	var buf bytes.Buffer
	if err := writeSnapshotJSON(&buf, &models.ScanSnapshot{RootPath: "/x", Root: root}, treeWriteOptions{MaxChildren: 4}); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	var out struct {
		Root decodedNode `json:"root"`
	}
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	kids := out.Root.Children
	if len(kids) != 5 {
		t.Fatalf("expected 4 children + 1 aggregate, got %d", len(kids))
	}
	agg := kids[4]
	if !agg.IsAggregate || agg.Ext != "[aggregate]" {
		t.Fatalf("expected aggregate node, got %+v", agg)
	}
	// f4..f9 sizes 96..91 = 561, plus tinydir 1
	if agg.Size != 562 {
		t.Errorf("aggregate size = %d, want 562", agg.Size)
	}
	// 6 files + 7 files inside tinydir
	if agg.Files != 13 {
		t.Errorf("aggregate files = %d, want 13", agg.Files)
	}
	if kids[0].Path != "" {
		t.Errorf("paths must be omitted for the UI payload, got %q", kids[0].Path)
	}
}
