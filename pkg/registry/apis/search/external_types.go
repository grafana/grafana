package search

import (
	"context"
	"fmt"
	"regexp"
	"sync"
	"time"

	authlib "github.com/grafana/authlib/types"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

// External resources are links to objects an app keeps in its own backend. They
// are served by a plugin, so their group is registered only when it is installed.
const (
	externalResourceGroup         = "externalresource.ext.grafana.app"
	externalResourceVersion       = "v1alpha1"
	externalResourceResource      = "externalresources"
	externalResourceTypesResource = "externalresourcetypes"
	// externalTypeField is the per-resource search field holding a link's type.
	externalTypeField = "externalType"
)

// externalResourceGroupResource is how a link appears in the global index, which
// the global search never shows: each type is shown as its own group instead.
var externalResourceGroupResource = externalResourceGroup + "/" + externalResourceResource

// ExternalType is one kind of external object, presented in global search as
// the group and resource it names.
type ExternalType struct {
	// Name is the type, as each of its links names it in externalType.
	Name           string
	SearchGroup    string
	SearchResource string
}

func (t ExternalType) groupResource() string {
	return t.SearchGroup + "/" + t.SearchResource
}

// ExternalTypeLister lists the external types. No types, including when the
// group is not registered, means global search behaves as if links did not
// exist as their own types.
type ExternalTypeLister interface {
	ExternalTypes(ctx context.Context, namespace string) ([]ExternalType, error)
}

// externalTypes is the type mapping for one request.
type externalTypes struct {
	byName          map[string]ExternalType
	byGroupResource map[string][]ExternalType
}

func newExternalTypes(types []ExternalType) *externalTypes {
	out := &externalTypes{byName: map[string]ExternalType{}, byGroupResource: map[string][]ExternalType{}}
	for _, t := range types {
		if t.Name == "" || t.SearchGroup == "" || t.SearchResource == "" {
			continue
		}
		if _, dup := out.byName[t.Name]; dup {
			continue
		}
		out.byName[t.Name] = t
		out.byGroupResource[t.groupResource()] = append(out.byGroupResource[t.groupResource()], t)
	}
	return out
}

func (e *externalTypes) empty() bool {
	return e == nil || len(e.byName) == 0
}

// matching returns the names of the types whose group and resource, written
// {group}/{resource}, match the pattern as a whole.
func (e *externalTypes) matching(pattern string) map[string]bool {
	out := map[string]bool{}
	re, err := regexp.Compile("^(?:" + pattern + ")$")
	if err != nil {
		// The native query rejects a pattern that does not compile.
		return out
	}
	for name, t := range e.byName {
		if re.MatchString(t.groupResource()) {
			out[name] = true
		}
	}
	return out
}

// externalTypesTTL bounds how long a type added or removed by the plugin takes
// to show in global search.
const externalTypesTTL = 30 * time.Second

// cachedExternalTypes answers from the last listing for a short while. Types are
// cluster-scoped, so one listing serves every namespace.
//
// One listing runs at a time, detached from the caller that started it so that
// a caller giving up does not fail the others. While it runs, callers get the
// previous listing when it is recent, and otherwise wait for it, until their
// own context ends.
type cachedExternalTypes struct {
	next ExternalTypeLister
	ttl  time.Duration
	now  func() time.Time

	mu        sync.Mutex
	fetched   bool
	types     []ExternalType
	expiresAt time.Time
	inflight  *typesListing
}

type typesListing struct {
	done  chan struct{}
	types []ExternalType
	err   error
}

// externalTypesListTimeout bounds one listing, which no caller's context does.
const externalTypesListTimeout = 5 * time.Second

func newCachedExternalTypes(next ExternalTypeLister, ttl time.Duration) *cachedExternalTypes {
	return &cachedExternalTypes{next: next, ttl: ttl, now: time.Now}
}

func (c *cachedExternalTypes) ExternalTypes(ctx context.Context, namespace string) ([]ExternalType, error) {
	c.mu.Lock()
	if c.now().Before(c.expiresAt) {
		defer c.mu.Unlock()
		return c.types, nil
	}
	l := c.inflight
	if l == nil {
		l = &typesListing{done: make(chan struct{})}
		c.inflight = l
		go c.list(context.WithoutCancel(ctx), namespace, l)
	}
	// A listing too old to trust is waited for instead.
	if c.fetched && c.now().Before(c.expiresAt.Add(c.ttl)) {
		defer c.mu.Unlock()
		return c.types, nil
	}
	c.mu.Unlock()

	select {
	case <-l.done:
		return l.types, l.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *cachedExternalTypes) list(ctx context.Context, namespace string, l *typesListing) {
	ctx, cancel := context.WithTimeout(ctx, externalTypesListTimeout)
	defer cancel()
	types, err := c.next.ExternalTypes(ctx, namespace)

	// A failure is cached too, as no types, so a broken plugin does not add a
	// failing call to every search.
	c.mu.Lock()
	c.fetched, c.types, c.expiresAt, c.inflight = true, types, c.now().Add(c.ttl), nil
	c.mu.Unlock()

	l.types, l.err = types, err
	close(l.done)
}

// kubernetesExternalTypes lists the ExternalResourceType objects through the
// apiserver.
type kubernetesExternalTypes struct {
	restConfig func(context.Context) (*rest.Config, error)

	mu  sync.Mutex
	dyn dynamic.Interface
}

// NewExternalTypeLister returns a lister that reads the ExternalResourceType
// objects through the apiserver, as the service, and caches them briefly.
func NewExternalTypeLister(restConfig func(context.Context) (*rest.Config, error)) ExternalTypeLister {
	return newCachedExternalTypes(&kubernetesExternalTypes{restConfig: restConfig}, externalTypesTTL)
}

func (k *kubernetesExternalTypes) ExternalTypes(ctx context.Context, namespace string) ([]ExternalType, error) {
	dyn, err := k.client(ctx)
	if err != nil {
		return nil, err
	}
	nsInfo, err := authlib.ParseNamespace(namespace)
	if err != nil {
		return nil, fmt.Errorf("parse namespace %q: %w", namespace, err)
	}
	// Types are readable by every user, so reading them as the service shows
	// nothing a caller could not read, and lets one listing serve every caller.
	svcCtx := identity.WithServiceIdentityContext(context.WithoutCancel(ctx), nsInfo.OrgID)
	svcCtx, cancel := context.WithTimeout(svcCtx, externalTypesListTimeout)
	defer cancel()
	gvr := schema.GroupVersionResource{Group: externalResourceGroup, Version: externalResourceVersion, Resource: externalResourceTypesResource}
	list, err := dyn.Resource(gvr).List(svcCtx, metav1.ListOptions{})
	if err != nil {
		// The plugin is not installed.
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]ExternalType, 0, len(list.Items))
	for _, item := range list.Items {
		group, _, _ := unstructured.NestedString(item.Object, "spec", "searchGroup")
		resourceName, _, _ := unstructured.NestedString(item.Object, "spec", "searchResource")
		out = append(out, ExternalType{Name: item.GetName(), SearchGroup: group, SearchResource: resourceName})
	}
	return out, nil
}

func (k *kubernetesExternalTypes) client(ctx context.Context) (dynamic.Interface, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.dyn != nil {
		return k.dyn, nil
	}
	cfg, err := k.restConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("get rest config: %w", err)
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("create external resource type client: %w", err)
	}
	k.dyn = dyn
	return dyn, nil
}
