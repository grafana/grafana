package manifests

import (
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/grafana/grafana-app-sdk/app"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
)

var componentNamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// Components decodes the component types supported by SDK manifests.
func Components(def *customv0alpha1.CustomComponents) (app.ManifestVersionOpenAPIComponents, error) {
	var components app.ManifestVersionOpenAPIComponents
	if def.Spec.Version != Version {
		return components, fmt.Errorf("spec.version must be %s", Version)
	}
	if want := def.Spec.Api + "." + def.Spec.Version; def.Name != want {
		return components, fmt.Errorf("name must be %q (<spec.api>.<spec.version>)", want)
	}
	for section, entries := range map[string]map[string]any{
		"schemas": def.Spec.Schemas, "responses": def.Spec.Responses, "examples": def.Spec.Examples,
	} {
		for name, value := range entries {
			if !componentNamePattern.MatchString(name) {
				return components, fmt.Errorf("spec.%s: invalid component name %q", section, name)
			}
			if _, ok := value.(map[string]any); !ok {
				return components, fmt.Errorf("spec.%s.%s must be an object", section, name)
			}
		}
	}
	data, err := json.Marshal(def.Spec)
	if err != nil {
		return components, err
	}
	if err := json.Unmarshal(data, &components); err != nil {
		return components, fmt.Errorf("invalid OpenAPI components: %w", err)
	}
	return components, nil
}
