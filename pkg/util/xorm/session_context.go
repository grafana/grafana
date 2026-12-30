// Copyright 2019 The Xorm Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package xorm

import "context"

// Context sets the context on this session
func (session *Session) Context(ctx context.Context) *Session {
	session.ctx = ctx
	return session
}

// WithOperationContext applies an operation's deadline and cancellation to a borrowed
// session without replacing its values (such as the SQL proxy's tenant identity).
func (session *Session) WithOperationContext(op context.Context, fn func() error) error {
	if err := op.Err(); err != nil {
		return err
	}
	if op.Done() == nil {
		return fn()
	}
	original := session.ctx
	var cancel context.CancelFunc
	if deadline, ok := op.Deadline(); ok {
		session.ctx, cancel = context.WithDeadline(original, deadline)
	} else {
		session.ctx, cancel = context.WithCancel(original)
	}
	stop := context.AfterFunc(op, cancel)
	defer func() {
		stop()
		cancel()
		session.ctx = original
	}()
	err := fn()
	if op.Err() != nil {
		return op.Err()
	}
	return err
}

// PingContext test if database is ok
func (session *Session) PingContext(ctx context.Context) error {
	if session.isAutoClose {
		defer session.Close()
	}

	session.engine.logger.Infof("PING DATABASE %v", session.engine.DriverName())
	return session.DB().PingContext(ctx)
}
