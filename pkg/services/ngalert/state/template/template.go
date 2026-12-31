package template

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/timestamp"
	"github.com/prometheus/prometheus/promql"
	"github.com/prometheus/prometheus/template"

	"github.com/grafana/grafana/pkg/services/ngalert/eval"
)

type Labels map[string]string

// String returns the labels as k=v, comma separated, in increasing order.
func (l Labels) String() string {
	sorted := make([]string, 0, len(l))
	for k := range l {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	b := strings.Builder{}
	for i, k := range sorted {
		b.WriteString(k)
		b.WriteString("=")
		b.WriteString(l[k])
		if i < len(l)-1 {
			b.WriteString(", ")
		}
	}
	return b.String()
}

// Value contains the labels and value of a Reduce, Math or Threshold
// expression for a series.
type Value struct {
	Labels           Labels
	Value            float64
	stringValue      *string
	isDatasourceNode bool
}

func (v Value) String() string {
	if v.stringValue != nil {
		return *v.stringValue
	}
	return strconv.FormatFloat(v.Value, 'f', -1, 64)
}

func NewValues(captures map[string]eval.NumberValueCapture) map[string]Value {
	values := make(map[string]Value)
	for refID, capture := range captures {
		var f float64
		// A RefID might be missing a value if there was no data or an error.
		// If that is the case, use "not a number". We don't use 0, or -1, as
		// either of those are possible values for a RefID.
		if capture.Value != nil {
			f = *capture.Value
		} else {
			f = math.NaN()
		}
		values[refID] = Value{
			Labels:           Labels(capture.Labels),
			Value:            f,
			stringValue:      capture.StringValue,
			isDatasourceNode: capture.IsDatasourceNode,
		}
	}
	return values
}

type Data struct {
	Labels Labels
	Values map[string]Value

	// Value is the .Value and $value variables in templates.
	// For single datasource queries, this will be the numeric value of the query (float64).
	// For multiple datasource queries, this will be the evaluation string (string).
	Value any
}

func NewData(labels map[string]string, res eval.Result) Data {
	values := NewValues(res.Values)

	// By default, use the evaluation string as the Value
	var value any = res.EvaluationString

	// If there's exactly one datasource node, use its numeric value instead
	// This makes the $value variable compatible with Prometheus templating
	// where $value holds the numeric value of the alert query
	datasourceNodeCount := 0
	var datasourceNodeValue Value
	for _, v := range values {
		// A string query only carries annotation text. It must not replace
		// the numeric value that templates read through $value.
		if v.isDatasourceNode && v.stringValue == nil {
			datasourceNodeCount++
			if datasourceNodeCount > 1 {
				// Multiple datasource nodes found, we'll use the evaluation string
				break
			}
			datasourceNodeValue = v
		}
	}

	if datasourceNodeCount == 1 {
		value = datasourceNodeValue.Value
	}

	return Data{
		Labels: labels,
		Values: values,
		Value:  value,
	}
}

// ExpandError is an error containing the template and the error that occurred
// while expanding it.
type ExpandError struct {
	Tmpl string
	Err  error
}

func (e ExpandError) Error() string {
	return fmt.Sprintf("failed to expand template '%s': %s", e.Tmpl, e.Err)
}

func Expand(ctx context.Context, name, tmpl string, data Data, externalURL *url.URL, evaluatedAt time.Time) (string, error) {
	if !strings.Contains(tmpl, "{{") { // If it is not a template, skip expanding it.
		return tmpl, nil
	}

	// add __alert_ to avoid possible conflicts with other templates
	name = "__alert_" + name
	// add variables for the labels and values to the beginning of the template
	tmpl = "{{- $labels := .Labels -}}{{- $values := .Values -}}{{- $value := .Value -}}" + tmpl
	// ctx and queryFunc are no-ops as `query()` is not supported in Grafana
	queryFunc := func(context.Context, string, time.Time) (promql.Vector, error) {
		return nil, nil
	}
	tm := model.Time(timestamp.FromTime(evaluatedAt))
	// Use missingkey=invalid so missing data shows <no value> instead of the type's default value
	options := []string{"missingkey=invalid"}

	expander := template.NewTemplateExpander(ctx, tmpl, name, data, tm, queryFunc, externalURL, options)
	expander.Funcs(defaultFuncs)

	result, err := expander.Expand()
	if err != nil {
		return "", ExpandError{Tmpl: tmpl, Err: err}
	}

	// We need to replace <no value> with [no value] as some integrations think <no value> is invalid HTML. For example,
	// Telegram in HTML mode rejects messages with unsupported tags.
	result = strings.ReplaceAll(result, "<no value>", "[no value]")
	return result, nil
}
