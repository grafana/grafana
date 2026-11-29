package apistore

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana-app-sdk/resource"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	secret "github.com/grafana/grafana/pkg/storage/unified/apistore/securevalue"
)

// This prefix is used when modeling datasources from legacy SQL + secrets
// We must not use the same name when saving in unified storage
// If we try to save a secure value with this name, it will error
const LEGACY_DATASOURCE_SECURE_VALUE_NAME_PREFIX = "lds-sv-"

// prepareSecureValues will create any new secure values and register changes inside the provided objectForStorage
// any call to this function MUST be followed by a call to info.finish(ctx, nil, store) to ensure that the secure values are cleaned up
func prepareSecureValues(ctx context.Context, store secret.InlineSecureValueSupport, obj utils.GrafanaMetaAccessor, previousObject utils.GrafanaMetaAccessor, owner common.ObjectReference, v *objectForStorage) (err error) {
	secure, err := obj.GetSecureValues()
	if err != nil {
		return err
	}

	v.ref = owner

	var previous resource.InlineSecureValues
	if previousObject == nil {
		if len(secure) == 0 {
			return nil // nothing needs to change
		}
		if store == nil {
			return fmt.Errorf("secure value support is not configured (create)")
		}
		previous = make(resource.InlineSecureValues, 0)
	} else {
		// Merge in any values from the previous object and handle remove
		previous, err = previousObject.GetSecureValues()
		if err != nil {
			return err
		}
		// The accessor can return the live map. The code below removes keys, and callers compare
		// the previous object with the new one afterwards, so it must not change the previous object.
		previous = maps.Clone(previous)
		for _, p := range previous {
			if p.Name == "" || p.Remove || !p.Create.IsZero() {
				return fmt.Errorf("invalid state, saved values must only have a name")
			}
		}

		// Keep exactly what we had before
		if len(secure) == 0 {
			if len(previous) > 0 {
				v.setReferencedSecureValues(previous)
				return obj.SetSecureValues(previous)
			}
			return nil
		}

		if store == nil {
			return fmt.Errorf("secure value support is not configured (update)")
		}
	}

	for k, val := range secure {
		before := previous[k]
		if val.Name == "" {
			if before.Name != "" { // implicitly delete previous secure value if the same field no longer references it
				v.deleteSecureValues = append(v.deleteSecureValues, before.Name)
				delete(previous, k)
			}
			if !val.Create.IsZero() {
				if val.Remove {
					return newSecureValueError("only one of create, or remove is allowed", k)
				}
				n, err := store.CreateInline(ctx, v.ref, val.Create, val.Description)
				if err != nil {
					return err
				}
				v.createdSecureValues = append(v.createdSecureValues, n)
				v.hasChanged = true
				secure[k] = resource.InlineSecureValue{Name: n}

				// Avoid exposing a raw secret in the kubectl metadata
				obj.SetAnnotation(utils.AnnoKeyKubectlLastAppliedConfig, "")
				continue
			}
			if val.Remove {
				delete(secure, k)
				if before.Name == "" {
					continue // no-op
				}
				v.hasChanged = true
				continue
			}
			return newSecureValueError("invalid secure value state: %s", k)
		}

		if !val.Create.IsZero() || val.Remove {
			return newSecureValueError("only one of name, create, or remove is allowed", k)
		}

		// The name changed from the previously stored value
		if before.Name != "" && before.Name != val.Name {
			// This can happen when explicitly shifting from an inline value to a shared secret
			v.deleteSecureValues = append(v.deleteSecureValues, before.Name)
			v.hasChanged = true
		}

		if strings.HasPrefix(val.Name, LEGACY_DATASOURCE_SECURE_VALUE_NAME_PREFIX) {
			return newSecureValueError("unable to save secure value reference with legacy datasource prefix", k)
		}

		delete(previous, k)
	}

	// Keep all previous values that were not referenced in the update
	for k, v := range previous {
		_, found := secure[k]
		if !found {
			secure[k] = v // the previous value
		}
	}

	return cleanupSecureValues(v, obj, secure)
}

// make sure the registered changes are unique and valid
func cleanupSecureValues(v *objectForStorage, obj utils.GrafanaMetaAccessor, secure resource.InlineSecureValues) error {
	// Make sure the deleted list is unique and does not contain any referenced values
	if len(v.deleteSecureValues) > 0 && len(secure) > 0 {
		confirm := v.deleteSecureValues
		v.deleteSecureValues = make([]string, 0, len(v.deleteSecureValues))
		used := make(map[string]bool, len(secure))
		for _, v := range secure {
			used[v.Name] = true
		}
		for _, name := range confirm {
			if _, ok := used[name]; ok {
				continue
			}
			used[name] = true
			v.deleteSecureValues = append(v.deleteSecureValues, name)
		}
	}

	if len(v.deleteSecureValues) > 0 || len(v.createdSecureValues) > 0 {
		v.hasChanged = true
	}
	v.setReferencedSecureValues(secure)
	return obj.SetSecureValues(secure)
}

func (v *objectForStorage) setReferencedSecureValues(secure resource.InlineSecureValues) {
	v.referencedSecureValues = nil
	for _, sv := range secure {
		if sv.Name != "" && !slices.Contains(v.createdSecureValues, sv.Name) && !slices.Contains(v.referencedSecureValues, sv.Name) {
			v.referencedSecureValues = append(v.referencedSecureValues, sv.Name)
		}
	}
	slices.Sort(v.referencedSecureValues)
}

// Mutation hook that will delete secure values
func handleSecureValuesDelete(ctx context.Context, store secret.InlineSecureValueSupport, obj utils.GrafanaMetaAccessor, owner common.ObjectReference) error {
	secure, err := obj.GetSecureValues()
	if err != nil || len(secure) == 0 {
		return err
	}

	if store == nil {
		return fmt.Errorf("secure value support is not configured (delete)")
	}

	for _, v := range secure {
		if err = store.DeleteWhenOwnedByResource(ctx, owner, v.Name); err != nil {
			return err
		}
	}
	return obj.SetSecureValues(nil) // remove them from the object
}

func newSecureValueError(msg string, key string) error {
	err := apierrors.NewBadRequest(msg)
	err.ErrStatus.Details = &v1.StatusDetails{
		Causes: []v1.StatusCause{{
			Type:  v1.CauseTypeFieldValueInvalid,
			Field: fmt.Sprintf("secure.%s", key),
		}},
	}
	return err
}
