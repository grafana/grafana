package embed

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

var (
	errMetadataJSON  = errors.New("metadata is not a JSON object")
	errMetadataKey   = errors.New("metadata contains a NUL character in a key")
	errMetadataValue = errors.New("metadata contains a NUL character in a string value")
)

// ValidateResourceKey rejects identifiers that cannot be stored as PostgreSQL text.
func ValidateResourceKey(group, resource, namespace, name string) error {
	for _, field := range []struct{ name, value string }{
		{"group", group}, {"resource", resource}, {"namespace", namespace}, {"name", name},
	} {
		if strings.ContainsRune(field.value, 0) {
			return fmt.Errorf("%s contains a NUL character", field.name)
		}
	}
	return nil
}

// ValidateFolderUID checks the source annotation before callers resolve or update a folder.
func ValidateFolderUID(folder string) error {
	if strings.ContainsRune(folder, 0) {
		return errors.New("folder contains a NUL character")
	}
	return nil
}

// PrepareItems validates a complete extraction before its caller compares or writes any item.
func PrepareItems(items []Item) ([]Item, error) {
	prepared := make([]Item, len(items))
	for i, item := range items {
		for _, field := range []struct{ name, value string }{
			{"uid", item.UID}, {"subresource", item.Subresource}, {"folder", item.Folder},
		} {
			if strings.ContainsRune(field.value, 0) {
				return nil, fmt.Errorf("items[%d]: %s contains a NUL character", i, field.name)
			}
		}
		item.Content = strings.ReplaceAll(item.Content, "\x00", "")
		item.Title = strings.ReplaceAll(item.Title, "\x00", "")
		if item.Content == "" {
			return nil, fmt.Errorf("items[%d]: content is empty after removing NUL characters", i)
		}
		if item.Title == "" {
			return nil, fmt.Errorf("items[%d]: title is empty after removing NUL characters", i)
		}
		if err := validateMetadata(item.Metadata); err != nil {
			return nil, fmt.Errorf("items[%d]: %w", i, err)
		}
		prepared[i] = item
	}
	return prepared, nil
}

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
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return errMetadataJSON
	}
	if err := inspectObject(dec); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errMetadataJSON
	}
	return nil
}

func inspectObject(dec *json.Decoder) error {
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return errMetadataJSON
		}
		name, ok := key.(string)
		if !ok {
			return errMetadataJSON
		}
		if strings.ContainsRune(name, 0) {
			return errMetadataKey
		}
		if err := inspectValue(dec); err != nil {
			return err
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return errMetadataJSON
	}
	return nil
}

func inspectValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return errMetadataJSON
	}
	switch value := tok.(type) {
	case string:
		if strings.ContainsRune(value, 0) {
			return errMetadataValue
		}
	case json.Delim:
		switch value {
		case '{':
			return inspectObject(dec)
		case '[':
			for dec.More() {
				if err := inspectValue(dec); err != nil {
					return err
				}
			}
			if end, err := dec.Token(); err != nil || end != json.Delim(']') {
				return errMetadataJSON
			}
		default:
			return errMetadataJSON
		}
	}
	return nil
}
