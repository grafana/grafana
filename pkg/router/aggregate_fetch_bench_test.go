package router

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// BenchmarkAggregateFetch measures one poll of a target with 200 groups: the
// steady state, where the response is the last one, against a poll that has to
// decode and build every group.
func BenchmarkAggregateFetch(b *testing.B) {
	list := metav1.APIGroupList{}
	for i := range 200 {
		g := fmt.Sprintf("g%d.grafana.app", i)
		list.Groups = append(list.Groups, metav1.APIGroup{Name: g, Versions: []metav1.GroupVersionForDiscovery{{GroupVersion: g + "/v1", Version: "v1"}}})
	}
	body, _ := json.Marshal(list)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	b.Cleanup(srv.Close)
	target, err := newAggregateTarget(AggregateSourceOptions{Name: "t", URL: srv.URL, Client: srv.Client(), ProxyTransport: srv.Client().Transport})
	if err != nil {
		b.Fatal(err)
	}
	for name, reset := range map[string]bool{"unchanged": false, "rebuild": true} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				if reset {
					target.lastDigest, target.lastBackends = nil, nil
				}
				if _, _, err := target.Fetch(b.Context()); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
