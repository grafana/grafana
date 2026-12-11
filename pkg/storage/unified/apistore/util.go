// SPDX-License-Identifier: AGPL-3.0-only
// Provenance-includes-location: https://github.com/kubernetes-sigs/apiserver-runtime/blob/main/pkg/experimental/storage/filepath/jsonfile_rest.go
// Provenance-includes-license: Apache-2.0
// Provenance-includes-copyright: The Kubernetes Authors.

package apistore

import (
	"fmt"
	"strconv"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apiserver/pkg/storage"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// toListRequest builds the storage request for a list or watch. With
// fieldsAfterDecode, only the metadata field selectors are sent; the returned
// predicate still holds them all, and is applied to every decoded object.
func toListRequest(k *resourcepb.ResourceKey, opts storage.ListOptions, fieldsAfterDecode bool) (*resourcepb.ListRequest, storage.SelectionPredicate, error) {
	predicate := opts.Predicate
	req := &resourcepb.ListRequest{
		Limit: opts.Predicate.Limit,
		Options: &resourcepb.ListOptions{
			Key: k,
		},
		NextPageToken: predicate.Continue,
	}

	if opts.ResourceVersion != "" {
		rv, err := strconv.ParseInt(opts.ResourceVersion, 10, 64)
		if err != nil {
			return nil, predicate, apierrors.NewBadRequest(fmt.Sprintf("invalid resource version: %s", opts.ResourceVersion))
		}
		req.ResourceVersion = rv
	}

	switch opts.ResourceVersionMatch {
	case "":
		req.VersionMatchV2 = resourcepb.ResourceVersionMatchV2_Unset
	case metav1.ResourceVersionMatchNotOlderThan:
		req.VersionMatchV2 = resourcepb.ResourceVersionMatchV2_NotOlderThan
	case metav1.ResourceVersionMatchExact:
		req.VersionMatchV2 = resourcepb.ResourceVersionMatchV2_Exact
	default:
		return nil, predicate, apierrors.NewBadRequest(
			fmt.Sprintf("unsupported version match: %v", opts.ResourceVersionMatch),
		)
	}

	if opts.Predicate.Label != nil && !opts.Predicate.Label.Empty() {
		requirements, selectable := opts.Predicate.Label.Requirements()
		if !selectable {
			return nil, predicate, nil // not selectable
		}

		for _, r := range requirements {
			v := r.Key()

			// Parse the history/trash request from labels
			if v == utils.LabelKeyGetHistory || v == utils.LabelKeyGetTrash {
				if len(requirements) != 1 {
					return nil, predicate, apierrors.NewBadRequest("single label supported with: " + v)
				}
				if r.Operator() != selection.Equals {
					return nil, predicate, apierrors.NewBadRequest("only = operator supported with: " + v)
				}

				vals := r.Values().List()
				if len(vals) != 1 {
					return nil, predicate, apierrors.NewBadRequest("expecting single value for: " + v)
				}

				switch v {
				case utils.LabelKeyGetTrash:
					trashPredicate, err := trashListPredicate(vals[0], predicate.Field)
					if err != nil {
						return nil, predicate, err
					}
					req.Source = resourcepb.ListRequest_TRASH
					return req, trashPredicate, nil
				case utils.LabelKeyGetHistory:
					req.Source = resourcepb.ListRequest_HISTORY
					if opts.Predicate.Field == nil || opts.Predicate.Field.Empty() {
						return nil, predicate, apierrors.NewBadRequest("metadata.name field selector required for history requests")
					}

					fieldRequirements := opts.Predicate.Field.Requirements()
					if len(fieldRequirements) != 1 {
						return nil, predicate, apierrors.NewBadRequest("only one field selector supported for history requests")
					}

					fieldReq := fieldRequirements[0]
					if fieldReq.Field != "metadata.name" {
						return nil, predicate, apierrors.NewBadRequest("metadata.name field selector required for history requests")
					}

					req.Options.Key.Name = fieldReq.Value
				}

				req.Options.Labels = nil
				req.Options.Fields = nil
				return req, storage.Everything, nil
			}

			req.Options.Labels = append(req.Options.Labels, &resourcepb.Requirement{
				Key:      v,
				Operator: string(r.Operator()),
				Values:   r.Values().List(),
			})
		}
	}

	if opts.Predicate.Field != nil && !opts.Predicate.Field.Empty() {
		req.Options.Fields = append(req.Options.Fields, storageFieldRequirements(opts.Predicate.Field, fieldsAfterDecode)...)
	}

	return req, predicate, nil
}

func trashListPredicate(value string, selector fields.Selector) (storage.SelectionPredicate, error) {
	if value != "true" {
		return storage.Everything, apierrors.NewBadRequest("expecting true for: " + utils.LabelKeyGetTrash)
	}
	if selector == nil || selector.Empty() {
		return storage.Everything, nil
	}
	for _, requirement := range selector.Requirements() {
		if !isMetadataField(requirement.Field) {
			return storage.Everything, apierrors.NewBadRequest("field selector " + requirement.Field + " is not supported for trash requests")
		}
	}

	// The trash label selects the storage source. Match the fields against
	// decoded objects, since the trash RPC does not accept field requirements.
	predicate := storage.Everything
	predicate.Field = selector
	predicate.GetAttrs = storage.DefaultNamespaceScopedAttr
	return predicate, nil
}

// storageFieldRequirements are the field comparisons the search index can answer.
// The rest are left to the predicate, which is applied to decoded objects.
func storageFieldRequirements(selector fields.Selector, fieldsAfterDecode bool) []*resourcepb.Requirement {
	var out []*resourcepb.Requirement
	for _, r := range selector.Requirements() {
		// Kubernetes treats missing fields as empty. Index term queries cannot
		// express that, so leave empty comparisons to the decoded predicate.
		if r.Value == "" {
			continue
		}
		custom := !isMetadataField(r.Field)
		if fieldsAfterDecode && custom {
			continue
		}
		// The search adapters trim the term, so a value with surrounding
		// whitespace would miss objects stored with it. The decoded predicate
		// compares the literal value instead.
		if custom && r.Value != strings.TrimSpace(r.Value) {
			continue
		}
		out = append(out, &resourcepb.Requirement{
			Key: r.Field, Operator: string(r.Operator), Values: []string{r.Value},
		})
	}
	return out
}

func isMetadataField(field string) bool {
	return field == "metadata.name" || field == "metadata.namespace"
}
