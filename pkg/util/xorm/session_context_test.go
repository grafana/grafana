package xorm

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWithOperationContextPreservesSessionValuesAndRestoresContext(t *testing.T) {
	type key struct{}
	original := context.WithValue(t.Context(), key{}, "session")
	sess := &Session{ctx: original}
	op, cancel := context.WithTimeout(context.WithValue(t.Context(), key{}, "operation"), time.Hour)
	defer cancel()

	err := sess.WithOperationContext(op, func() error {
		require.Equal(t, "session", sess.ctx.Value(key{}))
		want, _ := op.Deadline()
		got, ok := sess.ctx.Deadline()
		require.True(t, ok)
		require.Equal(t, want, got)
		cancel()
		<-sess.ctx.Done()
		return sess.ctx.Err()
	})
	require.ErrorIs(t, err, context.Canceled)
	require.Same(t, original, sess.ctx)
	require.NoError(t, sess.ctx.Err())
}
