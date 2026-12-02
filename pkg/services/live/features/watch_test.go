package features

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana/apps/live/pkg/model"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/apiserver"
)

type watchTransport func(*http.Request) (*http.Response, error)

func (f watchTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestWatchRunnerPublishesWithoutSubscriptionReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const event = `{"type":"ADDED","object":{"apiVersion":"provisioning.grafana.app/v0alpha1","kind":"Job","metadata":{"name":"job-1"}}}`
		const channel = "watch/provisioning.grafana.app/v0alpha1/jobs/u1"
		var requests int
		config := apiserver.RestConfigProviderFunc(func(context.Context) (*rest.Config, error) {
			return &rest.Config{
				Host: "http://watch.test",
				Transport: watchTransport(func(req *http.Request) (*http.Response, error) {
					requests++
					require.Equal(t, "/apis/provisioning.grafana.app/v0alpha1/namespaces/stacks-1/jobs", req.URL.Path)
					require.Equal(t, "true", req.URL.Query().Get("watch"))
					require.Equal(t, "42", req.URL.Query().Get("resourceVersion"))
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(event + "\n")),
					}, nil
				}),
			}, nil
		})
		type publication struct {
			namespace string
			channel   string
			data      []byte
		}
		var messages []publication
		runner := NewWatchRunner(func(ns, ch string, data []byte) error {
			messages = append(messages, publication{namespace: ns, channel: ch, data: data})
			return nil
		}, config)
		user := &identity.StaticRequester{Type: authlib.TypeUser, UserUID: "u1", Namespace: "stacks-1"}
		reply, status, err := runner.OnSubscribe(t.Context(), user, model.SubscribeEvent{
			Channel: channel, Path: "v0alpha1/jobs/u1", Data: []byte(`{"resourceVersion":"42"}`),
		})
		require.NoError(t, err)
		require.Equal(t, backend.SubscribeStreamStatusOK, status)
		require.Nil(t, reply.OnSubscriptionReady)
		require.False(t, reply.Presence)
		require.False(t, reply.JoinLeave)
		require.False(t, reply.Recover)
		synctest.Wait()
		require.Equal(t, 1, requests)
		require.Len(t, messages, 1)
		require.Equal(t, "stacks-1", messages[0].namespace)
		require.Equal(t, channel, messages[0].channel)
		require.JSONEq(t, event, string(messages[0].data))
	})
}

func TestParseWatchRequest(t *testing.T) {
	userid := "userid" // dummy
	tests := []struct {
		testCase string
		channel  string
		userid   string // override

		// Expect
		gvr  schema.GroupVersionResource
		name string
		err  bool
	}{
		{
			testCase: "dashbaords",
			channel:  "watch/dashboard.grafana.app/v0alpha1/dashboards/userid",
			gvr: schema.GroupVersionResource{
				Group:    "dashboard.grafana.app",
				Version:  "v0alpha1",
				Resource: "dashboards",
			},
		},
		{
			testCase: "dashbaords with anme",
			channel:  "watch/dashboard.grafana.app/v0alpha1/dashboards=abc/userid",
			gvr: schema.GroupVersionResource{
				Group:    "dashboard.grafana.app",
				Version:  "v0alpha1",
				Resource: "dashboards",
			},
			name: "abc",
		},
		{
			testCase: "bad user id",
			channel:  "watch/dashboard.grafana.app/v0alpha1/dashboards/x",
			err:      true, // bad user id
		},
	}
	for _, tt := range tests {
		t.Run(tt.testCase, func(t *testing.T) {
			gvr, name, err := parseWatchRequest(tt.channel, first(tt.userid, userid))
			if tt.err {
				require.Error(t, err)
				return
			}
			require.Equal(t, tt.gvr, gvr)
			require.Equal(t, tt.name, name)
		})
	}
}

func first(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
