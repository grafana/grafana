package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/prometheus/alertmanager/pkg/labels"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/grafana/pkg/infra/log"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/state/historian"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/web"
)

type mockHistorian struct {
	err error
}

func (m *mockHistorian) Query(ctx context.Context, query models.HistoryQuery) (*data.Frame, error) {
	return &data.Frame{Name: "history"}, m.err
}

func TestRouteQueryStateHistoryBackendErrors(t *testing.T) {
	annotations := historian.NewAnnotationBackend(log.NewNopLogger(), nil, nil, nil, nil, 500)
	for _, tc := range []struct {
		name    string
		hist    Historian
		query   string
		status  int
		message string
	}{
		{"annotations requires rule UID", annotations, "", http.StatusBadRequest, "ruleUID is required when using the annotations state-history backend. Querying history across rules requires Loki."},
		{"annotations rejects empty rule UID", annotations, "?ruleUID=", http.StatusBadRequest, "ruleUID is required when using the annotations state-history backend. Querying history across rules requires Loki."},
		{"annotations primary requires rule UID", historian.NewMultipleBackend(annotations), "", http.StatusBadRequest, "ruleUID is required when using the annotations state-history backend. Querying history across rules requires Loki."},
		{"unscoped queries reach supporting backends", &mockHistorian{}, "", http.StatusOK, ""},
		{"wrapped Loki validation error remains bad request", &mockHistorian{err: fmt.Errorf("history query: %w", historian.NewErrLokiQueryTooLong("private query", 10))}, "", http.StatusBadRequest, "Query for Loki exceeded the configured limit of 10 bytes. Remove some filters and try again."},
		{"backend failure remains internal server error", &mockHistorian{err: errors.New("failed to query history")}, "?ruleUID=my-rule", http.StatusInternalServerError, "failed to query history"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/rules/history"+tc.query, nil)
			c := &contextmodel.ReqContext{
				Context:      &web.Context{Req: req},
				SignedInUser: &user.SignedInUser{OrgID: 1},
			}
			srv := &HistorySrv{logger: log.NewNopLogger(), hist: tc.hist}
			resp := srv.RouteQueryStateHistory(c)
			require.Equal(t, tc.status, resp.Status())
			if tc.message != "" {
				var body struct {
					Message string `json:"message"`
				}
				require.NoError(t, json.Unmarshal(resp.Body(), &body))
				assert.Equal(t, tc.message, body.Message)
			}
		})
	}
}

func TestRouteQueryStateHistory(t *testing.T) {
	testCases := []struct {
		name         string
		queryParams  string
		expectedCode int
	}{
		{"valid states", "previous=Normal&current=Alerting", http.StatusOK},
		{"invalid previous", "previous=InvalidState", http.StatusBadRequest},
		{"invalid current", "current=InvalidState", http.StatusBadRequest},
		{"valid matchers equality", `matchers={severity="critical"}`, http.StatusOK},
		{"valid matchers regex", `matchers={severity=~"crit.*"}`, http.StatusOK},
		{"valid matchers not-equal", `matchers={env!="prod"}`, http.StatusOK},
		{"valid matchers not-regex", `matchers={env!~"prod.*"}`, http.StatusOK},
		{"invalid matchers regex", `matchers={severity=~"[invalid"}`, http.StatusBadRequest},
		{"invalid matchers syntax", `matchers=not_a_selector`, http.StatusBadRequest},
		{"valid labels_ not-equal", `labels_severity=!="critical"`, http.StatusOK},
		{"valid labels_ regex", `labels_severity=~"crit.*"`, http.StatusOK},
		{"valid labels_ not-regex", `labels_env=!~"prod.*"`, http.StatusOK},
		{"valid labels_ explicit equal", `labels_env=="prod"`, http.StatusOK},
		{"valid labels_ plain", `labels_severity=critical`, http.StatusOK},
		{"valid labels_ not-equal unquoted", `labels_severity=!=critical`, http.StatusOK},
		{"valid labels_ regex unquoted", `labels_severity=~crit.*`, http.StatusOK},
		{"valid labels_ not-regex unquoted", `labels_env=!~prod.*`, http.StatusOK},
		{"invalid labels_ not-regex operator in name", `labels_env!~"prod.*"`, http.StatusBadRequest},
		{"invalid labels_ not-regex operator in name unquoted", `labels_env!~prod.*`, http.StatusBadRequest},
		{"invalid labels_ not-equal operator in name", `labels_severity!="critical"`, http.StatusBadRequest},
		{"invalid labels_ regex", `labels_severity=~"[invalid"`, http.StatusBadRequest},
	}

	srv := &HistorySrv{
		logger: log.NewNopLogger(),
		hist:   &mockHistorian{},
	}

	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/?"+tt.queryParams, nil)

			c := &contextmodel.ReqContext{
				Context:      &web.Context{Req: req},
				SignedInUser: &user.SignedInUser{OrgID: 1},
			}

			resp := srv.RouteQueryStateHistory(c)

			assert.Equal(t, tt.expectedCode, resp.Status())
		})
	}
}

func TestParseHistoryQuery(t *testing.T) {
	t.Run("labels_ prefix produces MatchEqual matchers", func(t *testing.T) {
		q := url.Values{
			"labels_severity": {"critical"},
			"labels_env":      {"prod"},
		}
		result, err := ParseHistoryQuery(1, &user.SignedInUser{}, q)
		require.NoError(t, err)
		require.Len(t, result.Labels, 2)

		byName := matchersByName(result.Labels)
		require.Equal(t, labels.MatchEqual, byName["severity"].Type)
		require.Equal(t, "critical", byName["severity"].Value)
		require.Equal(t, labels.MatchEqual, byName["env"].Type)
		require.Equal(t, "prod", byName["env"].Value)
	})

	t.Run("labels_ prefix supports comparison operators", func(t *testing.T) {
		q := url.Values{
			"labels_severity": {`!="critical"`},
			"labels_region":   {`=~"us-.*"`},
			"labels_zone":     {`!~"eu-.*"`},
			"labels_team":     {`="alerting"`},
		}
		result, err := ParseHistoryQuery(1, &user.SignedInUser{}, q)
		require.NoError(t, err)
		require.Len(t, result.Labels, 4)

		byName := matchersByName(result.Labels)
		assert.Equal(t, labels.MatchNotEqual, byName["severity"].Type)
		assert.Equal(t, "critical", byName["severity"].Value)
		assert.Equal(t, labels.MatchRegexp, byName["region"].Type)
		assert.Equal(t, "us-.*", byName["region"].Value)
		assert.Equal(t, labels.MatchNotRegexp, byName["zone"].Type)
		assert.Equal(t, "eu-.*", byName["zone"].Value)
		assert.Equal(t, labels.MatchEqual, byName["team"].Type)
		assert.Equal(t, "alerting", byName["team"].Value)
	})

	t.Run("labels_ operators accept unquoted operands", func(t *testing.T) {
		q := url.Values{
			"labels_severity": {`!=critical`},
			"labels_region":   {`=~us-.*`},
			"labels_zone":     {`!~eu-.*`},
			"labels_team":     {`=alerting`},
		}
		result, err := ParseHistoryQuery(1, &user.SignedInUser{}, q)
		require.NoError(t, err)
		require.Len(t, result.Labels, 4)

		byName := matchersByName(result.Labels)
		assert.Equal(t, labels.MatchNotEqual, byName["severity"].Type)
		assert.Equal(t, "critical", byName["severity"].Value)
		assert.Equal(t, labels.MatchRegexp, byName["region"].Type)
		assert.Equal(t, "us-.*", byName["region"].Value)
		assert.Equal(t, labels.MatchNotRegexp, byName["zone"].Type)
		assert.Equal(t, "eu-.*", byName["zone"].Value)
		assert.Equal(t, labels.MatchEqual, byName["team"].Type)
		assert.Equal(t, "alerting", byName["team"].Value)
	})

	t.Run("labels_ not-regex operator in name returns error", func(t *testing.T) {
		q := url.Values{`labels_env!~"prod.*"`: {""}}
		_, err := ParseHistoryQuery(1, &user.SignedInUser{}, q)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid label filter")
	})

	t.Run("labels_ not-equal operator in name returns error", func(t *testing.T) {
		q := url.Values{"labels_severity!": {`"critical"`}}
		_, err := ParseHistoryQuery(1, &user.SignedInUser{}, q)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid label filter")
	})

	t.Run("labels_ invalid label name returns error", func(t *testing.T) {
		q := url.Values{"labels_env-name": {"prod"}}
		_, err := ParseHistoryQuery(1, &user.SignedInUser{}, q)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid label filter")
	})

	t.Run("labels_ value starting with bang without operator stays equality", func(t *testing.T) {
		q := url.Values{
			"labels_note": {"!important"},
		}
		result, err := ParseHistoryQuery(1, &user.SignedInUser{}, q)
		require.NoError(t, err)
		require.Len(t, result.Labels, 1)

		byName := matchersByName(result.Labels)
		assert.Equal(t, labels.MatchEqual, byName["note"].Type)
		assert.Equal(t, "!important", byName["note"].Value)
	})

	t.Run("invalid regex in labels_ returns error", func(t *testing.T) {
		q := url.Values{"labels_severity": {`=~"[invalid"`}}
		_, err := ParseHistoryQuery(1, &user.SignedInUser{}, q)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid label filter")
	})

	t.Run("labels_ without name returns error", func(t *testing.T) {
		q := url.Values{"labels_": {"foo"}}
		_, err := ParseHistoryQuery(1, &user.SignedInUser{}, q)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid label filter")
	})

	t.Run("labels_ without value returns error", func(t *testing.T) {
		q := url.Values{"labels_severity": {}}
		_, err := ParseHistoryQuery(1, &user.SignedInUser{}, q)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "missing value for label filter")
	})

	t.Run("matchers param supports all operators", func(t *testing.T) {
		q := url.Values{
			"matchers": {`{severity=~"crit.*",env!="dev",team="alerting",zone!~"us-.*"}`},
		}
		result, err := ParseHistoryQuery(1, &user.SignedInUser{}, q)
		require.NoError(t, err)
		require.Len(t, result.Labels, 4)

		byName := matchersByName(result.Labels)
		assert.Equal(t, labels.MatchRegexp, byName["severity"].Type)
		assert.Equal(t, "crit.*", byName["severity"].Value)
		assert.Equal(t, labels.MatchNotEqual, byName["env"].Type)
		assert.Equal(t, "dev", byName["env"].Value)
		assert.Equal(t, labels.MatchEqual, byName["team"].Type)
		assert.Equal(t, "alerting", byName["team"].Value)
		assert.Equal(t, labels.MatchNotRegexp, byName["zone"].Type)
		assert.Equal(t, "us-.*", byName["zone"].Value)
	})

	t.Run("matchers param can be specified multiple times", func(t *testing.T) {
		q := url.Values{
			"matchers": {`{severity="critical"}`, `{env!="dev"}`},
		}
		result, err := ParseHistoryQuery(1, &user.SignedInUser{}, q)
		require.NoError(t, err)
		require.Len(t, result.Labels, 2)
	})

	t.Run("labels_ and matchers params are merged", func(t *testing.T) {
		q := url.Values{
			"labels_severity": {"critical"},
			"matchers":        {`{env=~"prod.*"}`},
		}
		result, err := ParseHistoryQuery(1, &user.SignedInUser{}, q)
		require.NoError(t, err)
		require.Len(t, result.Labels, 2)

		byName := matchersByName(result.Labels)
		assert.Equal(t, labels.MatchEqual, byName["severity"].Type)
		assert.Equal(t, labels.MatchRegexp, byName["env"].Type)
	})

	t.Run("invalid regex in matchers returns error", func(t *testing.T) {
		q := url.Values{
			"matchers": {`{severity=~"[invalid"}`},
		}
		_, err := ParseHistoryQuery(1, &user.SignedInUser{}, q)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid matchers")
	})

	t.Run("invalid matchers syntax returns error", func(t *testing.T) {
		q := url.Values{
			"matchers": {"not_a_selector"},
		}
		_, err := ParseHistoryQuery(1, &user.SignedInUser{}, q)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid matchers")
	})

	t.Run("no labels produces nil matchers", func(t *testing.T) {
		q := url.Values{"ruleUID": {"abc123"}}
		result, err := ParseHistoryQuery(1, &user.SignedInUser{}, q)
		require.NoError(t, err)
		assert.Empty(t, result.Labels)
	})
}

// matchersByName indexes a Matchers slice by label name for easy lookup in tests.
func matchersByName(ms labels.Matchers) map[string]*labels.Matcher {
	out := make(map[string]*labels.Matcher, len(ms))
	for _, m := range ms {
		out[m.Name] = m
	}
	return out
}
