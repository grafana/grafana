package api

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLegacyPlaylistPath(t *testing.T) {
	assert.Equal(t, "/", legacyPlaylistPath("/api/playlists"))
	assert.Equal(t, "/:uid", legacyPlaylistPath("/api/playlists/{uid}"))
	assert.Equal(t, "/:uid/items", legacyPlaylistPath("/api/playlists/{uid}/items"))
}
