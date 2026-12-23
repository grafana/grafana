package pluginroute

import (
	"fmt"
	"net/http"
	"strings"

	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
)

// validateVersionRewrites checks that each version declared as a rewrite names
// a served version that is not a rewrite itself, and declares nothing of its
// own: it is served entirely from the version it names.
func validateVersionRewrites(pluginID string, group sdkmanifest.GroupDefinition) error {
	for _, v := range group.Versions {
		if v.Rewrite == "" {
			continue
		}
		if v.Served || len(group.KindNamesForVersion(v.Name)) > 0 || len(v.OpenAPI.Paths) > 0 {
			return fmt.Errorf("plugin %q: version %s is a rewrite of %s, so it may not be served or declare kinds or routes itself", pluginID, v.Name, v.Rewrite)
		}
		target := findServedVersion(group, v.Rewrite)
		if target == nil || target.Rewrite != "" {
			return fmt.Errorf("plugin %q: version %s is a rewrite of %s, which is not a served version", pluginID, v.Name, v.Rewrite)
		}
	}
	return nil
}

func findServedVersion(group sdkmanifest.GroupDefinition, name string) *sdkmanifest.VersionDefinition {
	for i := range group.Versions {
		if v := &group.Versions[i]; v.Name == name && v.Served {
			return v
		}
	}
	return nil
}

// withVersionRewrites serves each version the group declares as a rewrite
// from the version it names. The path is rewritten before the API server
// parses it, so storage, custom routes and OpenAPI all answer as the target
// version, and objects carry its apiVersion. A rewrite is not listed in
// discovery: clients find it only by asking for it.
func withVersionRewrites(group sdkmanifest.GroupDefinition, next http.Handler) http.Handler {
	rewrites := map[string]string{}
	for _, v := range group.Versions {
		if v.Rewrite != "" {
			rewrites[v.Name] = v.Rewrite
		}
	}
	if len(rewrites) == 0 {
		return next
	}
	prefixes := []string{"/apis/" + group.Group + "/", "/openapi/v3/apis/" + group.Group + "/"}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if path, ok := rewriteVersionPath(r.URL.Path, prefixes, rewrites); ok {
			u := *r.URL
			u.Path, u.RawPath = path, ""
			r = r.WithContext(r.Context())
			r.URL = &u
		}
		next.ServeHTTP(w, r)
	})
}

func rewriteVersionPath(path string, prefixes []string, rewrites map[string]string) (string, bool) {
	for _, prefix := range prefixes {
		rest, ok := strings.CutPrefix(path, prefix)
		if !ok {
			continue
		}
		version, tail, hasTail := strings.Cut(rest, "/")
		target, ok := rewrites[version]
		if !ok {
			return path, false
		}
		if hasTail {
			return prefix + target + "/" + tail, true
		}
		return prefix + target, true
	}
	return path, false
}
