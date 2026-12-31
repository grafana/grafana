//go:build !arm

package sql

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"

	mysql "github.com/dolthub/go-mysql-server/sql"
	"github.com/dolthub/go-mysql-server/sql/expression/function/aggregation"
	"github.com/dolthub/go-mysql-server/sql/plan"
	"github.com/dolthub/go-mysql-server/sql/rowexec"
	"github.com/dolthub/go-mysql-server/sql/types"
)

// sequentialGroupByBuilder replaces the engine's grouped aggregation iterator.
// The stock one reads child rows and updates aggregates on separate goroutines,
// so two parts of one plan run concurrently. The engine does not guard all the
// state both parts can reach: a recursive CTE keeps its working rows on a plan
// node, and the session appends warnings without a lock. Running the two parts
// on one goroutine removes the only concurrency within a query.
type sequentialGroupByBuilder struct {
	base *rowexec.BaseBuilder
}

var _ mysql.NodeExecBuilder = (*sequentialGroupByBuilder)(nil)

// Build returns a nil iterator for nodes it does not handle, which makes the
// engine fall back to its own builder.
func (b *sequentialGroupByBuilder) Build(ctx *mysql.Context, n mysql.Node, row mysql.Row) (mysql.RowIter, error) {
	gb, ok := n.(*plan.GroupBy)
	if !ok || len(gb.GroupByExprs) == 0 {
		return nil, nil
	}

	child, err := b.base.Build(ctx, gb.Child, row)
	if err != nil {
		return nil, err
	}

	return &sequentialGroupByIter{
		selectedExprs: gb.SelectDeps,
		groupByExprs:  gb.GroupByExprs,
		child:         child,
	}, nil
}

type sequentialGroupByIter struct {
	selectedExprs []mysql.Expression
	groupByExprs  []mysql.Expression
	child         mysql.RowIter

	groups map[string][]mysql.AggregationBuffer
	// keys keeps groups in first-seen order, which is the order the stock iterator emits.
	keys []string
	pos  int

	keyBuf bytes.Buffer
}

func (i *sequentialGroupByIter) Next(ctx *mysql.Context) (mysql.Row, error) {
	if i.groups == nil {
		i.groups = make(map[string][]mysql.AggregationBuffer)
		if err := i.compute(ctx); err != nil {
			return nil, err
		}
	}

	if i.pos >= len(i.keys) {
		return nil, io.EOF
	}
	buffers := i.groups[i.keys[i.pos]]
	i.pos++

	row := make(mysql.Row, len(buffers))
	for j, b := range buffers {
		v, err := b.Eval(ctx)
		if err != nil {
			return nil, err
		}
		row[j] = v
	}
	return row, nil
}

func (i *sequentialGroupByIter) compute(ctx *mysql.Context) error {
	for {
		row, err := i.child.Next(ctx)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}

		key, err := i.groupingKey(ctx, row)
		if err != nil {
			return err
		}

		buffers, ok := i.groups[key]
		if !ok {
			buffers = make([]mysql.AggregationBuffer, 0, len(i.selectedExprs))
			// Registered before it is filled so Close disposes a partially built group.
			i.keys = append(i.keys, key)
			for _, e := range i.selectedExprs {
				b, err := newAggregationBuffer(e)
				if err != nil {
					i.groups[key] = buffers
					return err
				}
				buffers = append(buffers, b)
			}
			i.groups[key] = buffers
		}

		for _, b := range buffers {
			if err := b.Update(ctx, row); err != nil {
				return err
			}
		}
	}
}

// groupingKey encodes the grouping values the way the engine's row hash does,
// so rows fall into the same groups as with the stock iterator: strings by
// collation weight, numbers by value. The engine's hash package is not imported
// because the upstream module version that other workspace modules resolve
// does not have it.
func (i *sequentialGroupByIter) groupingKey(ctx *mysql.Context, row mysql.Row) (string, error) {
	i.keyBuf.Reset()
	for idx, e := range i.groupByExprs {
		if idx > 0 {
			i.keyBuf.WriteByte(0)
		}
		v, err := e.Eval(ctx, row)
		if err != nil {
			return "", err
		}
		if err := writeKeyValue(ctx, &i.keyBuf, e.Type(), v); err != nil {
			return "", err
		}
	}
	return i.keyBuf.String(), nil
}

func writeKeyValue(ctx *mysql.Context, buf *bytes.Buffer, typ mysql.Type, v any) error {
	if ext, ok := typ.(mysql.ExtendedType); ok {
		val, err := ext.SerializeValue(ctx, v)
		if err != nil {
			return err
		}
		buf.Write(val)
		return nil
	}

	v, err := mysql.UnwrapAny(ctx, v)
	if err != nil {
		return err
	}
	if v == nil {
		buf.WriteString("<nil>")
		return nil
	}

	if st, ok := typ.(types.StringType); ok {
		str, err := types.ConvertToString(ctx, v, st, nil)
		if err != nil {
			return err
		}
		return st.Collation().WriteWeightString(buf, str)
	}

	switch v := v.(type) {
	case float32:
		buf.WriteString(formatKeyFloat(float64(v), 32))
	case float64:
		buf.WriteString(formatKeyFloat(v, 64))
	case string:
		buf.WriteString(v)
	case []byte:
		buf.Write(v)
	default:
		fmt.Fprintf(buf, "%v", v)
	}
	return nil
}

func formatKeyFloat(f float64, bits int) string {
	s := strconv.FormatFloat(f, 'f', -1, bits)
	if s == "-0" {
		return "0"
	}
	return s
}

func (i *sequentialGroupByIter) Close(ctx *mysql.Context) error {
	for _, buffers := range i.groups {
		for _, b := range buffers {
			b.Dispose()
		}
	}
	i.groups = nil
	i.keys = nil
	return i.child.Close(ctx)
}

// A non-aggregate expression in a grouped select takes the first value of the group.
func newAggregationBuffer(e mysql.Expression) (mysql.AggregationBuffer, error) {
	if agg, ok := e.(mysql.Aggregation); ok {
		return agg.NewBuffer()
	}
	return aggregation.NewFirst(e).NewBuffer()
}
