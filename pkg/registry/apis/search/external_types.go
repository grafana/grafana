package search

import (
	"context"
	"fmt"
	"slices"
	"strings"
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
	// Name is the type, which prefixes the name of each of its links.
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
	// names is sorted longest first, so a link name matches its most specific type.
	names []string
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
		out.names = append(out.names, t.Name)
	}
	slices.SortFunc(out.names, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	return out
}

func (e *externalTypes) empty() bool {
	return e == nil || len(e.byName) == 0
}

// forLink returns the type of a link from its name, which is <type>-<externalId>.
func (e *externalTypes) forLink(name string) (ExternalType, bool) {
	for _, n := range e.names {
		if strings.HasPrefix(name, n+"-") {
			return e.byName[n], true
		}
	}
	return ExternalType{}, false
}

// externalTypesTTL bounds how long a type added or removed by the plugin takes
// to show in global search.
const externalTypesTTL = 30 * time.Second

// cachedExternalTypes answers from the last listing for a short while. Types are
// cluster-scoped, so one listing serves every namespace.
type cachedExternalTypes struct {
	next ExternalTypeLister
	ttl  time.Duration
	now  func() time.Time

	mu        sync.Mutex
	types     []ExternalType
	expiresAt time.Time
}

func newCachedExternalTypes(next ExternalTypeLister, ttl time.Duration) *cachedExternalTypes {
	return &cachedExternalTypes{next: next, ttl: ttl, now: time.Now}
}

func (c *cachedExternalTypes) ExternalTypes(ctx context.Context, namespace string) ([]ExternalType, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.now().Before(c.expiresAt) {
		return c.types, nil
	}
	types, err := c.next.ExternalTypes(ctx, namespace)
	// A failure is cached too, as no types, so a broken plugin does not add a
	// failing call to every search.
	c.types, c.expiresAt = types, c.now().Add(c.ttl)
	return types, err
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
	svcCtx, cancel := context.WithTimeout(svcCtx, 5*time.Second)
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
