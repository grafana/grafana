package swagger

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	podsPathPrefix = "/pods/"
	podsPath       = "/pods"

	// podListTTL is how long a DNS answer is reused, so a page of requests for
	// one pod does not resolve on every one.
	podListTTL = 5 * time.Second

	routerStatusPath = "/apis/discovery/v1alpha2/status"
	podStatusTimeout = 5 * time.Second
	maxStatusBytes   = 10 << 20
)

type hostResolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// podSet is the router pods behind a headless Service, as the IPs its DNS name
// resolves to. A pod is only ever reached at an address this lists, so a
// request can't name another host.
type podSet struct {
	resolver hostResolver
	host     string

	mu  sync.Mutex
	at  time.Time
	ips []string
}

// list returns the pod IPs, sorted. It resolves at most once per podListTTL, and
// keeps the last answer when a lookup fails.
func (s *podSet) list(ctx context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.at.IsZero() && time.Since(s.at) < podListTTL {
		return s.ips, nil
	}
	addrs, err := s.resolver.LookupHost(ctx, s.host)
	if err != nil {
		return s.ips, err
	}
	seen := map[string]bool{}
	ips := make([]string, 0, len(addrs))
	for _, a := range addrs {
		ip, err := netip.ParseAddr(a)
		if err != nil || seen[ip.String()] {
			continue
		}
		seen[ip.String()] = true
		ips = append(ips, ip.String())
	}
	sort.Strings(ips)
	s.ips, s.at = ips, time.Now()
	return ips, nil
}

func (s *podSet) has(ctx context.Context, ip string) bool {
	ips, _ := s.list(ctx)
	return slices.Contains(ips, ip)
}

type podTargetKey struct{}

func podTargetFrom(ctx context.Context) *url.URL {
	u, _ := ctx.Value(podTargetKey{}).(*url.URL)
	return u
}

// podURL is where a pod's router listens: the router_url's scheme and port, at
// the pod's address.
func (p *routerProxy) podURL(ip string) *url.URL {
	port := p.podPort
	if port == "" {
		port = "80"
		if p.podScheme == "https" {
			port = "443"
		}
	}
	return &url.URL{Scheme: p.podScheme, Host: net.JoinHostPort(ip, port)}
}

// withPods serves /pods/<ip>/... as the swagger server's own routes, reading
// from that pod's router: the prefix is stripped, and the pod is carried in
// the request context for the proxy. The page's URLs are all relative, so it
// works unchanged under the prefix. It is a no-op without router_pods_dns.
func (p *routerProxy) withPods(next http.Handler) http.Handler {
	if p == nil || p.pods == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, podsPathPrefix) {
			next.ServeHTTP(w, r)
			return
		}
		// RawPath is set when the path has escapes, which none of these do.
		if r.URL.RawPath != "" {
			http.NotFound(w, r)
			return
		}
		ip, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, podsPathPrefix), "/")
		if rest == "" || !p.pods.has(r.Context(), ip) {
			http.NotFound(w, r)
			return
		}
		r2 := r.Clone(context.WithValue(r.Context(), podTargetKey{}, p.podURL(ip)))
		r2.URL.Path = "/" + rest
		r2.RequestURI = ""
		next.ServeHTTP(w, r2)
	})
}

// podState is what one pod reported, for the pod page.
type podState struct {
	IP     string
	Err    string
	Ready  bool
	Groups map[string]string
}

type statusDoc struct {
	Ready  bool `json:"ready"`
	Groups []struct {
		Group  string `json:"group"`
		Source string `json:"source"`
		Key    string `json:"key"`
	} `json:"groups"`
}

func (p *routerProxy) fetchPod(ctx context.Context, ip string) podState {
	st := podState{IP: ip}
	ctx, cancel := context.WithTimeout(ctx, podStatusTimeout)
	defer cancel()

	u := p.podURL(ip)
	u.Path = routerStatusPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		st.Err = "bad request"
		return st
	}
	rsp, err := p.podClient.Do(req)
	if err != nil {
		p.log.Warn("router pod status failed", "pod", ip, "error", err)
		st.Err = "unreachable"
		return st
	}
	defer func() { _ = rsp.Body.Close() }()
	if rsp.StatusCode != http.StatusOK {
		st.Err = fmt.Sprintf("status %d", rsp.StatusCode)
		return st
	}
	var doc statusDoc
	if err := json.NewDecoder(io.LimitReader(rsp.Body, maxStatusBytes)).Decode(&doc); err != nil {
		st.Err = "unreadable status"
		return st
	}
	st.Ready = doc.Ready
	st.Groups = make(map[string]string, len(doc.Groups))
	for _, g := range doc.Groups {
		st.Groups[g.Group] = g.Source + " " + g.Key
	}
	return st
}

// divergedGroups lists the groups that the pods that answered don't all serve
// from the same source and key, sorted.
func divergedGroups(pods []podState) []string {
	var answered []podState
	names := map[string]bool{}
	for _, st := range pods {
		if st.Err != "" {
			continue
		}
		answered = append(answered, st)
		for g := range st.Groups {
			names[g] = true
		}
	}
	var out []string
	for g := range names {
		first, ok := answered[0].Groups[g]
		for _, st := range answered[1:] {
			if v, has := st.Groups[g]; has != ok || v != first {
				out = append(out, g)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

var podsPage = template.Must(template.New("pods").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Router pods</title></head>
<body>
<h1>Router pods</h1>
{{if .Err}}<p>Could not list the pods: {{.Err}}</p>{{end}}
<table>
<tr><th>Pod</th><th>Ready</th><th>Groups</th><th>Status</th></tr>
{{range .Pods}}<tr>
<td><a href="/pods/{{.IP}}/swagger?router=status">{{.IP}}</a></td>
<td>{{if .Err}}{{.Err}}{{else}}{{.Ready}}{{end}}</td>
<td>{{len .Groups}}</td>
<td><a href="/pods/{{.IP}}/swagger?router=manifests">manifests</a></td>
</tr>{{end}}
</table>
<h2>Groups that differ between pods</h2>
{{if .Diverged}}<ul>{{range .Diverged}}<li>{{.}}</li>{{end}}</ul>
{{else}}<p>None.</p>{{end}}
</body></html>
`))

// servePods lists the router pods with their readiness, and the groups that
// differ between them, which is what a pod that has drifted from the others
// looks like.
func (p *routerProxy) servePods(w http.ResponseWriter, r *http.Request) {
	data := struct {
		Err      string
		Pods     []podState
		Diverged []string
	}{}
	ips, err := p.pods.list(r.Context())
	if err != nil {
		p.log.Warn("router pods lookup failed", "error", err)
		data.Err = "DNS lookup failed"
	}

	data.Pods = make([]podState, len(ips))
	var wg sync.WaitGroup
	for i, ip := range ips {
		wg.Add(1)
		go func() {
			defer wg.Done()
			data.Pods[i] = p.fetchPod(r.Context(), ip)
		}()
	}
	wg.Wait()
	if len(data.Pods) > 0 {
		data.Diverged = divergedGroups(data.Pods)
	}

	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := podsPage.Execute(w, data); err != nil {
		p.log.Error("failed to render the router pods page", "error", err)
	}
}
