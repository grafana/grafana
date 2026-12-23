package query

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/grafana/pkg/components/simplejson"
	"github.com/grafana/grafana/pkg/expr"
	"github.com/grafana/grafana/pkg/expr/mathexp"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

const (
	ruleLogSampleInterval = 10_000
	maxLoggedNodes        = 20
)

type ruleQueryShape struct {
	datasourceCount, queryCount, expressionCount int
	datasourceType, queryType                    string
}

// Count each input, even if hidden, but count a datasource UID only once.
// A PromQL join is one query. Only explicit Grafana nodes count as expressions.
func describeRuleQuery(queries []*simplejson.Json) ruleQueryShape {
	shape := ruleQueryShape{datasourceType: "none", queryType: "other"}
	seen := make(map[string]struct{})
	for _, q := range queries {
		uid := datasourceUID(q.Get("datasource"))
		if expr.NodeTypeFromDatasourceUID(uid) != expr.TypeDatasourceNode {
			shape.expressionCount++
			continue
		}
		if uid != "" {
			seen[uid] = struct{}{}
		}
		dsType, queryType := ruleInputTypes(q)
		if shape.queryCount == 0 {
			shape.datasourceType, shape.queryType = dsType, queryType
		} else {
			if shape.datasourceType != dsType {
				shape.datasourceType = "mixed"
			}
			if shape.queryType != queryType {
				shape.queryType = "mixed"
			}
		}
		shape.queryCount++
	}
	shape.datasourceCount = len(seen)
	return shape
}

func datasourceUID(ds *simplejson.Json) string {
	if uid := ds.Get("uid").MustString(); uid != "" {
		return uid
	}
	return ds.MustString() // legacy string datasource
}

// Only expose recognized types, never arbitrary strings from the query model.
func ruleInputTypes(q *simplejson.Json) (string, string) {
	ds := q.Get("datasource").Get("type").MustString()
	switch ds {
	case datasources.DS_PROMETHEUS:
		instant, ranged := q.Get("instant").MustBool(), q.Get("range").MustBool()
		switch {
		case instant && ranged:
			return ds, "mixed"
		case instant:
			return ds, "instant"
		default:
			// The Prometheus datasource defaults to range when both flags are false.
			return ds, "range"
		}
	case datasources.DS_LOKI:
		switch q.Get("queryType").MustString() {
		case "instant":
			return ds, "instant"
		case "range":
			return ds, "range"
		}
	default:
		return "other", "other"
	}
	return ds, "other"
}

func countBucket(n, limit int) string {
	if n >= limit {
		return strconv.Itoa(limit) + "+"
	}
	return strconv.Itoa(n)
}

// Only sampled requests pay for building lists. Use the base logger to avoid
// attaching rule or tenant identifiers from the request logger.
func (s ruleQueryShape) logSample(logger log.Logger, ruleType models.RuleType, queries []*simplejson.Json, start time.Time) {
	elapsed := time.Since(start)
	var dsTypes, queryTypes, expressions, reducers []string
	for _, q := range queries[:min(len(queries), maxLoggedNodes)] {
		node := expr.NodeTypeFromDatasourceUID(datasourceUID(q.Get("datasource")))
		if node == expr.TypeDatasourceNode {
			ds, qt := ruleInputTypes(q)
			dsTypes = append(dsTypes, ds)
			queryTypes = append(queryTypes, qt)
			continue
		}

		cmd := expr.TypeUnknown
		if node == expr.TypeCMDNode {
			cmd, _ = expr.GetExpressionCommandType(q.MustMap())
		}
		expressions = append(expressions, cmd.String())
		if cmd == expr.TypeReduce {
			reducer := q.Get("reducer").MustString()
			if !slices.Contains(mathexp.GetSupportedReduceFuncs(), mathexp.ReducerID(reducer)) {
				reducer = "unknown"
			}
			reducers = append(reducers, reducer)
		}
	}
	logger.Info("Rule query shape",
		"rule_type", string(ruleType), "datasource_count", s.datasourceCount,
		"query_count", s.queryCount, "expression_count", s.expressionCount,
		"datasource_types", strings.Join(dsTypes, ","), "query_types", strings.Join(queryTypes, ","),
		"expressions", strings.Join(expressions, ","), "reducers", strings.Join(reducers, ","),
		"truncated", len(queries) > maxLoggedNodes, "duration_ms", elapsed.Milliseconds())
}
