package xorm

import (
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"xorm.io/builder"

	_ "github.com/grafana/grafana/pkg/util/sqlite"
)

type tablesRaceInner struct {
	ID   int64 `xorm:"pk 'id'"`
	Name string
}

type tablesRaceOuter struct {
	ID    int64           `xorm:"pk 'id'"`
	Inner tablesRaceInner `xorm:"'inner_id'"`
}

// The race detector reports unsynchronized access to Engine.Tables, so this test
// only fails when it runs with -race.
func TestEngineTablesConcurrentMapping(t *testing.T) {
	newEngine := func(t *testing.T) *Engine {
		t.Helper()
		eng, err := NewEngine("sqlite3", ":memory:")
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, eng.Close()) })
		return eng
	}

	// mapNewTypes registers model types that the engine has not seen before, as the
	// first use of a model does.
	mapNewTypes := func(eng *Engine) {
		for i := 1; i <= 3000; i++ {
			st := reflect.StructOf([]reflect.StructField{
				{Name: "ID", Type: reflect.TypeFor[int64](), Tag: `xorm:"pk 'id'"`},
				{Name: "Pad", Type: reflect.ArrayOf(i, reflect.TypeFor[byte]()), Tag: `xorm:"-"`},
			})
			_, _ = eng.autoMapType(reflect.New(st).Elem())
		}
	}

	run := func(eng *Engine, read func()) {
		var done atomic.Bool
		var wg sync.WaitGroup
		wg.Go(func() {
			defer done.Store(true)
			mapNewTypes(eng)
		})
		wg.Go(func() {
			for !done.Load() {
				read()
			}
		})
		wg.Wait()
	}

	bean := &tablesRaceOuter{ID: 1, Inner: tablesRaceInner{ID: 5}}

	t.Run("buildConds", func(t *testing.T) {
		eng := newEngine(t)
		table, err := eng.autoMapType(reflect.ValueOf(*bean))
		require.NoError(t, err)

		buildConds := func() (builder.Cond, error) {
			return eng.buildConds(table, bean, true, true, false, true, false, false, false, nil, "t", "", false)
		}
		cond, err := buildConds()
		require.NoError(t, err)
		sql, args, err := builder.ToSQL(cond)
		require.NoError(t, err)
		require.Contains(t, sql, "inner_id")
		require.Contains(t, args, int64(5))

		run(eng, func() { _, _ = buildConds() })
	})

	t.Run("buildUpdates", func(t *testing.T) {
		eng := newEngine(t)
		table, err := eng.autoMapType(reflect.ValueOf(*bean))
		require.NoError(t, err)

		session := eng.NewSession()
		t.Cleanup(session.Close)
		session.statement.RefTable = table

		buildUpdates := func() ([]string, []any) {
			return session.statement.buildUpdates(bean, true, true, false, true, true)
		}
		cols, args := buildUpdates()
		require.Contains(t, cols, eng.Quote("inner_id")+" = ?")
		require.Contains(t, args, int64(5))

		run(eng, func() { _, _ = buildUpdates() })
	})
}
