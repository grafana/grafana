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

// serveCDN is a local stand-in for the CDN Grafana loads its frontend from. The proxy tags each request with the
// worktree it belongs to (frontendHeader) and this serves that worktree's `public/` folder, so `/public/build/app.js`
// on `<name>.localhost` is `<worktree>/public/build/app.js`. It never builds anything: whatever is on disk is served,
// whether it came from `worktree:frontend`, `worktree:build` or any other build.
func serveCDN(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	name := r.Header.Get(frontendHeader)
	if !frontendName.MatchString(name) {
		http.Error(w, "No frontend selected: missing or invalid "+frontendHeader+" header.", http.StatusNotFound)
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

	// Root refuses `..` and symlinks that lead out of public/.
	root, err := os.OpenRoot(filepath.Join(e.Path, "public"))
	if err != nil {
		http.Error(w, fmt.Sprintf("Worktree %q has no public/ folder at %s.", name, e.Path), http.StatusNotFound)
		return
	}
	defer root.Close()

	file, err := root.Open(filepath.FromSlash(path.Clean(rel)))
	if err != nil {
		if !buildStateOf(e).Built {
			http.Error(w, fmt.Sprintf("Worktree %q has not been built yet. Run `mise run worktree:build` or `mise run worktree:frontend` in it.", name), http.StatusNotFound)
			return
		}
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}

	// Rebuilds replace files in place, so a refresh must always revalidate; the ETag keeps that cheap.
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", fmt.Sprintf(`W/"%s-%s"`, strconv.FormatInt(info.Size(), 16), strconv.FormatInt(info.ModTime().UnixMilli(), 16)))
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}
