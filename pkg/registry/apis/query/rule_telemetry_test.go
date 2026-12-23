package query

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/components/simplejson"
	"github.com/grafana/grafana/pkg/infra/log/logtest"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

func TestDescribeRuleQuery(t *testing.T) {
	prom := simplejson.MustJson([]byte(`{"datasource":{"uid":"p","type":"prometheus"},"instant":true,"expr":"a * on (job) group_left b"}`))
	otherProm := simplejson.MustJson([]byte(`{"datasource":{"uid":"p2","type":"prometheus"},"instant":true}`))
	both := simplejson.MustJson([]byte(`{"datasource":{"uid":"p","type":"prometheus"},"instant":true,"range":true}`))
	defaultProm := simplejson.MustJson([]byte(`{"datasource":{"uid":"p","type":"prometheus"}}`))
	loki := simplejson.MustJson([]byte(`{"datasource":{"uid":"l","type":"loki"},"queryType":"instant"}`))
	logRange := simplejson.MustJson([]byte(`{"datasource":{"uid":"l","type":"loki"},"queryType":"range"}`))
	other := simplejson.MustJson([]byte(`{"datasource":{"uid":"foo","type":"custom-plugin"},"type":"math","queryType":"untrusted"}`))
	reduce := simplejson.MustJson([]byte(`{"datasource":{"uid":"-100"},"type":"reduce"}`))
	threshold := simplejson.MustJson([]byte(`{"datasource":{"uid":"__expr__"},"type":"threshold"}`))
	unknown := simplejson.MustJson([]byte(`{"datasource":"__expr__","type":"untrusted-type"}`))

	for _, tc := range []struct {
		name    string
		queries []*simplejson.Json
		want    ruleQueryShape
	}{
		{"PromQL join", []*simplejson.Json{prom}, ruleQueryShape{1, 1, 0, "prometheus", "instant"}},
		{"default range", []*simplejson.Json{defaultProm}, ruleQueryShape{1, 1, 0, "prometheus", "range"}},
		{"both flags", []*simplejson.Json{both}, ruleQueryShape{1, 1, 0, "prometheus", "mixed"}},
		{"plugin with a type field", []*simplejson.Json{other}, ruleQueryShape{1, 1, 0, "other", "other"}},
		{"same datasource twice", []*simplejson.Json{prom, prom}, ruleQueryShape{1, 2, 0, "prometheus", "instant"}},
		{"two Prometheus instances", []*simplejson.Json{prom, otherProm}, ruleQueryShape{2, 2, 0, "prometheus", "instant"}},
		{"different query types", []*simplejson.Json{loki, logRange}, ruleQueryShape{1, 2, 0, "loki", "mixed"}},
		{"different datasource types", []*simplejson.Json{prom, loki}, ruleQueryShape{2, 2, 0, "mixed", "instant"}},
		{"same expression twice", []*simplejson.Json{reduce, prom, reduce}, ruleQueryShape{1, 1, 2, "prometheus", "instant"}},
		{"multiple commands", []*simplejson.Json{other, reduce, threshold, prom}, ruleQueryShape{2, 2, 2, "mixed", "mixed"}},
		{"expression only", []*simplejson.Json{unknown}, ruleQueryShape{0, 0, 1, "none", "other"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, describeRuleQuery(tc.queries))
		})
	}
}

func TestRuleCountBuckets(t *testing.T) {
	require.Equal(t, "0", countBucket(0, 5))
	require.Equal(t, "2", countBucket(2, 3))
	require.Equal(t, "3+", countBucket(3, 3))
	require.Equal(t, "4", countBucket(4, 5))
	require.Equal(t, "5+", countBucket(5, 5))
	require.Equal(t, "5+", countBucket(100, 5))
}

func TestRuleLogSample(t *testing.T) {
	queries := []*simplejson.Json{
		simplejson.MustJson([]byte(`{"datasource":{"uid":"private","type":"prometheus"},"instant":true,"expr":"private"}`)),
		simplejson.MustJson([]byte(`{"datasource":{"uid":"private2","type":"private-plugin"},"queryType":"private"}`)),
		simplejson.MustJson([]byte(`{"datasource":{"uid":"__expr__"},"type":"reduce","reducer":"mean"}`)),
		simplejson.MustJson([]byte(`{"datasource":{"uid":"-100"},"type":"reduce","reducer":"private"}`)),
		simplejson.MustJson([]byte(`{"datasource":{"uid":"__expr__"},"type":"math","expression":"private"}`)),
		simplejson.MustJson([]byte(`{"datasource":{"uid":"__expr__"},"type":"private"}`)),
	}
	logger := &logtest.Fake{}
	describeRuleQuery(queries).logSample(logger, models.RuleTypeRecording, queries, time.Now())
	require.Equal(t, 1, logger.InfoLogs.Calls)
	require.Equal(t, "Rule query shape", logger.InfoLogs.Message)
	logFields := func() map[string]any {
		fields := make(map[string]any)
		ctx := logger.InfoLogs.Ctx
		for i := 0; i < len(ctx); i += 2 {
			fields[ctx[i].(string)] = ctx[i+1]
		}
		return fields
	}
	fields := logFields()
	require.GreaterOrEqual(t, fields["duration_ms"].(int64), int64(0))
	delete(fields, "duration_ms")
	require.Equal(t, map[string]any{
		"rule_type": "recording", "datasource_count": 2, "query_count": 2, "expression_count": 4,
		"datasource_types": "prometheus,other", "query_types": "instant,other",
		"expressions": "reduce,reduce,math,unknown", "reducers": "mean,unknown",
		"truncated": false,
	}, fields)

	for len(queries) <= maxLoggedNodes {
		queries = append(queries, queries[0])
	}
	describeRuleQuery(queries).logSample(logger, models.RuleTypeRecording, queries, time.Now())
	fields = logFields()
	require.Equal(t, len(queries)-4, fields["query_count"], "counts remain exact")
	require.Len(t, strings.Split(fields["datasource_types"].(string), ","), maxLoggedNodes-4)
	require.Equal(t, true, fields["truncated"])
}
