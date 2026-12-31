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

// pluginAssetETags caches content hashes so that the node does not hash a file on every request.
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

	// Weak, because the gzip middleware sends the same ETag for the gzip and the identity body.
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

// cacheBustValue does not use url.ParseQuery, because it turns the "+" that encodeURI keeps into a space.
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

// isOtherPluginVersionRequest reports if module.js is requested for a version that this node does not have.
func isOtherPluginVersionRequest(installedVersion, assetPath, rawQuery string) bool {
	if assetPath != "module.js" || installedVersion == "" {
		return false
	}
	requested := cacheBustValue(rawQuery)
	return requested != "" && requested != installedVersion
}
