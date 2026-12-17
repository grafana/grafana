package chunked

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/experimental/datasourcetest"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
)

// Read JSON lines into a full QueryDataResponse (useful for testing)
func AccumulateJSONLines(jsonl io.Reader) (*backend.QueryDataResponse, error) {
	return datasourcetest.AccumulateJSON(func(yield func(*pluginv2.QueryChunkedDataResponse, error) bool) {
		decoder := jsontext.NewDecoder(jsonl, jsontext.AllowDuplicateNames(true))
		for {
			chunk, err := readJSONLineRecord(decoder)
			if err != nil {
				if errors.Is(err, io.EOF) {
					return
				}
				yield(nil, err)
				return
			}
			if !yield(chunk, nil) {
				return // Caller stopped iterating
			}
		}
	})
}

type statusRecord struct {
	kind      string
	statusStr string
	message   string
	reason    string
	code      int32
}

func readJSONLineRecord(decoder *jsontext.Decoder) (*pluginv2.QueryChunkedDataResponse, error) {
	if err := readToken(decoder, jsontext.KindBeginObject); err != nil {
		return nil, err
	}

	chunk := &pluginv2.QueryChunkedDataResponse{
		Format: pluginv2.DataFrameFormat_JSON,
	}
	var st statusRecord
	var err error

	for decoder.PeekKind() != '}' {
		keyTok, readErr := decoder.ReadToken()
		if readErr != nil {
			return nil, readErr
		}
		if err = readRecordField(decoder, keyTok.String(), chunk, &st); err != nil {
			return nil, err
		}
	}

	if err = readToken(decoder, jsontext.KindEndObject); err != nil {
		return nil, err
	}
	if err = checkStatusRecord(chunk, st); err != nil {
		return nil, err
	}
	return chunk, nil
}

func readRecordField(decoder *jsontext.Decoder, key string, chunk *pluginv2.QueryChunkedDataResponse, st *statusRecord) error {
	var err error
	switch key {
	case "refId":
		chunk.RefId, err = readStringValue(decoder)
	case "frameId":
		chunk.FrameId, err = readStringValue(decoder)
	case "error":
		chunk.Error, err = readStringValue(decoder)
	case "errorSource":
		chunk.ErrorSource, err = readStringValue(decoder)
	case "status":
		if decoder.PeekKind() == '"' && chunk.RefId == "" {
			st.statusStr, err = readStringValue(decoder)
		} else {
			chunk.Status, err = readInt32Value(decoder)
		}
	case "frame":
		var val jsontext.Value
		val, err = decoder.ReadValue()
		if err == nil {
			// This needs to clone because the same buffer is used for PeekKind()
			chunk.Frame, err = val.Clone().MarshalJSON()
		}
	case "kind":
		st.kind, err = readStringValue(decoder)
	case "apiVersion":
		_, err = readStringValue(decoder)
	case "message":
		st.message, err = readStringValue(decoder)
	case "reason":
		st.reason, err = readStringValue(decoder)
	case "code":
		st.code, err = readInt32Value(decoder)
	case "metadata", "details":
		_, err = decoder.ReadValue()
	default:
		err = fmt.Errorf("unsupported property: %s (offset:%d)", key, decoder.InputOffset())
	}
	return err
}

func checkStatusRecord(chunk *pluginv2.QueryChunkedDataResponse, st statusRecord) error {
	if st.kind == "Status" || (st.kind == "" && chunk.RefId == "" && st.statusStr == "Failure") {
		if st.statusStr != "Failure" {
			return fmt.Errorf("unexpected non-failure Status in chunked response: %q", st.statusStr)
		}
		return fmt.Errorf("chunked query failed (code=%d reason=%s): %s", st.code, st.reason, st.message)
	}
	if st.statusStr != "" {
		return fmt.Errorf("expected number for status, got string %q", st.statusStr)
	}
	if st.kind != "" || st.message != "" || st.reason != "" || st.code != 0 {
		return fmt.Errorf("unexpected Status fields in query record")
	}
	return nil
}

// helper function to read a specific expected token
func readToken(d *jsontext.Decoder, expected jsontext.Kind) error {
	tok, err := d.ReadToken()
	if err != nil {
		return err
	}
	if tok.Kind() != expected {
		return fmt.Errorf("expected %v, got %v", expected, tok.Kind())
	}
	return nil
}

func readStringValue(d *jsontext.Decoder) (string, error) {
	val, err := d.ReadToken()
	if err != nil {
		return "", err
	}
	if val.Kind() != '"' {
		return "", fmt.Errorf("expected string")
	}
	return val.String(), nil
}

func readInt32Value(d *jsontext.Decoder) (int32, error) {
	val, err := d.ReadToken()
	if err != nil {
		return 0, err
	}
	if val.Kind() != '0' {
		return 0, fmt.Errorf("expected number (offset:%d)", d.InputOffset())
	}
	n, err := val.Int()
	if err != nil {
		return 0, err
	}
	if n < math.MinInt32 || n > math.MaxInt32 {
		return 0, fmt.Errorf("number out of range: %d", n)
	}
	return int32(n), nil
}
