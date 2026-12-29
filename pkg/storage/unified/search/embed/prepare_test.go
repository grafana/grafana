package embed_test

import (
	"encoding/json"
	"testing"

	"github.com/grafana/grafana/pkg/storage/unified/search/embed"
	"github.com/stretchr/testify/require"
)

func TestPrepareItemsCleansDisplayText(t *testing.T) {
	metadata := json.RawMessage(` { "nested": ["literal\\u0000", 12345678901234567890] } `)
	original := []embed.Item{{UID: "dash", Title: "é\x00界", Content: "α\x00β\\u0000", Metadata: metadata}}
	prepared, err := embed.PrepareItems(original)
	require.NoError(t, err)
	require.Equal(t, "é界", prepared[0].Title)
	require.Equal(t, "αβ\\u0000", prepared[0].Content)
	require.Equal(t, metadata, prepared[0].Metadata)
	require.Equal(t, "é\x00界", original[0].Title)
}

func TestPrepareItemsRejectsInvalidSelectedItem(t *testing.T) {
	tests := []struct {
		name string
		item embed.Item
		want string
	}{
		{"empty content", embed.Item{UID: "dash", Title: "ok", Content: "\x00"}, "items[1]: content is empty after removing NUL characters"},
		{"empty title", embed.Item{UID: "dash", Title: "\x00", Content: "ok"}, "items[1]: title is empty after removing NUL characters"},
		{"uid", embed.Item{UID: "secret\x00", Title: "ok", Content: "ok"}, "items[1]: uid contains a NUL character"},
		{"subresource", embed.Item{UID: "dash", Subresource: "secret\x00", Title: "ok", Content: "ok"}, "items[1]: subresource contains a NUL character"},
		{"nested metadata value", embed.Item{UID: "dash", Title: "ok", Content: "ok", Metadata: json.RawMessage(`{"outer":[{"inner":"secret\u0000"}]}`)}, "items[1]: metadata contains a NUL character in a string value"},
		{"duplicate metadata key", embed.Item{UID: "dash", Title: "ok", Content: "ok", Metadata: json.RawMessage(`{"valid":1,"secret\u0000":2,"secret\u0000":3}`)}, "items[1]: metadata contains a NUL character in a key"},
		{"overwritten metadata value", embed.Item{UID: "dash", Title: "ok", Content: "ok", Metadata: json.RawMessage(`{"same":"secret\u0000","same":"ok"}`)}, "items[1]: metadata contains a NUL character in a string value"},
		{"malformed metadata", embed.Item{UID: "dash", Title: "ok", Content: "ok", Metadata: json.RawMessage(`{"secret":`)}, "items[1]: metadata is not a JSON object"},
		{"trailing metadata", embed.Item{UID: "dash", Title: "ok", Content: "ok", Metadata: json.RawMessage(`{} {}`)}, "items[1]: metadata is not a JSON object"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := embed.PrepareItems([]embed.Item{{UID: "valid", Title: "valid", Content: "valid"}, tt.item})
			require.EqualError(t, err, tt.want)
			require.NotContains(t, err.Error(), "secret")
		})
	}
}
