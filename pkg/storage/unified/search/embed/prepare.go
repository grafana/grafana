package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

var (
	errMetadataJSON  = errors.New("metadata is not a JSON object")
	errMetadataKey   = errors.New("metadata contains a NUL character in a key")
	errMetadataValue = errors.New("metadata contains a NUL character in a string value")
)

// ValidateFolderUID checks the folder annotation before lookup or update.
// Bulk imports supply it separately from the validated storage key.
func ValidateFolderUID(folder string) error {
	if strings.ContainsRune(folder, 0) {
		return errors.New("folder contains a NUL character")
	}
	return nil
}

// ExtractPreparedItems selects and prepares a complete extraction before comparison or writes.
func ExtractPreparedItems(ctx context.Context, builder Builder, key *resourcepb.ResourceKey, value []byte, folderTitle string) ([]Item, error) {
	items, err := builder.Extract(ctx, key, value, folderTitle)
	if err != nil {
		return nil, err
	}
	if maxItems := builder.MaxItemsPerResource(); maxItems > 0 && len(items) > maxItems {
		items = items[:maxItems]
	}
	return PrepareItems(items)
}

// PrepareItems validates a complete selected set before its caller compares or writes any item.
func PrepareItems(items []Item) ([]Item, error) {
	var prepared []Item
	for i, item := range items {
		cleaned, changed := item.clean()
		if err := cleaned.validate(); err != nil {
			return nil, fmt.Errorf("items[%d]: %w", i, err)
		}
		if changed {
			if prepared == nil {
				prepared = slices.Clone(items)
			}
			prepared[i] = cleaned
		}
	}
	if prepared == nil {
		return items, nil
	}
	return prepared, nil
}

// clean strips NULs from content and display titles so PostgreSQL can store them as text.
func (item Item) clean() (Item, bool) {
	cleaned := item
	cleaned.Content = strings.ReplaceAll(item.Content, "\x00", "")
	cleaned.Title = strings.ReplaceAll(item.Title, "\x00", "")
	return cleaned, cleaned.Content != item.Content || cleaned.Title != item.Title
}

// validate requires nonempty content and title after cleaning, rejects NULs in
// the UID and subresource, and checks the structured metadata.
func (item Item) validate() error {
	if strings.ContainsRune(item.UID, 0) {
		return errors.New("uid contains a NUL character")
	}
	if strings.ContainsRune(item.Subresource, 0) {
		return errors.New("subresource contains a NUL character")
	}
	if item.Content == "" {
		return errors.New("content is empty after removing NUL characters")
	}
	if item.Title == "" {
		return errors.New("title is empty after removing NUL characters")
	}
	return validateMetadata(item.Metadata)
}

// validateMetadata accepts absent metadata or a JSON object without NULs in
// decoded keys or string values, leaving valid bytes unchanged.
func validateMetadata(raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(raw) {
		return errMetadataJSON
	}
	if !bytes.Contains(raw, []byte(`\u0000`)) {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errMetadataJSON
		}
		if value, ok := tok.(string); ok && strings.ContainsRune(value, 0) {
			// In valid JSON only an object key can be followed by a colon.
			if bytes.HasPrefix(bytes.TrimSpace(raw[dec.InputOffset():]), []byte(":")) {
				return errMetadataKey
			}
			return errMetadataValue
		}
	}
}
