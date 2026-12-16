package loganalytics

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/tsdb/azuremonitor/types"
	"github.com/grafana/grafana/pkg/tsdb/azuremonitor/utils"
)

const testOperationID = "d958cc15dfc4fbaafeb3f5d8a04e3d01"

// armServer stands in for Azure Monitor's subscription list and subscription-scope correlation API.
// Subscriptions are listed in the order given, which is unsorted on purpose.
type armServer struct {
	subscriptions []string
	// listStatus, when set, makes the subscription list fail with this status.
	listStatus int
	// statuses makes a subscription's correlation request fail with this status.
	statuses map[string]int
	// resources is what a subscription's correlation request lists on its first page.
	resources map[string][]string
	// pageTwo, when set for a subscription, makes its first page point at a nextLink whose second
	// page lists these resources.
	pageTwo map[string][]string
	// pageSize, when set, lists subscriptions this many per page, linked by nextLink.
	pageSize int
	// loopList makes every page of the subscription list point at page 1 again.
	loopList bool
	// loopPages makes a subscription's second correlation page point at itself.
	loopPages map[string]bool
	// endlessList makes every subscription list page link to a new page, without end.
	endlessList bool
	// endlessPages makes a subscription's correlation link to a new page, without end.
	endlessPages map[string]bool
	mu           sync.Mutex
	probes       map[string]int // correlation requests per subscription
	lists        int
}

func (a *armServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")

	if strings.HasSuffix(r.URL.Path, "/subscriptions") {
		a.lists++
		if a.listStatus != 0 {
			w.WriteHeader(a.listStatus)
			_, _ = io.WriteString(w, `{"error":{"code":"AuthorizationFailed"}}`)
			return
		}
		page := 1
		if p := r.URL.Query().Get("page"); p != "" {
			page, _ = strconv.Atoi(p)
		}
		subs := a.subscriptions
		body := map[string]any{}
		if a.pageSize > 0 {
			start := min((page-1)*a.pageSize, len(subs))
			end := min(start+a.pageSize, len(subs))
			subs = subs[start:end]
			if end < len(a.subscriptions) {
				body["nextLink"] = fmt.Sprintf("https://management.azure.com/subscriptions?api-version=%s&page=%d", utils.SubscriptionsApiVersion, page+1)
			}
		}
		if a.loopList {
			body["nextLink"] = fmt.Sprintf("https://management.azure.com/subscriptions?api-version=%s&page=1", utils.SubscriptionsApiVersion)
		}
		if a.endlessList {
			body["nextLink"] = fmt.Sprintf("https://management.azure.com/subscriptions?api-version=%s&page=%d", utils.SubscriptionsApiVersion, page+1)
		}
		value := make([]map[string]string, 0, len(subs))
		for _, s := range subs {
			value = append(value, map[string]string{"subscriptionId": s})
		}
		body["value"] = value
		raw, _ := json.Marshal(body)
		_, _ = w.Write(raw)
		return
	}

	// Correlation path: /subscriptions/{sub}/providers/microsoft.insights/transactions/{op}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	sub, op := parts[1], parts[5]
	a.probes[sub]++
	if code, ok := a.statuses[sub]; ok {
		w.WriteHeader(code)
		_, _ = io.WriteString(w, `{"error":{"code":"AuthorizationFailed"}}`)
		return
	}

	properties := map[string]any{"resources": a.resources[sub]}
	if a.endlessPages[sub] {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		properties["nextLink"] = fmt.Sprintf("https://management.azure.com/subscriptions/%s/providers/microsoft.insights/transactions/%s?page=%d", sub, op, page+1)
		properties["resources"] = a.resources[sub]
		raw, _ := json.Marshal(map[string]any{"properties": properties})
		_, _ = w.Write(raw)
		return
	}
	if r.URL.Query().Get("page") == "2" {
		properties["resources"] = a.pageTwo[sub]
		if a.loopPages[sub] {
			properties["nextLink"] = fmt.Sprintf("https://management.azure.com/subscriptions/%s/providers/microsoft.insights/transactions/%s?page=2", sub, op)
		}
	} else if _, ok := a.pageTwo[sub]; ok {
		// The host is ignored: the client keeps only the path and query of a nextLink.
		properties["nextLink"] = fmt.Sprintf("https://management.azure.com/subscriptions/%s/providers/microsoft.insights/transactions/%s?page=2", sub, op)
	}
	raw, _ := json.Marshal(map[string]any{"properties": properties})
	_, _ = w.Write(raw)
}

func newArmServer(subscriptions ...string) *armServer {
	return &armServer{
		subscriptions: subscriptions,
		statuses:      map[string]int{},
		resources:     map[string][]string{},
		pageTwo:       map[string][]string{},
		loopPages:     map[string]bool{},
		endlessPages:  map[string]bool{},
		probes:        map[string]int{},
	}
}

// armDsInfo points the Azure Monitor service at arm. Discovery needs no other service.
func armDsInfo(arm *httptest.Server) types.DatasourceInfo {
	return types.DatasourceInfo{Services: map[string]types.DatasourceService{
		"Azure Monitor": {URL: arm.URL, HTTPClient: arm.Client()},
	}}
}

func componentIn(sub, name string) string {
	return "/subscriptions/" + sub + "/resourceGroups/rg/providers/microsoft.insights/components/" + name
}

func TestDiscoverTraceSubscription(t *testing.T) {
	t.Run("the first subscription in ID order that lists the component wins", func(t *testing.T) {
		arm := newArmServer("sub-b", "sub-a")
		arm.resources["sub-a"] = []string{componentIn("sub-a", "app-a")}
		arm.resources["sub-b"] = []string{componentIn("sub-b", "app-b")}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		got, resources, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.NoError(t, err)
		require.Equal(t, "sub-a", got)
		require.Equal(t, []string{componentIn("sub-a", "app-a")}, resources)
		require.Equal(t, 1, arm.probes["sub-a"])
		require.Equal(t, 0, arm.probes["sub-b"], "the walk stops at the first subscription that lists the component")
	})

	t.Run("404 and 403 subscriptions are passed over", func(t *testing.T) {
		arm := newArmServer("sub-c", "sub-a", "sub-b")
		arm.statuses["sub-a"] = http.StatusNotFound
		arm.statuses["sub-b"] = http.StatusForbidden
		arm.resources["sub-c"] = []string{componentIn("sub-c", "app-c")}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		got, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.NoError(t, err)
		require.Equal(t, "sub-c", got)
		require.Equal(t, map[string]int{"sub-a": 1, "sub-b": 1, "sub-c": 1}, arm.probes)
	})

	t.Run("subscriptions on later pages are searched", func(t *testing.T) {
		arm := newArmServer("sub-1", "sub-2", "sub-3")
		arm.pageSize = 1
		arm.statuses["sub-1"] = http.StatusNotFound
		arm.statuses["sub-2"] = http.StatusNotFound
		arm.resources["sub-3"] = []string{componentIn("sub-3", "app-3")}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		got, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.NoError(t, err)
		require.Equal(t, "sub-3", got)
		require.Equal(t, 3, arm.lists, "one list request per page")
	})

	t.Run("the not-found error counts subscriptions on every page", func(t *testing.T) {
		arm := newArmServer("sub-1", "sub-2", "sub-3")
		arm.pageSize = 2
		for _, s := range arm.subscriptions {
			arm.statuses[s] = http.StatusNotFound
		}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.ErrorContains(t, err, "in the 3 subscriptions this identity can read")
		require.Equal(t, 2, arm.lists)
	})

	t.Run("a trace that no readable subscription lists is an error that says what was checked", func(t *testing.T) {
		arm := newArmServer("sub-a", "sub-b")
		arm.statuses["sub-a"] = http.StatusNotFound
		arm.resources["sub-b"] = nil
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.EqualError(t, err, fmt.Sprintf("trace %s was not found in the 2 subscriptions this identity can read. "+
			"It may be in a subscription this identity cannot see", testOperationID))
	})

	t.Run("subscriptions this identity cannot read are counted in the error", func(t *testing.T) {
		arm := newArmServer("sub-a", "sub-b")
		arm.statuses["sub-a"] = http.StatusForbidden
		arm.statuses["sub-b"] = http.StatusNotFound
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.ErrorContains(t, err, fmt.Sprintf("trace %s was not found in the subscription this identity can read. "+
			"It may be in the subscription it cannot query for transactions, so this search cannot check its components", testOperationID))
	})

	t.Run("several subscriptions this identity cannot read are counted in the error", func(t *testing.T) {
		arm := newArmServer("sub-a", "sub-b", "sub-c")
		arm.statuses["sub-a"] = http.StatusForbidden
		arm.statuses["sub-b"] = http.StatusForbidden
		arm.statuses["sub-c"] = http.StatusNotFound
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.ErrorContains(t, err, fmt.Sprintf("trace %s was not found in the subscription this identity can read. "+
			"It may be in one of the 2 subscriptions it cannot query for transactions, so this search cannot check their components", testOperationID))
	})

	t.Run("a subscription that fails with another client error is not counted as checked", func(t *testing.T) {
		for _, code := range []int{http.StatusBadRequest, http.StatusConflict} {
			t.Run(http.StatusText(code), func(t *testing.T) {
				arm := newArmServer("sub-a", "sub-b")
				arm.statuses["sub-a"] = code
				arm.statuses["sub-b"] = http.StatusNotFound
				armSvr := httptest.NewServer(arm)
				defer armSvr.Close()

				_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
				require.ErrorContains(t, err, fmt.Sprintf("trace %s was not found in the subscription this identity can read. "+
					"It may be in the subscription it cannot query for transactions", testOperationID))
				require.Equal(t, 1, arm.probes["sub-b"], "the walk carries on past the failed subscription")
			})
		}
	})

	t.Run("a single subscription the identity cannot read is reported without a count", func(t *testing.T) {
		arm := newArmServer("sub-a")
		arm.statuses["sub-a"] = http.StatusForbidden
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.EqualError(t, err, fmt.Sprintf("trace %s cannot be searched: this identity cannot read transactions in the subscription it can see", testOperationID))
	})

	t.Run("every subscription is probed, with no limit on how many", func(t *testing.T) {
		var subs []string
		for i := 1; i <= 12; i++ {
			subs = append(subs, fmt.Sprintf("sub-%02d", i))
		}
		arm := newArmServer(subs...)
		for _, s := range subs {
			arm.statuses[s] = http.StatusNotFound
		}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.ErrorContains(t, err, "in the 12 subscriptions this identity can read")
		for _, s := range subs {
			require.Equal(t, 1, arm.probes[s], "subscription %s should be probed once", s)
		}
	})

	t.Run("no subscription readable for transactions is an error", func(t *testing.T) {
		arm := newArmServer("sub-a", "sub-b")
		arm.statuses["sub-a"] = http.StatusForbidden
		arm.statuses["sub-b"] = http.StatusForbidden
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.EqualError(t, err, fmt.Sprintf("trace %s cannot be searched: this identity cannot read transactions in any of the 2 subscriptions it can see", testOperationID))
	})

	t.Run("an identity that can see no subscriptions gets its own error", func(t *testing.T) {
		arm := newArmServer()
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.EqualError(t, err, fmt.Sprintf("trace %s cannot be searched: this identity can see no subscriptions", testOperationID))
	})

	t.Run("a service-wide failure stops the walk with an error", func(t *testing.T) {
		arm := newArmServer("sub-a", "sub-b")
		arm.statuses["sub-a"] = http.StatusInternalServerError
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.ErrorContains(t, err, "subscription sub-a check failed")
		require.Equal(t, 0, arm.probes["sub-b"], "the walk stopped at sub-a")
	})

	t.Run("a throttled subscription is passed over and the walk carries on", func(t *testing.T) {
		arm := newArmServer("sub-a", "sub-b")
		arm.statuses["sub-a"] = http.StatusTooManyRequests
		arm.resources["sub-b"] = []string{componentIn("sub-b", "app-b")}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		got, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.NoError(t, err)
		require.Equal(t, "sub-b", got)
		require.Equal(t, 1, arm.probes["sub-b"], "the walk went on to sub-b")
	})

	t.Run("a throttled subscription is counted as not queried in the not-found error", func(t *testing.T) {
		arm := newArmServer("sub-a", "sub-b")
		arm.statuses["sub-a"] = http.StatusTooManyRequests
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.ErrorContains(t, err, "the subscription it cannot query for transactions")
		require.True(t, backend.IsDownstreamError(err))
	})

	t.Run("a canceled query is not reported as a connection failure", func(t *testing.T) {
		armSvr := httptest.NewServer(newArmServer("sub-a"))
		defer armSvr.Close()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, _, err := discoverTraceSubscription(ctx, armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.ErrorContains(t, err, "the query was canceled")
		require.NotContains(t, err.Error(), "could not reach Azure Monitor")

		ctx, cancel = context.WithTimeout(context.Background(), 0)
		defer cancel()
		_, _, err = discoverTraceSubscription(ctx, armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.ErrorContains(t, err, "the query reached its time limit")
		require.NotContains(t, err.Error(), "could not reach Azure Monitor")
	})

	t.Run("a failed subscription list is an error", func(t *testing.T) {
		arm := newArmServer("sub-a")
		arm.listStatus = http.StatusForbidden
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.ErrorContains(t, err, "could not list subscriptions")
		require.Empty(t, arm.probes)
	})

	t.Run("a subscription whose correlation lists only non-component resources does not hold the trace", func(t *testing.T) {
		arm := newArmServer("sub-a")
		arm.resources["sub-a"] = []string{
			"/subscriptions/sub-a/resourceGroups/rg/providers/Microsoft.Storage/storageAccounts/acct",
		}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.EqualError(t, err, fmt.Sprintf("trace %s was not found in the subscription this identity can read. "+
			"It may be in a subscription this identity cannot see", testOperationID))
	})

	t.Run("the walk follows nextLink pages", func(t *testing.T) {
		arm := newArmServer("sub-a")
		arm.pageTwo["sub-a"] = []string{componentIn("sub-a", "app-a")}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		got, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.NoError(t, err)
		require.Equal(t, "sub-a", got)
	})

	t.Run("subscription list pages that loop are an error", func(t *testing.T) {
		arm := newArmServer("sub-a", "sub-b")
		arm.pageSize = 1
		arm.loopList = true
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.ErrorContains(t, err, "subscription list pages loop back")
		require.True(t, backend.IsDownstreamError(err))
		require.Equal(t, 2, arm.lists, "the walk gave up on the first repeated page")
	})

	t.Run("a subscription list that never ends is an error at the page cap", func(t *testing.T) {
		arm := newArmServer("sub-a")
		arm.endlessList = true
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.ErrorContains(t, err, fmt.Sprintf("subscription list has more than %d pages", maxPages))
		require.True(t, backend.IsDownstreamError(err))
		require.Equal(t, maxPages, arm.lists, "the walk stops after the cap")
	})

	t.Run("a subscription list that cannot be decoded is a downstream error", func(t *testing.T) {
		armSvr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"value":`)
		}))
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.ErrorContains(t, err, "subscription list could not be decoded")
		require.True(t, backend.IsDownstreamError(err))
	})

	t.Run("correlation that never ends stops at the page cap and the walk carries on", func(t *testing.T) {
		arm := newArmServer("sub-a", "sub-b")
		arm.endlessPages["sub-a"] = true
		arm.resources["sub-b"] = []string{componentIn("sub-b", "app-b")}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		got, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.NoError(t, err)
		require.Equal(t, "sub-b", got)
		require.Equal(t, maxPages, arm.probes["sub-a"], "the walk stops paging sub-a at the cap")
	})

	t.Run("correlation pages that loop leave the subscription unqueried", func(t *testing.T) {
		arm := newArmServer("sub-a")
		arm.pageTwo["sub-a"] = nil
		arm.loopPages["sub-a"] = true
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.EqualError(t, err, fmt.Sprintf("trace %s cannot be searched: this identity cannot read transactions in the subscription it can see", testOperationID))
		require.Equal(t, 2, arm.probes["sub-a"], "the walk gave up on the first repeated page")
	})

	t.Run("without an Azure Monitor client discovery is a plugin error", func(t *testing.T) {
		_, _, err := discoverTraceSubscription(context.Background(), types.DatasourceInfo{}, testOperationID, log.DefaultLogger)
		require.EqualError(t, err, "azure monitor client is not configured")
		require.False(t, backend.IsDownstreamError(err))
	})

	t.Run("errors from Azure Monitor are downstream errors", func(t *testing.T) {
		arm := newArmServer("sub-a")
		arm.statuses["sub-a"] = http.StatusInternalServerError
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()
		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.Error(t, err)
		require.True(t, backend.IsDownstreamError(err), "a server error")

		arm = newArmServer("sub-a")
		arm.statuses["sub-a"] = http.StatusNotFound
		notFoundSvr := httptest.NewServer(arm)
		defer notFoundSvr.Close()
		_, _, err = discoverTraceSubscription(context.Background(), armDsInfo(notFoundSvr), testOperationID, log.DefaultLogger)
		require.Error(t, err)
		require.True(t, backend.IsDownstreamError(err), "a trace that was not found")
	})

	t.Run("an operation ID that is not hex is looked up like any other", func(t *testing.T) {
		arm := newArmServer("sub-a")
		arm.resources["sub-a"] = []string{componentIn("sub-a", "app-a")}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		// The percent sign is escaped in the request path. Unescaped, it would not be a valid URL.
		for _, id := range []string{"not-hex-id_1.2~x", "100%real"} {
			got, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), id, log.DefaultLogger)
			require.NoError(t, err, id)
			require.Equal(t, "sub-a", got)
		}
	})

	t.Run("a missing or invalid operation ID is an error", func(t *testing.T) {
		armSvr := httptest.NewServer(newArmServer("sub-a"))
		defer armSvr.Close()

		_, _, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), "", log.DefaultLogger)
		require.EqualError(t, err, "trace exemplar lookup needs an operation ID")
		for _, id := range []string{"a/b", "a b", ".", "..", "a'b", strings.Repeat("a", 129)} {
			_, _, err = discoverTraceSubscription(context.Background(), armDsInfo(armSvr), id, log.DefaultLogger)
			require.EqualError(t, err, "invalid operation ID", id)
		}
	})
}

func TestGetARMBodies(t *testing.T) {
	t.Run("a 2xx body larger than 1 MiB is read whole", func(t *testing.T) {
		// Over the 1 MiB limit getARM used to read through, which cut the page short.
		want := `{"value":"` + strings.Repeat("a", 1<<20+1024) + `"}`
		svr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, want)
		}))
		defer svr.Close()

		body, err := getARM(context.Background(), armDsInfo(svr).Services["Azure Monitor"], svr.URL+"/page")
		require.NoError(t, err)
		require.Equal(t, len(want), len(body))
	})

	t.Run("an error body is cut to a snippet", func(t *testing.T) {
		svr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, strings.Repeat("e", 10*maxErrorSnippet))
		}))
		defer svr.Close()

		_, err := getARM(context.Background(), armDsInfo(svr).Services["Azure Monitor"], svr.URL+"/page")
		var failure *armFailure
		require.ErrorAs(t, err, &failure)
		require.Equal(t, http.StatusInternalServerError, failure.status)
		require.Contains(t, err.Error(), strings.Repeat("e", maxErrorSnippet))
		require.NotContains(t, err.Error(), strings.Repeat("e", maxErrorSnippet+1))
	})
}
