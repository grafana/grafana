// Package search also serves the search.grafana.app endpoints that are mounted
// under a resource, for example POST .../namespaces/{ns}/dashboards/search.
package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/open-feature/go-sdk/openfeature"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/endpoints/request"

	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/util/errhttp"
)

// maxRequestBody bounds the envelope we are willing to parse. Queries are small,
// so anything larger is a client bug or an attack.
const maxRequestBody = 1 << 20 // 1 MiB

// wildcardNamespace is what an identity scoped to every namespace carries. It is
// never a namespace that can be searched.
const wildcardNamespace = "*"

// kindRef identifies the kind a search endpoint is mounted under. Kind is
// carried separately because result rows only name the resource.
type kindRef struct {
	group    string
	version  string
	resource string
	kind     string

	// kinds answers what the kind field of a result should say, and is set only by
	// the global route. That route returns hits of several resource types,
	// so it cannot name one kind the way a per-kind route does, and a Kubernetes
	// kind cannot be derived from a group and resource without its manifest.
	kinds map[schema.GroupResource]string
	// reportedKinds are the kinds the search server named for one response, by
	// {group}/{resource}. They win over kinds.
	reportedKinds map[string]string
}

// spansResourceTypes reports whether results of this route carry their own
// resource type.
func (k kindRef) spansResourceTypes() bool {
	return k.kinds != nil
}

func (k kindRef) gvr() schema.GroupVersionResource {
	return schema.GroupVersionResource{Group: k.group, Version: k.version, Resource: k.resource}
}

// SearchClient allows callers to wrap search without implementing unrelated index operations.
type SearchClient interface {
	Search(context.Context, *resourcepb.ResourceSearchRequest, ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error)
}

// Handler serves the search envelope endpoints for one kind.
type Handler struct {
	client   SearchClient
	provider resource.SearchFieldsProvider
	tracer   trace.Tracer
	log      log.Logger
	// externalTypes, when set, lets global search show each external type as its
	// own group and resource.
	externalTypes ExternalTypeLister
}

func NewHandler(client SearchClient, provider resource.SearchFieldsProvider, tracer trace.Tracer) *Handler {
	return &Handler{
		client:   client,
		provider: provider,
		tracer:   tracer,
		log:      log.New("grafana-apiserver.search"),
	}
}

// WithExternalTypes makes global search show each external type as its own
// group and resource, using the types the lister returns.
func (h *Handler) WithExternalTypes(l ExternalTypeLister) *Handler {
	h.externalTypes = l
	return h
}

// SearchFor returns the POST handler for the search endpoint of one kind.
func (h *Handler) SearchFor(kind kindRef) http.HandlerFunc {
	return h.handle(kind, "search.v1.search", searchv0.KindSearchQuery,
		func(r *http.Request, namespace string) (*resourcepb.ResourceSearchRequest, field.ErrorList, error) {
			var q searchv0.SearchQuery
			if err := decodeBody(r, &q); err != nil {
				return nil, nil, err
			}
			allowFolderTree := openfeature.NewDefaultClient().Boolean(r.Context(), featuremgmt.FlagSearchPerResourceFolderTree, false, openfeature.TransactionContext(r.Context()))
			gvr := kind.gvr()
			req, ferrs := translateSearchQuery(&q, gvr, namespace, newFieldSet(gvr, h.provider, allowFolderTree))
			return req, ferrs, nil
		},
		h.searchOnce(func(req *resourcepb.ResourceSearchRequest, res *resourcepb.ResourceSearchResponse) (any, error) {
			return searchResults(res, kind, req.Limit)
		}),
	)
}

// GlobalSearchFor returns the POST handler for the search that spans resource
// types. There is one such endpoint; kinds is only how a result reports the
// Kubernetes kind of the object it found.
func (h *Handler) GlobalSearchFor(kinds map[schema.GroupResource]string) http.HandlerFunc {
	gvr := GlobalSearchGVR()
	kind := kindRef{group: gvr.Group, version: gvr.Version, resource: gvr.Resource, kinds: kinds}
	return h.handle(kind, "search.v1.global", searchv0.KindSearchQuery,
		func(r *http.Request, namespace string) (*resourcepb.ResourceSearchRequest, field.ErrorList, error) {
			var q searchv0.GlobalSearchQuery
			if err := decodeBody(r, &q); err != nil {
				return nil, nil, err
			}
			req, ferrs := TranslateGlobalSearchQuery(&q, namespace)
			return req, ferrs, nil
		},
		func(ctx context.Context, req *resourcepb.ResourceSearchRequest) (any, error) {
			types := h.loadExternalTypes(ctx, req.GetOptions().GetKey().GetNamespace())
			cursor, composite, err := parseExternalCursor(req.GetSearchAfter())
			if err != nil {
				return nil, apierrors.NewBadRequest("invalid continue token")
			}
			if types.empty() {
				if composite {
					// The types the token was made for are gone.
					return nil, apierrors.NewBadRequest("invalid continue token")
				}
				res, err := h.search(ctx, req)
				if err != nil {
					return nil, err
				}
				return globalSearchResults(req, res, kind)
			}

			native, links := splitByExternalType(req, types)
			switch {
			case composite:
				// Each query resumes from its own cursor.
				if native != nil {
					native.SearchAfter = cursor.Native
				}
				if links != nil {
					links.SearchAfter = cursor.Links
				}
			case native != nil && links != nil && len(req.GetSearchAfter()) > 0:
				// A cursor of one query cannot resume two.
				return nil, apierrors.NewBadRequest("invalid continue token")
			}
			composite = composite || (native != nil && links != nil)

			nativeQ, linksQ := externalQuery{req: native}, externalQuery{req: links}
			if native != nil {
				if nativeQ.res, err = h.search(ctx, native); err != nil {
					return nil, err
				}
			}
			if links != nil {
				var linksErr error
				if linksQ.res, linksErr = h.search(ctx, links); linksErr != nil {
					// Without the native query there is nothing else to show.
					if native == nil {
						return nil, linksErr
					}
					h.log.Warn("external resource search failed, returning the other results", "error", linksErr)
				}
			}
			return externalTypeResults(nativeQ, linksQ, kind, types, req.GetLimit(), composite, req.GetSearchAfter())
		},
	)
}

// loadExternalTypes returns the external types, or none when there is no
// lister, the group is not registered or listing fails. With none, global search
// behaves as it does without external resources.
func (h *Handler) loadExternalTypes(ctx context.Context, namespace string) *externalTypes {
	if h.externalTypes == nil {
		return nil
	}
	types, err := h.externalTypes.ExternalTypes(ctx, namespace)
	if err != nil {
		h.log.Warn("failed to list external resource types, searching without them", "error", err)
		return nil
	}
	return newExternalTypes(types)
}

func (h *Handler) search(ctx context.Context, req *resourcepb.ResourceSearchRequest) (*resourcepb.ResourceSearchResponse, error) {
	res, err := h.client.Search(ctx, req)
	if err := resource.StatusErrorFromGRPC(err); err != nil {
		return nil, err
	}
	return res, nil
}

// searchOnce is the run step of an endpoint that sends one request to the
// search server.
func (h *Handler) searchOnce(respond func(*resourcepb.ResourceSearchRequest, *resourcepb.ResourceSearchResponse) (any, error)) func(context.Context, *resourcepb.ResourceSearchRequest) (any, error) {
	return func(ctx context.Context, req *resourcepb.ResourceSearchRequest) (any, error) {
		res, err := h.search(ctx, req)
		if err != nil {
			return nil, err
		}
		return respond(req, res)
	}
}

// TrashFor returns the POST handler for the trash endpoint of one kind.
func (h *Handler) TrashFor(kind kindRef) http.HandlerFunc {
	return h.handle(kind, "search.v1.trash", searchv0.KindTrashQuery,
		func(r *http.Request, namespace string) (*resourcepb.ResourceSearchRequest, field.ErrorList, error) {
			var q searchv0.TrashQuery
			if err := decodeBody(r, &q); err != nil {
				return nil, nil, err
			}
			req, ferrs := TranslateTrashQuery(&q, kind.gvr(), namespace)
			return req, ferrs, nil
		},
		h.searchOnce(func(req *resourcepb.ResourceSearchRequest, res *resourcepb.ResourceSearchResponse) (any, error) {
			return trashResults(res, kind, req.Limit)
		}),
	)
}

// handle is the request flow the endpoints share. Only the body type and how
// the request is run and answered differ, which is what translate and run
// supply.
func (h *Handler) handle(
	kind kindRef,
	spanName string,
	queryKind string,
	translate func(*http.Request, string) (*resourcepb.ResourceSearchRequest, field.ErrorList, error),
	run func(context.Context, *resourcepb.ResourceSearchRequest) (any, error),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, span := h.tracer.Start(r.Context(), spanName, trace.WithAttributes(
			attribute.String("search.group", kind.group),
			attribute.String("search.version", kind.version),
			attribute.String("search.resource", kind.resource),
		))
		defer span.End()

		namespace, err := requestNamespace(r)
		if err != nil {
			errhttp.Write(ctx, err, w)
			return
		}

		req, ferrs, err := translate(r, namespace)
		if err != nil {
			errhttp.Write(ctx, err, w)
			return
		}
		if len(ferrs) > 0 {
			errhttp.Write(ctx, apierrors.NewInvalid(
				schema.GroupKind{Group: searchv0.GROUP, Kind: queryKind}, "", ferrs), w)
			return
		}

		out, err := run(ctx, req)
		if err != nil {
			errhttp.Write(ctx, err, w)
			return
		}
		writeJSON(w, out)
	}
}

// requestNamespace returns the namespace the request targets.
//
// It does not check whether the caller may reach that namespace. The apiserver
// authorization chain already decided that before dispatching here, and it
// knows cases a comparison here would miss, such as Grafana admins reaching
// another namespace. Repeating the decision here only risks contradicting it.
// Results are authorized per item against the caller regardless.
func requestNamespace(r *http.Request) (string, error) {
	namespace, ok := request.NamespaceFrom(r.Context())
	if !ok || namespace == "" {
		return "", apierrors.NewBadRequest("namespace is required")
	}
	// Searching every namespace at once is not supported. This is about what the
	// endpoint offers, not about who the caller is: a wildcard here would reach
	// the backend as a namespace literally named "*".
	if namespace == wildcardNamespace {
		return "", apierrors.NewBadRequest("searching across namespaces is not supported")
	}
	return namespace, nil
}

func decodeBody(r *http.Request, into any) error {
	body := http.MaxBytesReader(nil, r.Body, maxRequestBody)
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		if errors.Is(err, io.EOF) {
			return apierrors.NewBadRequest("request body is empty")
		}
		return apierrors.NewBadRequest(fmt.Sprintf("invalid request body: %s", err))
	}
	// Anything after the first value means the caller sent something other than
	// the single query we are about to act on.
	if err := dec.Decode(&json.RawMessage{}); !errors.Is(err, io.EOF) {
		return apierrors.NewBadRequest("request body must contain a single JSON object")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, obj any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(obj)
}

func metaForKind(kind string) metav1.TypeMeta {
	return metav1.TypeMeta{APIVersion: searchv0.APIVERSION, Kind: kind}
}
