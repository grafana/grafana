package folders

import "sync"

// CascadeWaker hands a folder this server just marked terminating to a cascade controller running in
// the same process, so the controller does not wait for its event source to report the delete. With no
// controller registered, as when it is disabled or not started yet, a wake does nothing.
type CascadeWaker struct {
	mu     sync.RWMutex
	wake   func(namespace, name string)
	serial uint64
}

// Register makes wake the target of later wakes, replacing any earlier target. The returned func
// removes it, unless a newer target has replaced it since.
func (w *CascadeWaker) Register(wake func(namespace, name string)) (unregister func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.serial++
	serial := w.serial
	w.wake = wake
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.serial == serial {
			w.wake = nil
		}
	}
}

// Wake reconciles the folder in the registered controller, if there is one. It is safe on a nil
// CascadeWaker.
func (w *CascadeWaker) Wake(namespace, name string) {
	if w == nil {
		return
	}
	w.mu.RLock()
	wake := w.wake
	w.mu.RUnlock()
	if wake != nil {
		wake(namespace, name)
	}
}
