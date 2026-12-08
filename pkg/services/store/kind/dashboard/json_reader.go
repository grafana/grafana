package dashboard

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"iter"
	"strings"
	"sync"
)

// dashboardJSONReader keeps the first decoding error so tolerant field readers
// can skip unexpected types without hiding malformed JSON or reader failures.
type dashboardJSONReader struct {
	decoder *jsontext.Decoder
	err     error
	stream  io.Reader
	readErr error
}

var dashboardJSONDecoders = sync.Pool{
	New: func() any { return jsontext.NewDecoder(strings.NewReader("")) },
}

func newDashboardJSONReader(stream io.Reader) *dashboardJSONReader {
	decoder := dashboardJSONDecoders.Get().(*jsontext.Decoder)
	r := &dashboardJSONReader{decoder: decoder, stream: stream}
	// Existing dashboards may contain duplicate names; keep processing them in order.
	decoder.Reset(r, jsontext.AllowDuplicateNames(true))
	return r
}

func (r *dashboardJSONReader) Read(p []byte) (int, error) {
	// The decoder may retry after consuming bytes returned alongside an error.
	// Keep that error even if the underlying reader would subsequently return EOF.
	if r.readErr != nil {
		return 0, r.readErr
	}
	n, err := r.stream.Read(p)
	r.readErr = err
	return n, err
}

func (r *dashboardJSONReader) release() {
	// Avoid retaining large buffers or a caller's reader between requests.
	if r.decoder.InputOffset() <= 64<<10 && cap(r.decoder.UnreadBuffer()) <= 64<<10 {
		r.decoder.Reset(strings.NewReader(""))
		dashboardJSONDecoders.Put(r.decoder)
	}
}

func (r *dashboardJSONReader) kind() jsontext.Kind {
	if r.err != nil {
		return jsontext.KindInvalid
	}
	return r.decoder.PeekKind()
}

func (r *dashboardJSONReader) token() jsontext.Token {
	if r.err != nil {
		return jsontext.Token{}
	}
	token, err := r.decoder.ReadToken()
	r.err = err
	return token
}

func (r *dashboardJSONReader) delimiter(want jsontext.Kind) {
	token := r.token()
	if r.err == nil && token.Kind() != want {
		r.err = fmt.Errorf("expected %v, got %v", want, token.Kind())
	}
}

func (r *dashboardJSONReader) object() iter.Seq[string] {
	return func(yield func(string) bool) {
		r.delimiter(jsontext.KindBeginObject)
		for r.err == nil && r.kind() != jsontext.KindEndObject {
			name := r.token()
			if r.err != nil || !yield(name.String()) {
				return
			}
		}
		r.delimiter(jsontext.KindEndObject)
	}
}

func (r *dashboardJSONReader) array() iter.Seq[int] {
	return func(yield func(int) bool) {
		r.delimiter(jsontext.KindBeginArray)
		for index := 0; r.err == nil && r.kind() != jsontext.KindEndArray; index++ {
			if !yield(index) {
				return
			}
		}
		r.delimiter(jsontext.KindEndArray)
	}
}

func (r *dashboardJSONReader) skip() {
	if r.err == nil {
		r.err = r.decoder.SkipValue()
	}
}

func (r *dashboardJSONReader) string() string {
	token := r.token()
	if r.err != nil {
		return ""
	}
	return token.String()
}

func (r *dashboardJSONReader) boolean() bool {
	return r.token().Kind() == jsontext.KindTrue
}

func (r *dashboardJSONReader) int64() int64 {
	token := r.token()
	if r.err != nil {
		return 0
	}
	value, err := token.Int()
	r.err = err
	return value
}

func (r *dashboardJSONReader) unmarshal(value any) {
	if r.err == nil {
		// Match legacy case folding without treating underscores or dashes as aliases.
		r.err = json.UnmarshalDecode(r.decoder, value, json.MatchCaseInsensitiveNames(true), jsonv1.MatchCaseSensitiveDelimiter(true))
	}
}
