package v1

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/encoding/openapi"
)

// LibraryPanelOpenAPIComponents derives the published schema from the same CUE
// definition used to validate writes. The Go codec must still keep a map so
// warn and ignore mode can round-trip legacy values.
func LibraryPanelOpenAPIComponents() (map[string]any, error) {
	return libraryPanelOpenAPIComponents()
}

var libraryPanelOpenAPIComponents = sync.OnceValues(func() (map[string]any, error) {
	ctx := cuecontext.New()
	path := cue.ParsePath("#LibraryPanelSpec")
	value := ctx.CompileString(schemaSource).LookupPath(path)
	if err := value.Err(); err != nil {
		return nil, err
	}
	document := ctx.CompileString("{}").FillPath(path, value)
	data, err := openapi.Gen(document, &openapi.Config{
		SelfContained: true,
		NameFunc: func(_ cue.Value, path cue.Path) string {
			// Reference paths in the dashboard lineage include a list index.
			// Use the named definition, not the full path, in OpenAPI.
			selectors := path.Selectors()
			if len(selectors) == 0 {
				return ""
			}
			name := strings.TrimPrefix(selectors[len(selectors)-1].String(), "#")
			if name == "LibraryPanelSpec" {
				return "spec"
			}
			return name
		},
	})
	if err != nil {
		return nil, err
	}
	var api struct {
		Components struct {
			Schemas map[string]any `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(data, &api); err != nil {
		return nil, err
	}
	panel, ok := api.Components.Schemas["Panel"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("missing Panel definition in library panel CUE OpenAPI")
	}
	// The library panel permits unknown fields in addition to the known ones.
	panel["additionalProperties"] = true
	return api.Components.Schemas, nil
})
