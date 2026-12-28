package folders

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// wakeRecorder records each folder it is woken for.
type wakeRecorder struct {
	mu    sync.Mutex
	woken []string
}

func (r *wakeRecorder) wake(namespace, name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.woken = append(r.woken, namespace+"/"+name)
}

func (r *wakeRecorder) got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.woken...)
}

func TestCascadeWaker(t *testing.T) {
	t.Run("wakes nothing without a target", func(t *testing.T) {
		var nilWaker *CascadeWaker
		require.NotPanics(t, func() { nilWaker.Wake("default", "a") })
		require.NotPanics(t, func() { (&CascadeWaker{}).Wake("default", "a") })
	})

	t.Run("wakes the registered target until it unregisters", func(t *testing.T) {
		w := &CascadeWaker{}
		r := &wakeRecorder{}
		unregister := w.Register(r.wake)
		w.Wake("default", "a")
		unregister()
		w.Wake("default", "b")
		require.Equal(t, []string{"default/a"}, r.got())
	})

	t.Run("a stale unregister keeps the newer target", func(t *testing.T) {
		w := &CascadeWaker{}
		older, newer := &wakeRecorder{}, &wakeRecorder{}
		unregisterOlder := w.Register(older.wake)
		w.Register(newer.wake)
		unregisterOlder()
		w.Wake("default", "a")
		require.Empty(t, older.got())
		require.Equal(t, []string{"default/a"}, newer.got())
	})

	t.Run("is safe for concurrent use", func(t *testing.T) {
		w := &CascadeWaker{}
		r := &wakeRecorder{}
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for range 100 {
					w.Register(r.wake)()
				}
			})
			wg.Go(func() {
				for range 100 {
					w.Wake("default", "a")
				}
			})
		}
		wg.Wait()
	})
}
