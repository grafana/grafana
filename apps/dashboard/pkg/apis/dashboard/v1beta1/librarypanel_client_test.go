package v1beta1

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grafana/grafana-app-sdk/k8s"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/rest"
)

func TestLibraryPanelClientPreservesPanelIntegersOnUpdate(t *testing.T) {
	for _, read := range []string{"get", "list"} {
		t.Run(read, func(t *testing.T) {
			testLibraryPanelClientPreservesPanelIntegersOnUpdate(t, read == "list")
		})
	}
}

func testLibraryPanelClientPreservesPanelIntegersOnUpdate(t *testing.T, list bool) {
	t.Helper()
	const collection = "/apis/dashboard.grafana.app/v1beta1/namespaces/default/librarypanels"
	const stored = `{"apiVersion":"dashboard.grafana.app/v1beta1","kind":"LibraryPanel",
		"metadata":{"name":"panel","namespace":"default","resourceVersion":"1"},
		"spec":{"title":"Before","panel":{"type":"text","futureCounter":9007199254740993,"options":{"values":[9007199254740993,12,1.5]}}}}`
	updates := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == collection {
			_, _ = io.WriteString(w, `{"apiVersion":"dashboard.grafana.app/v1beta1","kind":"LibraryPanelList","items":[`+stored+`]}`)
			return
		}
		if r.URL.Path != collection+"/panel" {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet:
			_, _ = io.WriteString(w, stored)
		case http.MethodPut:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "could not read update", http.StatusBadRequest)
				return
			}
			updates <- body
			_, _ = w.Write(body)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(server.Close)

	generator := k8s.NewClientRegistry(rest.Config{Host: server.URL, APIPath: "/apis"}, k8s.ClientConfig{})
	client, err := NewLibraryPanelClientFromGenerator(generator)
	require.NoError(t, err)
	var panel *LibraryPanel
	if list {
		panels, err := client.List(t.Context(), "default", resource.ListOptions{})
		require.NoError(t, err)
		require.Len(t, panels.Items, 1)
		panel = &panels.Items[0]
	} else {
		panel, err = client.Get(t.Context(), resource.Identifier{Namespace: "default", Name: "panel"})
		require.NoError(t, err)
	}
	panel.Spec.Title = "After"
	updated, err := client.Update(t.Context(), panel, resource.UpdateOptions{})
	require.NoError(t, err)
	require.Equal(t, "After", updated.Spec.Title)

	var sent struct {
		Spec struct {
			Panel struct {
				FutureCounter json.Number `json:"futureCounter"`
				Options       struct {
					Values []json.Number `json:"values"`
				} `json:"options"`
			} `json:"panel"`
		} `json:"spec"`
	}
	require.NoError(t, json.Unmarshal(<-updates, &sent))
	require.Equal(t, json.Number("9007199254740993"), sent.Spec.Panel.FutureCounter)
	require.Equal(t, []json.Number{"9007199254740993", "12", "1.5"}, sent.Spec.Panel.Options.Values)
	require.Equal(t, int64(9007199254740993), updated.Spec.Panel["futureCounter"])
}
