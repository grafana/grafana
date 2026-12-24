package quotas

import (
	"errors"
	"testing"
)

func TestTemporaryFolderAllowance(t *testing.T) {
	q := NewInMemoryQuotaTracker(2, 2)
	failed := errors.New("move failed")
	err := WithTemporaryAllowance(q, 1, func() error {
		if !q.TryAcquire() || q.TryAcquire() {
			t.Fatal("expected exactly one temporary slot")
		}
		return failed
	})
	if err != failed || q.TryAcquire() {
		t.Fatal("failed move must remain charged")
	}
	q.Release()
	if q.TryAcquire() {
		t.Fatal("source deletion leaked capacity")
	}
	q.Release()
	if !q.TryAcquire() || q.TryAcquire() {
		t.Fatal("normal quota was not restored")
	}
}
