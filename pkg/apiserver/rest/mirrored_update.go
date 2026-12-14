package rest

import "context"

type mirroredUpdateKey struct{}

// WithMirroredUpdate marks ctx as a dual writer copying an update that legacy storage already accepted
// to unified storage.
func WithMirroredUpdate(ctx context.Context) context.Context {
	return context.WithValue(ctx, mirroredUpdateKey{}, true)
}

// IsMirroredUpdate reports whether ctx carries a dual writer's copy of an update legacy storage
// already accepted. Legacy is the source of truth then, so checks on the copy should not reject it.
func IsMirroredUpdate(ctx context.Context) bool {
	mirrored, _ := ctx.Value(mirroredUpdateKey{}).(bool)
	return mirrored
}
