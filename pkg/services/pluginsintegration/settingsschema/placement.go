package settingsschema

import (
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	maxTitle        = 200
	maxDescription  = 2000
	maxKeywords     = 20
	maxKeyword      = 50
	maxShortString  = 64 // group, icon
	maxPageID       = 64
	maxPageDesc     = 500
	maxPageURL      = 512
	maxSections     = 10
	maxSectionName  = 100
	maxRequiresList = 5
	maxPagePaths    = 5
)

var (
	pageIDFormat   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	requiresFormat = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,100}$`)
)

// HasForm reports whether the schema describes the plugin's settings. A schema
// with `x-grafana-settings.form: false` only lists pages: the plugin's jsonData
// and secrets are its own, so nothing is validated against it.
func (s *Schema) HasForm() bool {
	p, _ := s.Spec["x-grafana-settings"].(map[string]any)
	form, ok := p["form"].(bool)
	return !ok || form
}

// Placement is what the hub needs to list a plugin. The annotation is written
// by the plugin's author, so only the known keys are copied, bounded in size;
// everything else is dropped. The spec's own title and description win over
// the annotation's. pluginID limits where a page may link to.
func (s *Schema) Placement(pluginID string) map[string]any {
	out := map[string]any{}
	p, _ := s.Spec["x-grafana-settings"].(map[string]any)

	putString(out, "group", p["group"], maxShortString, false)
	putString(out, "icon", p["icon"], maxShortString, false)
	putNumber(out, "weight", p["weight"])
	if form, ok := p["form"].(bool); ok {
		out["form"] = form
	}
	putString(out, "title", p["title"], maxTitle, true)
	putString(out, "description", p["description"], maxDescription, true)
	putString(out, "title", s.Spec["title"], maxTitle, true)
	putString(out, "description", s.Spec["description"], maxDescription, true)
	putKeywords(out, p["keywords"])

	sections := sanitizeSections(p["sections"])
	if len(sections) > 0 {
		list := make([]any, 0, len(sections))
		for _, sec := range sections {
			list = append(list, sec)
		}
		out["sections"] = list
	}

	if raw, ok := p["pages"].([]any); ok {
		pages := make([]any, 0, len(raw))
		for _, r := range raw {
			if len(pages) == maxPlacementPgs {
				break
			}
			if page := sanitizePage(r, pluginID, sections); page != nil {
				pages = append(pages, page)
			}
		}
		out["pages"] = pages
	}
	return out
}

func sanitizePage(raw any, pluginID string, sections []map[string]any) map[string]any {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	id, ok := m["id"].(string)
	if !ok || len(id) > maxPageID || !pageIDFormat.MatchString(id) {
		return nil
	}
	url, ok := m["url"].(string)
	if !ok || !pageURLAllowed(url, pluginID) {
		return nil
	}
	page := map[string]any{"id": id, "url": url}
	putString(page, "title", m["title"], maxTitle, true)
	putString(page, "description", m["description"], maxPageDesc, true)
	putString(page, "icon", m["icon"], maxShortString, false)
	putNumber(page, "weight", m["weight"])
	putKeywords(page, m["keywords"])
	if sec, ok := m["section"].(string); ok && slices.ContainsFunc(sections, func(s map[string]any) bool { return s["id"] == sec }) {
		page["section"] = sec
	}
	if raw, ok := m["paths"].([]any); ok {
		paths := make([]any, 0, min(len(raw), maxPagePaths))
		for _, r := range raw {
			if u, ok := r.(string); ok && pageURLAllowed(u, pluginID) {
				paths = append(paths, u)
				if len(paths) == maxPagePaths {
					break
				}
			}
		}
		if len(paths) > 0 {
			page["paths"] = paths
		}
	}
	if req := sanitizeRequires(m["requires"]); req != nil {
		page["requires"] = req
	}
	if env, ok := m["env"].(string); ok && (env == "cloud" || env == "onprem") {
		page["env"] = env
	}
	return page
}

// sanitizeRequires accepts one RBAC action, or a list of up to maxRequires of
// them (any of). A list with an invalid element is dropped entirely.
func sanitizeRequires(v any) any {
	switch r := v.(type) {
	case string:
		if requiresFormat.MatchString(r) {
			return r
		}
	case []any:
		if len(r) == 0 || len(r) > maxRequiresList {
			return nil
		}
		for _, e := range r {
			if s, ok := e.(string); !ok || !requiresFormat.MatchString(s) {
				return nil
			}
		}
		return slices.Clone(r)
	}
	return nil
}

// sanitizeSections keeps the first maxSections well formed sections, the first
// of any id that repeats.
func sanitizeSections(v any) []map[string]any {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []map[string]any
	seen := map[string]bool{}
	for _, r := range raw {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		id, ok := m["id"].(string)
		if !ok || len(id) > maxPageID || !pageIDFormat.MatchString(id) || seen[id] {
			continue
		}
		sec := map[string]any{"id": id}
		putString(sec, "title", m["title"], maxSectionName, true)
		if _, ok := sec["title"]; !ok {
			continue
		}
		seen[id] = true
		out = append(out, sec)
		if len(out) == maxSections {
			break
		}
	}
	return out
}

// pageURLAllowed accepts a path inside the plugin's own routes: /a/<pluginId>
// or /plugins/<pluginId>, followed by the end, a slash, a query or a fragment.
func pageURLAllowed(url, pluginID string) bool {
	if len(url) > maxPageURL || strings.Contains(url, "..") || strings.ContainsAny(url, `%\\;`) {
		return false
	}
	for _, r := range url {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, prefix := range []string{"/a/" + pluginID, "/plugins/" + pluginID} {
		if rest, ok := strings.CutPrefix(url, prefix); ok {
			return rest == "" || strings.ContainsRune("/?#", rune(rest[0]))
		}
	}
	return false
}

// putString stores v under key when it is a non-empty string. A longer string
// is cut to max characters when truncate is set, otherwise dropped.
func putString(out map[string]any, key string, v any, max int, truncate bool) {
	s, ok := v.(string)
	if !ok || s == "" {
		return
	}
	if utf8.RuneCountInString(s) > max {
		if !truncate {
			return
		}
		s = string([]rune(s)[:max])
	}
	out[key] = s
}

func putNumber(out map[string]any, key string, v any) {
	if n, ok := v.(float64); ok && !math.IsNaN(n) && !math.IsInf(n, 0) {
		out[key] = n
	}
}

func putKeywords(out map[string]any, v any) {
	raw, ok := v.([]any)
	if !ok {
		return
	}
	keywords := make([]any, 0, min(len(raw), maxKeywords))
	for _, k := range raw {
		if s, ok := k.(string); ok && s != "" && utf8.RuneCountInString(s) <= maxKeyword {
			keywords = append(keywords, s)
			if len(keywords) == maxKeywords {
				break
			}
		}
	}
	if len(keywords) > 0 {
		out["keywords"] = keywords
	}
}
