package main

import (
	"fmt"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

func init() {
	// Not in Go's built-in table, and sniffing gets them wrong.
	for ext, typ := range map[string]string{
		".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf", ".map": "application/json",
	} {
		_ = mime.AddExtensionType(ext, typ)
	}
}

// serveFromRoot serves the file at rel inside dir and reports whether there was one. Root refuses `..` and symlinks
// that lead out of dir. The ETag keeps revalidation cheap for callers that ask for it with Cache-Control: no-cache.
func serveFromRoot(w http.ResponseWriter, r *http.Request, dir, rel, cacheControl string) bool {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	file, err := root.Open(filepath.FromSlash(path.Clean(rel)))
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		return false
	}

	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("ETag", fmt.Sprintf(`W/"%s-%s"`, strconv.FormatInt(info.Size(), 16), strconv.FormatInt(info.ModTime().UnixMilli(), 16)))
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
	return true
}

// serveCDN is a local stand-in for the CDN Grafana loads its frontend from. Each worktree has its own origin,
// `grafana-<name>.localhost`, and this serves that worktree's `public/` folder, so `/public/build/app.js` on it is
// `<worktree>/public/build/app.js`. It never builds anything: whatever is on disk is served, whether it came from
// `worktree:frontend`, `worktree:build` or any other build.
func serveCDN(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	name, ok := nameFromHost(r.Host)
	if !ok {
		http.Error(w, "No worktree selected: the host must be grafana-<name>.localhost.", http.StatusNotFound)
		return
	}
	e, ok := findEntry(name)
	if !ok {
		http.Error(w, fmt.Sprintf("No worktree %q is registered. Run `mise run worktree:frontend` in it.", name), http.StatusNotFound)
		return
	}
	rel, ok := strings.CutPrefix(r.URL.Path, "/public/")
	if !ok {
		http.NotFound(w, r)
		return
	}

	// Rebuilds replace files in place, so a refresh must always revalidate.
	if serveFromRoot(w, r, filepath.Join(e.Path, "public"), rel, "no-cache") {
		return
	}
	if !buildStateOf(e).Built {
		http.Error(w, fmt.Sprintf("Worktree %q has not been built yet. Run `mise run worktree:build` or `mise run worktree:frontend` in it.", name), http.StatusNotFound)
		return
	}
	http.NotFound(w, r)
}
