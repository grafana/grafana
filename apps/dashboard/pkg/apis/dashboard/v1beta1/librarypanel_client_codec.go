package v1beta1

import (
	"encoding/json"
	"io"

	"github.com/grafana/grafana-app-sdk/resource"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
)

// Decode SDK client responses like Dashboard without changing the API server's
// strict field decoder or the SDK-generated resource types.
type libraryPanelClientCodec struct {
	LibraryPanelJSONCodec
}

func (c libraryPanelClientCodec) Read(reader io.Reader, into resource.Object) error {
	panel, ok := into.(*LibraryPanel)
	if !ok {
		return c.LibraryPanelJSONCodec.Read(reader, into)
	}
	wire := struct {
		*LibraryPanel
		Spec struct {
			*LibraryPanelSpec
			Panel common.Unstructured `json:"panel"`
		} `json:"spec"`
	}{LibraryPanel: panel}
	wire.Spec.LibraryPanelSpec = &panel.Spec
	wire.Spec.Panel.Object = panel.Spec.Panel
	if err := json.NewDecoder(reader).Decode(&wire); err != nil {
		return err
	}
	panel.Spec.Panel = wire.Spec.Panel.Object
	return nil
}
