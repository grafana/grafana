// Package upstream calls an /apis upstream for the legacy API handlers, and
// writes their legacy responses.
package upstream

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
)

// maxResponse bounds the upstream responses read before answering.
const maxResponse = 16 * 1024 * 1024

// ErrResponseTooLarge is returned for an upstream response over the limit.
var ErrResponseTooLarge = errors.New("API response too large")

// Response is an upstream response, read in full.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// OK reports whether the upstream answered with a 2xx status.
func (r *Response) OK() bool {
	return r.Status >= 200 && r.Status < 300
}

// Message is the message of a Kubernetes status response, or the status text
// when the response has none.
func (r *Response) Message() string {
	var status struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(r.Body, &status) == nil && status.Message != "" {
		return status.Message
	}
	return http.StatusText(r.Status)
}

// Do sends api a request for path, as the caller of the legacy request r: with
// r's context and headers. A non-nil body is sent as JSON.
func Do(api http.Handler, r *http.Request, method, path string, query url.Values, body []byte) (*Response, error) {
	req := r.Clone(r.Context())
	u := *r.URL
	u.Path = path
	u.RawPath = ""
	u.RawQuery = query.Encode()
	u.ForceQuery = false
	req.URL = &u
	req.RequestURI = u.RequestURI()
	req.Method = method
	req.Header.Del("Content-Length")
	req.Header.Del("Content-Type")
	// The body is decoded here, so it must not come back compressed.
	req.Header.Del("Accept-Encoding")
	req.Header.Set("Accept", "application/json")
	req.Body = http.NoBody
	req.ContentLength = 0
	req.GetBody = nil
	if body != nil {
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.ContentLength = int64(len(body))
		req.Header.Set("Content-Type", "application/json")
	}

	rsp := &buffer{header: http.Header{}}
	api.ServeHTTP(rsp, req)
	if rsp.err != nil {
		return nil, rsp.err
	}
	if rsp.status == 0 {
		return nil, errors.New("API handler returned without a response")
	}
	return &Response{Status: rsp.status, Header: rsp.header, Body: rsp.body.Bytes()}, nil
}

type buffer struct {
	header http.Header
	status int
	body   bytes.Buffer
	err    error
}

func (b *buffer) Header() http.Header { return b.header }

func (b *buffer) WriteHeader(status int) {
	if b.status == 0 {
		b.status = status
	}
}

func (b *buffer) Write(p []byte) (int, error) {
	b.WriteHeader(http.StatusOK)
	if b.body.Len()+len(p) > maxResponse {
		b.err = ErrResponseTooLarge
		return 0, b.err
	}
	return b.body.Write(p)
}

// Flush lets API handlers that flush their response write to this one.
func (b *buffer) Flush() {}

// WriteError writes the legacy error body, {"message": ...}.
func WriteError(w http.ResponseWriter, status int, message string) {
	WriteJSON(w, status, map[string]string{"message": message})
}

// WriteUpstreamError writes an upstream error response in the legacy shape,
// with its status code.
func WriteUpstreamError(w http.ResponseWriter, rsp *Response) {
	WriteError(w, rsp.Status, rsp.Message())
}

// WriteJSON writes v as a JSON response.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
