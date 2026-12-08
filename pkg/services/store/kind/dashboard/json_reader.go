package dashboard

import (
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
}

var dashboardJSONDecoders = sync.Pool{
	New: func() any { return jsontext.NewDecoder(strings.NewReader("")) },
}

func newDashboardJSONReader(stream io.Reader) *dashboardJSONReader {
	decoder := dashboardJSONDecoders.Get().(*jsontext.Decoder)
	// Existing dashboards may contain duplicate names; keep processing them in order.
	decoder.Reset(stream, jsontext.AllowDuplicateNames(true))
	return &dashboardJSONReader{decoder: decoder}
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
		return 0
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
		r.delimiter('{')
		for r.err == nil && r.kind() != '}' {
			name := r.token()
			if r.err != nil || !yield(name.String()) {
				return
			}
		}
		r.delimiter('}')
	}
}

func (r *dashboardJSONReader) array() iter.Seq[int] {
	return func(yield func(int) bool) {
		r.delimiter('[')
		for index := 0; r.err == nil && r.kind() != ']'; index++ {
			if !yield(index) {
				return
			}
		}
		r.delimiter(']')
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
	return r.token().Kind() == 't'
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
		// Datasource references historically accepted case-insensitive struct fields.
		r.err = json.UnmarshalDecode(r.decoder, value, json.MatchCaseInsensitiveNames(true))
	}
}
