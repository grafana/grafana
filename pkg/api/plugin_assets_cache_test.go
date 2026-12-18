package api

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/plugins"
)

func TestPluginAssetETags(t *testing.T) {
	etagOf := func(content string) string {
		sum := sha256.Sum256([]byte(content))
		return `W/"` + hex.EncodeToString(sum[:]) + `"`
	}
	installedAt := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	type request struct {
		version string
		file    *plugins.File
	}
	tcs := []struct {
		name     string
		requests []request
		expected []string
	}{
		{
			name: "same file returns the cached ETag",
			requests: []request{
				{version: "1.0.0", file: &plugins.File{Content: []byte("a"), ModTime: installedAt}},
				{version: "1.0.0", file: &plugins.File{Content: []byte("a"), ModTime: installedAt}},
			},
			expected: []string{etagOf("a"), etagOf("a")},
		},
		{
			// Two nodes can install different versions at the same time.
			name: "new version with the same mod time and size gets a new ETag",
			requests: []request{
				{version: "1.0.0", file: &plugins.File{Content: []byte("a"), ModTime: installedAt}},
				{version: "1.1.0", file: &plugins.File{Content: []byte("b"), ModTime: installedAt}},
			},
			expected: []string{etagOf("a"), etagOf("b")},
		},
		{
			name: "changed mod time gets a new ETag",
			requests: []request{
				{version: "1.0.0", file: &plugins.File{Content: []byte("a"), ModTime: installedAt}},
				{version: "1.0.0", file: &plugins.File{Content: []byte("b"), ModTime: installedAt.Add(time.Second)}},
			},
			expected: []string{etagOf("a"), etagOf("b")},
		},
		{
			name: "changed size gets a new ETag",
			requests: []request{
				{version: "1.0.0", file: &plugins.File{Content: []byte("a"), ModTime: installedAt}},
				{version: "1.0.0", file: &plugins.File{Content: []byte("bb"), ModTime: installedAt}},
			},
			expected: []string{etagOf("a"), etagOf("bb")},
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			require.Len(t, tc.expected, len(tc.requests))
			var cache pluginAssetETags
			for i, r := range tc.requests {
				assert.Equal(t, tc.expected[i], cache.get("test-plugin", r.version, "module.js", r.file))
			}
		})
	}

	t.Run("different files of one plugin get their own ETag", func(t *testing.T) {
		var cache pluginAssetETags
		f1 := &plugins.File{Content: []byte("a"), ModTime: installedAt}
		f2 := &plugins.File{Content: []byte("b"), ModTime: installedAt}
		assert.Equal(t, etagOf("a"), cache.get("test-plugin", "1.0.0", "module.js", f1))
		assert.Equal(t, etagOf("b"), cache.get("test-plugin", "1.0.0", "chunk.js", f2))
		assert.Equal(t, etagOf("a"), cache.get("test-plugin", "1.0.0", "module.js", f1))
	})
}

func TestCacheBustValue(t *testing.T) {
	tcs := []struct {
		rawQuery string
		expected string
	}{
		{rawQuery: "", expected: ""},
		{rawQuery: "_cache=1.2.3", expected: "1.2.3"},
		{rawQuery: "foo=bar&_cache=1.2.3", expected: "1.2.3"},
		{rawQuery: "_cache=1.2.3+build.1", expected: "1.2.3+build.1"},
		{rawQuery: "_cache=1.2.3%2Bbuild.1", expected: "1.2.3+build.1"},
		{rawQuery: "_cache=", expected: ""},
		{rawQuery: "_cache=%zz", expected: "%zz"},
		{rawQuery: "_cache=1&_cache=2", expected: "1"},
	}
	for _, tc := range tcs {
		t.Run(tc.rawQuery, func(t *testing.T) {
			assert.Equal(t, tc.expected, cacheBustValue(tc.rawQuery))
		})
	}
}
