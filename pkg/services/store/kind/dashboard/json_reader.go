package dashboard

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"iter"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// dashboardJSONReader keeps the first decoding error so tolerant field readers
// can skip unexpected types without hiding malformed JSON or reader failures.
type dashboardJSONReader struct {
	decoder     *jsontext.Decoder
	err         error
	stream      io.Reader
	readErr     error
	utf8Tail    [utf8.UTFMax]byte
	utf8TailLen int
}

var dashboardJSONDecoders = sync.Pool{
	New: func() any { return jsontext.NewDecoder(strings.NewReader("")) },
}

func newDashboardJSONReader(stream io.Reader) *dashboardJSONReader {
	decoder := dashboardJSONDecoders.Get().(*jsontext.Decoder)
	r := &dashboardJSONReader{decoder: decoder, stream: stream}
	// Existing dashboards may contain duplicate names; keep processing them in order.
	// Allow lone surrogate escapes as before; Read separately validates raw UTF-8.
	decoder.Reset(r, jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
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
	if !r.validUTF8(p[:n], err != nil) {
		if err == nil || errors.Is(err, io.EOF) {
			r.readErr = errors.New("invalid UTF-8 in dashboard JSON")
		}
		return 0, r.readErr
	}
	return n, err
}

// validUTF8 carries an incomplete rune across reads without buffering the document.
func (r *dashboardJSONReader) validUTF8(p []byte, atEOF bool) bool {
	if r.utf8TailLen > 0 {
		for len(p) > 0 && !utf8.FullRune(r.utf8Tail[:r.utf8TailLen]) {
			r.utf8Tail[r.utf8TailLen] = p[0]
			r.utf8TailLen++
			p = p[1:]
		}
		if !utf8.FullRune(r.utf8Tail[:r.utf8TailLen]) {
			return !atEOF
		}
		if !utf8.Valid(r.utf8Tail[:r.utf8TailLen]) {
			return false
		}
		r.utf8TailLen = 0
	}
	if utf8.Valid(p) {
		return true
	}
	start := len(p) - 1
	for start > 0 && !utf8.RuneStart(p[start]) {
		start--
	}
	if atEOF || utf8.FullRune(p[start:]) || !utf8.Valid(p[:start]) {
		return false
	}
	r.utf8TailLen = copy(r.utf8Tail[:], p[start:])
	return true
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

// int64 reads a number or a string holding a base-10 integer. It returns false
// when the value is valid JSON but not an int64 (fractions, exponents, overflow,
// non-numeric strings); the decoder state is unaffected, so reading can continue.
func (r *dashboardJSONReader) int64() (int64, bool) {
	token := r.token()
	if r.err != nil {
		return 0, false
	}
	var value int64
	var err error
	switch token.Kind() {
	case jsontext.KindNumber:
		value, err = token.Int()
	case jsontext.KindString:
		value, err = strconv.ParseInt(token.String(), 10, 64)
	default:
		return 0, false
	}
	return value, err == nil
}

func (r *dashboardJSONReader) unmarshal(value any) {
	if r.err == nil {
		// Match legacy case folding without treating underscores or dashes as aliases.
		r.err = json.UnmarshalDecode(r.decoder, value, json.MatchCaseInsensitiveNames(true), jsonv1.MatchCaseSensitiveDelimiter(true))
	}
}
