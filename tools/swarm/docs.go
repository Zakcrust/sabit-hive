package main

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DocFile is one document the team wrote that the monitor can show.
type DocFile struct {
	Path  string `json:"path"`
	Group string `json:"group"`
	Title string `json:"title"`
	Kind  string `json:"kind"` // md | html | text
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

const (
	maxDocBytes   = 5 << 20
	maxDocsListed = 3000
)

var docTypes = map[string]string{
	".md": "text/markdown; charset=utf-8", ".html": "text/html; charset=utf-8",
	".yaml": "text/plain; charset=utf-8", ".yml": "text/plain; charset=utf-8", ".sql": "text/plain; charset=utf-8",
	".txt": "text/plain; charset=utf-8", ".mmd": "text/plain; charset=utf-8", ".json": "text/plain; charset=utf-8",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".svg": "image/svg+xml",
}

func docKind(ext string) string {
	switch ext {
	case ".md":
		return "md"
	case ".html":
		return "html"
	case ".yaml", ".yml", ".sql", ".txt", ".mmd", ".json":
		return "text"
	}
	return ""
}

// docRel reports whether rel (slash-separated, relative to the project root) may be served.
func docRel(rel string) bool {
	if rel == "CONTEXT.md" || rel == "DESIGN.md" {
		return true
	}
	return strings.HasPrefix(rel, "docs/")
}

// listDocs returns the documents under docs/ plus CONTEXT.md and DESIGN.md.
func listDocs(root string) []DocFile {
	out := []DocFile{}
	add := func(rel string, info fs.FileInfo) {
		ext := strings.ToLower(filepath.Ext(rel))
		kind := docKind(ext)
		if kind == "" {
			return
		}
		group := "project"
		if strings.HasPrefix(rel, "docs/design/mockups/") {
			group = "mockups"
		} else if parts := strings.Split(rel, "/"); len(parts) > 2 && parts[0] == "docs" {
			group = parts[1]
		} else if len(parts) == 2 && parts[0] == "docs" {
			group = "docs"
		}
		d := DocFile{Path: rel, Group: group, Kind: kind, Size: info.Size(), MTime: info.ModTime().Unix(), Title: filepath.Base(rel)}
		if kind == "md" {
			if t := firstHeading(filepath.Join(root, filepath.FromSlash(rel))); t != "" {
				d.Title = t
			}
		}
		out = append(out, d)
	}
	for _, f := range []string{"CONTEXT.md", "DESIGN.md"} {
		if info, err := os.Lstat(filepath.Join(root, f)); err == nil && info.Mode().IsRegular() {
			add(f, info)
		}
	}
	base := filepath.Join(root, "docs")
	filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if n := d.Name(); n == "node_modules" || strings.HasPrefix(n, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".") || len(out) >= maxDocsListed {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		add(filepath.ToSlash(rel), info)
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].Group != out[j].Group {
			return out[i].Group < out[j].Group
		}
		return out[i].Path < out[j].Path
	})
	return out
}

func firstHeading(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, 4096)
	n, _ := f.Read(buf)
	for _, ln := range strings.Split(string(buf[:n]), "\n") {
		ln = strings.TrimSpace(ln)
		if strings.HasPrefix(ln, "# ") {
			return strings.TrimSpace(ln[2:])
		}
	}
	return ""
}

// serveDoc writes one document. Paths are checked lexically and again after symlinks are resolved.
func serveDoc(root string, w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("path")
	if rel == "" || strings.ContainsRune(rel, 0) || strings.Contains(rel, "\\") || filepath.IsAbs(rel) {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	rel = filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel)))
	ct, ok := docTypes[strings.ToLower(filepath.Ext(rel))]
	if !docRel(rel) || !ok {
		http.Error(w, "not a document", http.StatusNotFound)
		return
	}
	full := filepath.Join(root, filepath.FromSlash(rel))
	realRoot, err1 := filepath.EvalSymlinks(root)
	real, err2 := filepath.EvalSymlinks(full)
	if err1 != nil || err2 != nil || !strings.HasPrefix(real, realRoot+string(filepath.Separator)) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	info, err := os.Stat(real)
	if err != nil || !info.Mode().IsRegular() {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if info.Size() > maxDocBytes {
		http.Error(w, "file too large", http.StatusRequestEntityTooLarge)
		return
	}
	b, err := os.ReadFile(real)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", ct)
	// Pages and SVG can carry script: they render only inside a sandbox, never with this origin's rights.
	if strings.HasPrefix(ct, "text/html") || ct == "image/svg+xml" {
		w.Header().Set("Content-Security-Policy", "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; frame-ancestors 'self'")
	}
	w.Write(b)
}

// serveDiagram returns the page that draws Mermaid source. It carries the bundled library inline, so it needs no
// subresource request, and its CSP sandboxes it to an opaque origin with no network. Source arrives by postMessage.
func serveDiagram(w http.ResponseWriter, r *http.Request) {
	page, err1 := vendorFS.ReadFile("vendor/diagram.html")
	lib, err2 := vendorFS.ReadFile("vendor/mermaid.min.js")
	if err1 != nil || err2 != nil {
		http.Error(w, "diagram renderer missing", http.StatusInternalServerError)
		return
	}
	js := strings.ReplaceAll(string(lib), "</script", "<\\/script")
	out := strings.Replace(string(page), "<!--MERMAID-->", "<script>"+js+"</script>", 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; font-src data:; frame-ancestors 'self'")
	w.Write([]byte(out))
}
