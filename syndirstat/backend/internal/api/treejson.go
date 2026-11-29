package api

import (
	"bufio"
	"encoding/json"
	"io"
	"strconv"
	"unicode/utf8"

	"syndirstat/internal/models"
)

// MaxChildrenPerDir caps how many children of a single directory are sent to the browser.
// Children are pre-sorted largest first, so the remainder (the smallest items) is folded
// into one aggregate node. This keeps pathological folders (mail spools, caches, camera
// dumps with 100k+ files) from producing multi-hundred-megabyte responses.
const MaxChildrenPerDir = 2000

type treeWriteOptions struct {
	MaxChildren  int  // 0 = unlimited
	IncludePaths bool // emit "path" per node (exports); the UI rebuilds paths itself
}

// writeSnapshotJSON streams a snapshot as JSON without building the whole document in
// memory. The tree is encoded by hand: no reflection, no per-node allocations beyond the
// buffered writer, and optional per-directory aggregation.
func writeSnapshotJSON(w io.Writer, snap *models.ScanSnapshot, opts treeWriteOptions) error {
	shallow := *snap
	root := shallow.Root
	shallow.Root = nil

	head, err := json.Marshal(&shallow)
	if err != nil {
		return err
	}

	bw := bufio.NewWriterSize(w, 64*1024)
	if root == nil {
		_, _ = bw.Write(head)
		_ = bw.WriteByte('\n')
		return bw.Flush()
	}

	// head is `{...}`; splice the streamed tree in before the closing brace.
	_, _ = bw.Write(head[:len(head)-1])
	if len(head) > 2 {
		_ = bw.WriteByte(',')
	}
	_, _ = bw.WriteString(`"root":`)

	tw := &treeWriter{bw: bw, opts: opts}
	tw.writeNode(root, snap.RootPath)

	_, _ = bw.WriteString("}\n")
	return bw.Flush()
}

type treeWriter struct {
	bw      *bufio.Writer
	opts    treeWriteOptions
	scratch [32]byte
}

func (t *treeWriter) writeInt(prefix string, v int64) {
	_, _ = t.bw.WriteString(prefix)
	_, _ = t.bw.Write(strconv.AppendInt(t.scratch[:0], v, 10))
}

func (t *treeWriter) writeNode(n *models.FileNode, path string) {
	b := t.bw
	_, _ = b.WriteString(`{"name":`)
	writeJSONString(b, n.Name)
	if t.opts.IncludePaths {
		_, _ = b.WriteString(`,"path":`)
		writeJSONString(b, path)
	}
	if n.IsDir {
		_, _ = b.WriteString(`,"is_dir":true`)
	} else {
		_, _ = b.WriteString(`,"is_dir":false`)
	}
	t.writeInt(`,"size":`, n.Size)
	t.writeInt(`,"allocated":`, n.Allocated)
	t.writeInt(`,"mtime":`, n.Mtime)
	if n.Ext != "" {
		_, _ = b.WriteString(`,"ext":`)
		writeJSONString(b, n.Ext)
	}
	if n.Files != 0 {
		t.writeInt(`,"files":`, n.Files)
	}
	if n.Dirs != 0 {
		t.writeInt(`,"dirs":`, n.Dirs)
	}
	if n.IsRecycle {
		_, _ = b.WriteString(`,"is_recycle":true`)
	}
	if n.IsSynoMeta {
		_, _ = b.WriteString(`,"is_syno_meta":true`)
	}
	if n.Error != "" {
		_, _ = b.WriteString(`,"error":`)
		writeJSONString(b, n.Error)
	}

	if len(n.Children) > 0 {
		_, _ = b.WriteString(`,"children":[`)
		limit := len(n.Children)
		if t.opts.MaxChildren > 0 && limit > t.opts.MaxChildren {
			limit = t.opts.MaxChildren
		}
		for i := 0; i < limit; i++ {
			if i > 0 {
				_ = b.WriteByte(',')
			}
			c := n.Children[i]
			childPath := ""
			if t.opts.IncludePaths {
				childPath = models.JoinPath(path, c.Name)
			}
			t.writeNode(c, childPath)
		}
		if rest := n.Children[limit:]; len(rest) > 0 {
			var size, alloc, files int64
			for _, c := range rest {
				size += c.Size
				alloc += c.Allocated
				if c.IsDir {
					files += c.Files
				} else {
					files++
				}
			}
			_, _ = b.WriteString(`,{"name":`)
			writeJSONString(b, strconv.Itoa(len(rest))+" smaller items")
			_, _ = b.WriteString(`,"is_dir":false`)
			t.writeInt(`,"size":`, size)
			t.writeInt(`,"allocated":`, alloc)
			_, _ = b.WriteString(`,"mtime":0,"ext":"[aggregate]"`)
			t.writeInt(`,"files":`, files)
			_, _ = b.WriteString(`,"is_aggregate":true}`)
		}
		_ = b.WriteByte(']')
	}
	_ = b.WriteByte('}')
}

const hexDigits = "0123456789abcdef"

// writeJSONString writes s as a JSON string literal. Invalid UTF-8 (possible in Linux
// filenames) is replaced with U+FFFD, matching encoding/json.
func writeJSONString(b *bufio.Writer, s string) {
	_ = b.WriteByte('"')
	start := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if c >= 0x20 && c != '"' && c != '\\' {
				i++
				continue
			}
			_, _ = b.WriteString(s[start:i])
			switch c {
			case '"':
				_, _ = b.WriteString(`\"`)
			case '\\':
				_, _ = b.WriteString(`\\`)
			case '\n':
				_, _ = b.WriteString(`\n`)
			case '\r':
				_, _ = b.WriteString(`\r`)
			case '\t':
				_, _ = b.WriteString(`\t`)
			default:
				_, _ = b.WriteString(`\u00`)
				_ = b.WriteByte(hexDigits[c>>4])
				_ = b.WriteByte(hexDigits[c&0xF])
			}
			i++
			start = i
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			_, _ = b.WriteString(s[start:i])
			_, _ = b.WriteString(`\ufffd`)
			i += size
			start = i
			continue
		}
		if r == '\u2028' || r == '\u2029' {
			_, _ = b.WriteString(s[start:i])
			if r == '\u2028' {
				_, _ = b.WriteString(`\u2028`)
			} else {
				_, _ = b.WriteString(`\u2029`)
			}
			i += size
			start = i
			continue
		}
		i += size
	}
	_, _ = b.WriteString(s[start:])
	_ = b.WriteByte('"')
}
