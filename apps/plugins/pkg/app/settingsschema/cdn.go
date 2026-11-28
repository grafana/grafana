package settingsschema

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
	"golang.org/x/sync/singleflight"

	schemafile "github.com/grafana/grafana/pkg/services/pluginsintegration/settingsschema"
)

const (
	defaultCDNTimeout = 10 * time.Second
	// maxCDNSchemaSize matches the limit on a schema file read from disk.
	maxCDNSchemaSize = 1 << 20
	// maxCDNCacheEntries bounds the cache; a full cache is dropped as a whole,
	// which only costs one fetch per plugin version afterwards.
	maxCDNCacheEntries = 1000
	// cdnFailureTTL keeps a failed fetch for a while, so an outage or an
	// instance without egress does not refetch every plugin on every list.
	cdnFailureTTL = time.Minute
)

// CDNProvider reads the schema of plugins served from a CDN, at
// <baseURL>/schema/v0alpha1.json. A published plugin version never changes,
// so results are cached by id, version and the URL fetched: a schema, "no
// schema", or a schema that does not parse. The URL is part of the key because
// tenants sharing the provider may serve the same version from different
// places. A failed fetch is cached for cdnFailureTTL only.
type CDNProvider struct {
	client *http.Client
	group  singleflight.Group

	mu    sync.RWMutex
	cache map[string]cdnEntry
}

type cdnEntry struct {
	settings *pluginschema.Settings // nil: the version ships no schema
	err      error
	expires  time.Time // zero: kept until evicted
}

func (e cdnEntry) live(now time.Time) bool {
	return e.expires.IsZero() || now.Before(e.expires)
}

// NewCDNProvider uses client, or one with a default timeout when nil. The
// client is copied so that redirects are never followed: the schema must come
// from the plugin's own base URL, not wherever that URL points to.
func NewCDNProvider(client *http.Client) *CDNProvider {
	c := http.Client{Timeout: defaultCDNTimeout}
	if client != nil {
		c = *client
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &CDNProvider{client: &c, cache: map[string]cdnEntry{}}
}

func (p *CDNProvider) Name() string {
	return "cdn"
}

func (p *CDNProvider) GetSettingsSchema(ctx context.Context, ref PluginRef) (*pluginschema.Settings, error) {
	schemaURL, ok := cdnSchemaURL(ref.BaseURL)
	if !ok || ref.Version == "" {
		return nil, ErrNotFound
	}
	key := ref.ID + "@" + ref.Version + "@" + schemaURL

	entry, ok := p.cached(key)
	if !ok {
		// Concurrent callers share one fetch. It is detached from the caller
		// that started it, so that caller leaving does not fail the others.
		ch := p.group.DoChan(key, func() (any, error) {
			// A flight that just ended may have filled the cache.
			if e, ok := p.cached(key); ok {
				return e, nil
			}
			fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), defaultCDNTimeout)
			defer cancel()
			return p.load(fetchCtx, key, schemaURL), nil
		})
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case res := <-ch:
			entry = res.Val.(cdnEntry)
		}
	}
	if entry.err != nil {
		return nil, entry.err
	}
	if entry.settings == nil {
		return nil, ErrNotFound
	}
	return entry.settings, nil
}

func (p *CDNProvider) cached(key string) (cdnEntry, bool) {
	p.mu.RLock()
	e, ok := p.cache[key]
	p.mu.RUnlock()
	return e, ok && e.live(time.Now())
}

// load fetches and parses the schema and caches the outcome.
func (p *CDNProvider) load(ctx context.Context, key, schemaURL string) cdnEntry {
	var e cdnEntry
	raw, err := p.fetch(ctx, schemaURL)
	switch {
	case err != nil:
		e = cdnEntry{err: err, expires: time.Now().Add(cdnFailureTTL)}
	case raw != nil:
		e.settings, e.err = schemafile.Parse(raw)
	}
	p.mu.Lock()
	if len(p.cache) >= maxCDNCacheEntries {
		p.cache = map[string]cdnEntry{}
	}
	p.cache[key] = e
	p.mu.Unlock()
	return e
}

// fetch returns the schema file, or nil without an error when the plugin
// version has none.
func (p *CDNProvider) fetch(ctx context.Context, schemaURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, schemaURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching settings schema: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	// Object stores answer 403 for a missing object when listing is not allowed.
	case http.StatusNotFound, http.StatusForbidden:
		return nil, nil
	default:
		return nil, fmt.Errorf("fetching settings schema: unexpected status %d", resp.StatusCode)
	}
	if mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		return nil, fmt.Errorf("fetching settings schema: unexpected content type %q", resp.Header.Get("Content-Type"))
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxCDNSchemaSize+1))
	if err != nil {
		return nil, fmt.Errorf("reading settings schema: %w", err)
	}
	if len(raw) > maxCDNSchemaSize {
		return nil, fmt.Errorf("settings schema is larger than %d bytes", maxCDNSchemaSize)
	}
	return raw, nil
}

// cdnSchemaURL builds the schema URL for an absolute http(s) base URL. Local
// plugins have a relative base URL and are read from disk instead.
func cdnSchemaURL(baseURL string) (string, bool) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", false
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/" + schemafile.FileName
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), true
}
