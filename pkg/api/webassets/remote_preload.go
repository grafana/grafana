package webassets

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/grafana/grafana/pkg/setting"
)

const (
	remotePreloadFetchTimeout = 2 * time.Second
	remotePreloadMaxBodySize  = 2 * 1024 * 1024
	// A failed fetch is retried after remotePreloadRetryTTL so an unreachable remote does not
	// cost a request timeout on every page render.
	remotePreloadTTL      = 5 * time.Minute
	remotePreloadRetryTTL = 30 * time.Second
)

// remoteManifest is the part of a Module Federation mf-manifest.json used to build preload hints.
type remoteManifest struct {
	MetaData struct {
		RemoteEntry struct {
			Name string `json:"name"`
			Path string `json:"path"`
		} `json:"remoteEntry"`
	} `json:"metaData"`
	Exposes []struct {
		Path   string `json:"path"`
		Assets struct {
			JS struct {
				Sync []string `json:"sync"`
			} `json:"js"`
		} `json:"assets"`
	} `json:"exposes"`
}

// preloadedExposes are the exposes the host loads during startup. Only their sync files are
// preloaded. Async files are lazy pages and locale bundles that may never be needed.
var preloadedExposes = map[string]bool{"./init": true, "./locales": true}

// remotePreloadURLs resolves the files to preload from manifest bytes. Files resolve against the
// directory of manifestURL, because publicPath in the manifest may be "auto".
func remotePreloadURLs(manifestURL string, body []byte) ([]string, error) {
	base, err := url.Parse(manifestURL)
	if err != nil {
		return nil, err
	}
	base.RawQuery, base.Fragment = "", ""
	base.Path = strings.TrimSuffix(path.Dir(base.Path), "/") + "/"

	var m remoteManifest
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("invalid mf-manifest.json: %w", err)
	}

	entry := m.MetaData.RemoteEntry
	if entry.Name == "" {
		return nil, fmt.Errorf("mf-manifest.json has no remote entry")
	}
	files := []string{path.Join(entry.Path, entry.Name)}
	for _, e := range m.Exposes {
		if preloadedExposes[e.Path] {
			files = append(files, e.Assets.JS.Sync...)
		}
	}

	seen := make(map[string]bool, len(files))
	urls := make([]string, 0, len(files))
	for _, f := range files {
		ref, err := url.Parse(f)
		if err != nil {
			return nil, err
		}
		resolved := base.ResolveReference(ref)
		if resolved.Host != base.Host || (resolved.Scheme != "http" && resolved.Scheme != "https") {
			continue // never hint at a host other than the one the admin configured
		}
		s := resolved.String()
		if !seen[s] {
			seen[s] = true
			urls = append(urls, s)
		}
	}
	return urls, nil
}

type remotePreloader struct {
	manifestURL string
	client      *http.Client
	now         func() time.Time

	mu      sync.Mutex
	urls    []string
	expires time.Time
}

func (p *remotePreloader) get(ctx context.Context) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.now().Before(p.expires) {
		return p.urls
	}

	urls, err := p.fetch(ctx)
	if err != nil {
		// Warn only on the first failure after a success, so a down remote does not flood the log.
		if p.urls != nil || p.expires.IsZero() {
			logger.Warn("Could not read the Enterprise remote manifest, skipping modulepreload hints", "error", err)
		} else {
			logger.Debug("Could not read the Enterprise remote manifest", "error", err)
		}
		p.urls, p.expires = nil, p.now().Add(remotePreloadRetryTTL)
		return nil
	}
	p.urls, p.expires = urls, p.now().Add(remotePreloadTTL)
	return urls
}

func (p *remotePreloader) fetch(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, remotePreloadFetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.manifestURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status code %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, remotePreloadMaxBodySize+1))
	if err != nil {
		return nil, err
	}
	if len(body) > remotePreloadMaxBodySize {
		return nil, fmt.Errorf("manifest larger than %d bytes", remotePreloadMaxBodySize)
	}
	return remotePreloadURLs(p.manifestURL, body)
}

var (
	remotePreloaderMu sync.Mutex // guards remotePreloaderInstance
	// remotePreloaderInstance is rebuilt when the configured URL changes.
	remotePreloaderInstance *remotePreloader
)

// GetRemotePreloads returns the URLs of the Enterprise remote's startup files, or nil when
// frontend_federation.enterprise_remote_manifest_url is empty or its manifest is unreadable.
// It never fails the page render.
func GetRemotePreloads(ctx context.Context, cfg *setting.Cfg) []string {
	manifestURL := cfg.FrontendEnterpriseRemoteManifestURL
	if manifestURL == "" {
		return nil
	}

	remotePreloaderMu.Lock()
	if remotePreloaderInstance == nil || remotePreloaderInstance.manifestURL != manifestURL {
		remotePreloaderInstance = &remotePreloader{manifestURL: manifestURL, client: httpClient, now: time.Now}
	}
	p := remotePreloaderInstance
	remotePreloaderMu.Unlock()

	return p.get(ctx)
}
