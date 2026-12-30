package router

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"

	apidiscoveryv2 "k8s.io/api/apidiscovery/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// DiscoveredGroup is one group from a target's /apis document. discovery holds
// its resources when the target served the aggregated format, and is nil for
// the classic format, which lists only versions.
type DiscoveredGroup struct {
	Group     metav1.APIGroup
	Discovery *apidiscoveryv2.APIGroupDiscovery
}

// DiscoverGroups fetches a target's /apis discovery document. It asks
// for the aggregated format first: the standalone apiextensions apiserver lists
// CRD-backed groups only there, never in its plain /apis response. Servers
// without it fall back to the classic APIGroupList. Each group keeps its
// resources when the target served the aggregated format. The reserved
// discovery group is left out.
func DiscoverGroups(ctx context.Context, client *http.Client, baseURL string) ([]DiscoveredGroup, error) {
	groups, _, _, err := discoverGroupResourcesSince(ctx, client, baseURL, nil)
	return groups, err
}

// discoveryDigest fingerprints a discovery response: its content type and body.
type discoveryDigest [sha256.Size]byte

// discoverGroupResourcesSince is DiscoverGroups for a poller that has
// seen a response before. When the response is byte-for-byte the one prev
// fingerprints, it reports unchanged and returns no groups, without decoding
// them: a poll that finds nothing new is then one read and a hash.
func discoverGroupResourcesSince(ctx context.Context, client *http.Client, baseURL string, prev *discoveryDigest) (groups []DiscoveredGroup, digest *discoveryDigest, unchanged bool, err error) {
	// A trailing slash would produce "//apis", which servers route differently.
	// #nosec G704 -- baseURL is operator-controlled configuration: an aggregate target's url or st_discovery_url.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(baseURL, "/")+APIsPrefix, nil)
	if err != nil {
		return nil, nil, false, fmt.Errorf("router: building discovery request: %w", err)
	}
	req.Header.Set("Accept", aggregatedDiscoveryJSON+", application/json")
	// #nosec G704 -- req targets the operator-configured base URL above.
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, false, fmt.Errorf("router: discovery request to %s failed: %w", baseURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, false, fmt.Errorf("router: discovery request to %s returned status %d%s", baseURL, resp.StatusCode, rejectionDetail(resp))
	}

	data, err := readLimited(resp.Body, int64(maxDiscoveryDocBytes))
	if err != nil {
		return nil, nil, false, fmt.Errorf("router: reading discovery from %s: %w", baseURL, err)
	}
	h := sha256.New()
	_, _ = io.WriteString(h, resp.Header.Get("Content-Type"))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(data)
	var sum discoveryDigest
	h.Sum(sum[:0])
	if prev != nil && *prev == sum {
		return nil, &sum, true, nil
	}

	groups, err = decodeDiscoveryResponse(resp.Header.Get("Content-Type"), data, baseURL)
	// A target that is itself a router always lists the discovery group,
	// which this router serves itself; drop it quietly, since it is expected.
	groups = slices.DeleteFunc(groups, func(g DiscoveredGroup) bool { return g.Group.Name == discoveryGroup })
	if err != nil {
		return groups, nil, false, err
	}
	return groups, &sum, false, nil
}

// rejectionDetail describes why a target refused a poll with 401 or 403, so
// the log says more than a status code: the target's WWW-Authenticate and the
// start of its body. Neither carries the router's own credentials.
func rejectionDetail(resp *http.Response) string {
	if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
		return ""
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	return fmt.Sprintf(" (www-authenticate=%q, body=%q)", resp.Header.Get("WWW-Authenticate"), strings.TrimSpace(string(body)))
}

// decodeLimitedJSON decodes a JSON body of at most limit bytes into v. A
// polled source must not be able to make the router buffer without bound.
func decodeLimitedJSON(body io.Reader, limit int64, v any) error {
	data, err := readLimited(body, limit)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// readLimited reads a body of at most limit bytes.
func readLimited(body io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response is larger than %d bytes", limit)
	}
	return data, nil
}

// decodeDiscoveryResponse decodes an /apis response as aggregated discovery
// when the server actually served that format (its Content-Type carries the
// apidiscovery.k8s.io group), and as the classic APIGroupList otherwise -- a
// target may ignore the requested Accept header entirely and always answer
// with the classic format.
func decodeDiscoveryResponse(contentType string, data []byte, baseURL string) ([]DiscoveredGroup, error) {
	if strings.Contains(contentType, "apidiscovery.k8s.io") {
		var list apidiscoveryv2.APIGroupDiscoveryList
		if err := json.Unmarshal(data, &list); err != nil {
			return nil, fmt.Errorf("router: decoding APIGroupDiscoveryList from %s: %w", baseURL, err)
		}
		groups := apiGroupDiscoveryListToGroups(list)
		discovered := make([]DiscoveredGroup, len(groups))
		for i := range groups {
			discovered[i] = DiscoveredGroup{Group: groups[i], Discovery: &list.Items[i]}
		}
		return discovered, nil
	}

	var list metav1.APIGroupList
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("router: decoding APIGroupList from %s: %w", baseURL, err)
	}
	discovered := make([]DiscoveredGroup, len(list.Groups))
	for i, group := range list.Groups {
		discovered[i] = DiscoveredGroup{Group: group}
	}
	return discovered, nil
}

// apiGroupDiscoveryListToGroups converts the aggregated discovery document into
// the classic APIGroup shape the rest of this package already expects
// (MatchesAnyPattern, newDiscoveredAggregateBackend). Versions keep the priority order
// the upstream server returned them in; the first entry becomes
// PreferredVersion, matching that ordering convention.
func apiGroupDiscoveryListToGroups(list apidiscoveryv2.APIGroupDiscoveryList) []metav1.APIGroup {
	groups := make([]metav1.APIGroup, 0, len(list.Items))
	for _, item := range list.Items {
		group := metav1.APIGroup{Name: item.Name}
		for _, v := range item.Versions {
			group.Versions = append(group.Versions, metav1.GroupVersionForDiscovery{
				GroupVersion: item.Name + "/" + v.Version,
				Version:      v.Version,
			})
		}
		if len(group.Versions) > 0 {
			group.PreferredVersion = group.Versions[0]
		}
		groups = append(groups, group)
	}
	return groups
}

// aggregateBackend is a Backend for one group discovered on a configured
// aggregate target ([router.aggregate.<name>]). Its Load proxies to the
// target's own host.
type aggregateBackend struct {
	targetName string
	group      metav1.APIGroup
	discovery  *apidiscoveryv2.APIGroupDiscovery
	key        string
	proxy      *httputil.ReverseProxy
}

var (
	_ Backend           = (*aggregateBackend)(nil)
	_ DiscoveryProvider = (*aggregateBackend)(nil)
)

// newDiscoveredAggregateBackend keeps the group's resources from the poll, so
// /apis can be built without asking the target again. They are part
// of the key, so a resource change on the target republishes discovery.
func newDiscoveredAggregateBackend(targetName string, discovered DiscoveredGroup, base *url.URL, transport http.RoundTripper) (Backend, error) {
	key, err := aggregateBackendKey(targetName, discovered)
	if err != nil {
		return nil, err
	}
	return buildAggregateBackend(key, targetName, discovered, base, transport), nil
}

// aggregateBackendKey is the key of the backend for a discovered group.
func aggregateBackendKey(targetName string, discovered DiscoveredGroup) (string, error) {
	key, err := DiscoveredGroupKey(discovered)
	if err != nil {
		return "", fmt.Errorf("router: fingerprinting discovered group %q: %w", discovered.Group.Name, err)
	}
	return "aggregate:" + targetName + ":" + key, nil
}

// AggregateBackendOptions configure NewAggregateBackend.
type AggregateBackendOptions struct {
	// Name names the backend's source aggregate:<Name>, as an aggregate
	// source's name does.
	Name string
	// URL is the API server's absolute base URL.
	URL string
	// Group is the group the backend serves, with every version it serves and
	// its preferred one.
	Group metav1.APIGroup
	// ProxyTransport carries the proxied requests, with the caller's own
	// credentials unless it signs them. NewAggregateTransport builds its base.
	ProxyTransport http.RoundTripper
}

// NewAggregateBackend returns a backend that proxies opts.Group to opts.URL,
// for a group whose versions are known without asking the API server. Nothing
// polls it: the router reads the group's resources from the server only when
// a client asks for discovery, and caches them (discovery_cache.go).
func NewAggregateBackend(opts AggregateBackendOptions) (Backend, error) {
	base, err := parseAggregateURL(opts.Name, opts.URL)
	if err != nil {
		return nil, err
	}
	group := opts.Group
	if group.Name == "" || strings.Contains(group.Name, "/") {
		return nil, fmt.Errorf("router: %s: invalid group name %q", opts.Name, group.Name)
	}
	if len(group.Versions) == 0 {
		return nil, fmt.Errorf("router: %s: group %s lists no versions", opts.Name, group.Name)
	}
	if !slices.ContainsFunc(group.Versions, func(v metav1.GroupVersionForDiscovery) bool { return v == group.PreferredVersion }) {
		return nil, fmt.Errorf("router: %s: group %s: preferred version %q is not one of its versions", opts.Name, group.Name, group.PreferredVersion.Version)
	}
	discovered := DiscoveredGroup{Group: group}
	key, err := aggregateBackendKey(opts.Name, discovered)
	if err != nil {
		return nil, err
	}
	return buildAggregateBackend(key, opts.Name, discovered, base, opts.ProxyTransport), nil
}

func buildAggregateBackend(key, targetName string, discovered DiscoveredGroup, base *url.URL, transport http.RoundTripper) Backend {
	group := discovered.Group
	// Copy base, since every group on the target shares it, and drop any
	// trailing slash.
	target := *base
	target.Path = strings.TrimRight(target.Path, "/")

	return &aggregateBackend{
		targetName: targetName,
		group:      group,
		discovery:  discovered.Discovery,
		key:        key,
		proxy:      NewBackendProxy(&target, "", NewBackendTransport(transport), nil),
	}
}

func (b *aggregateBackend) Group() metav1.APIGroup { return b.group }
func (b *aggregateBackend) Key() string            { return b.key }
func (b *aggregateBackend) Source() string         { return aggregateSource(b.targetName) }
func (b *aggregateBackend) Discovery() (apidiscoveryv2.APIGroupDiscovery, bool) {
	if b.discovery == nil {
		return apidiscoveryv2.APIGroupDiscovery{}, false
	}
	return *b.discovery, true
}

// DiscoveredGroupKey fingerprints a discovered group and its resources, so a
// change to either is a new key.
func DiscoveredGroupKey(d DiscoveredGroup) (string, error) {
	body, err := json.Marshal(struct {
		Group     metav1.APIGroup
		Discovery *apidiscoveryv2.APIGroupDiscovery
	}{d.Group, d.Discovery})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])[:16], nil
}
func (b *aggregateBackend) Load(context.Context) (http.Handler, error) {
	return b.proxy, nil
}
