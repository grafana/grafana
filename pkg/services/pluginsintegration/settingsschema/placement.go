package settingsschema

import (
	"math"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	maxTitle       = 200
	maxDescription = 2000
	maxKeywords    = 20
	maxKeyword     = 50
	maxShortString = 64 // group, icon
	maxPageID      = 64
	maxPageDesc    = 500
	maxPageURL     = 512
)

var pageIDFormat = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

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

	if raw, ok := p["pages"].([]any); ok {
		pages := make([]any, 0, len(raw))
		for _, r := range raw {
			if len(pages) == maxPlacementPgs {
				break
			}
			if page := sanitizePage(r, pluginID); page != nil {
				pages = append(pages, page)
			}
		}
		out["pages"] = pages
	}
	return out
}

func sanitizePage(raw any, pluginID string) map[string]any {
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
	return page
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
