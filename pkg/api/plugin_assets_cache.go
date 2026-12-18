package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/grafana/grafana/pkg/plugins"
)

// pluginAssetETags caches the content hash of served plugin asset files, so that the node
// does not hash a file on every request. There is one entry per plugin file. An entry is
// used only while the installed version, mod time and size are the same.
// The zero value is ready to use.
type pluginAssetETags struct {
	entries sync.Map // key: pluginID + "/" + assetPath, value: pluginAssetETag
}

type pluginAssetETag struct {
	version string
	modTime time.Time
	size    int
	etag    string
}

func (c *pluginAssetETags) get(pluginID, pluginVersion, assetPath string, f *plugins.File) string {
	key := pluginID + "/" + assetPath
	if v, ok := c.entries.Load(key); ok {
		e := v.(pluginAssetETag)
		if e.version == pluginVersion && e.modTime.Equal(f.ModTime) && e.size == len(f.Content) {
			return e.etag
		}
	}

	// Weak, because the gzip middleware can send this ETag for both the gzip and the
	// identity body. http.ServeContent compares If-None-Match weakly, so 304 still works.
	sum := sha256.Sum256(f.Content)
	etag := `W/"` + hex.EncodeToString(sum[:]) + `"`
	c.entries.Store(key, pluginAssetETag{
		version: pluginVersion,
		modTime: f.ModTime,
		size:    len(f.Content),
		etag:    etag,
	})
	return etag
}

// cacheBustValue returns the first _cache value of a raw query. The frontend builds the
// value with encodeURI, which does not encode "+", so the value is decoded as a path
// segment and not with url.ParseQuery, which would turn "+" into a space.
func cacheBustValue(rawQuery string) string {
	for rawQuery != "" {
		var param string
		param, rawQuery, _ = strings.Cut(rawQuery, "&")
		key, value, _ := strings.Cut(param, "=")
		if key != "_cache" {
			continue
		}
		if decoded, err := url.PathUnescape(value); err == nil {
			return decoded
		}
		return value
	}
	return ""
}

// isOtherPluginVersionRequest reports if the browser asks for module.js of a plugin version
// that is not installed on this node. This happens when nodes run different versions of a
// plugin, for example during a rollout.
func isOtherPluginVersionRequest(installedVersion, assetPath, rawQuery string) bool {
	if assetPath != "module.js" || installedVersion == "" {
		return false
	}
	requested := cacheBustValue(rawQuery)
	return requested != "" && requested != installedVersion
}
