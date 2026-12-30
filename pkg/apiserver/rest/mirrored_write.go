package rest

import "context"

type mirroredUpdateKey struct{}

type mirroredCreateKey struct{}

// WithMirroredUpdate marks ctx as a dual writer copying an update that legacy storage already accepted
// to unified storage, or simulating one on a dry run that legacy only prepared.
func WithMirroredUpdate(ctx context.Context) context.Context {
	return context.WithValue(ctx, mirroredUpdateKey{}, true)
}

// IsMirroredUpdate reports whether ctx carries a dual writer's copy of an update legacy storage
// already accepted. Legacy is the source of truth then, so checks on the copy should not reject it.
func IsMirroredUpdate(ctx context.Context) bool {
	mirrored, _ := ctx.Value(mirroredUpdateKey{}).(bool)
	return mirrored
}

// WithMirroredCreate marks ctx as a dual writer copying a create that legacy storage already accepted
// to unified storage.
func WithMirroredCreate(ctx context.Context) context.Context {
	return context.WithValue(ctx, mirroredCreateKey{}, true)
}

// IsMirroredCreate reports whether ctx carries a dual writer's copy of a create legacy storage already
// accepted. It is kept apart from IsMirroredUpdate, which some admission checks rely on for updates only.
func IsMirroredCreate(ctx context.Context) bool {
	mirrored, _ := ctx.Value(mirroredCreateKey{}).(bool)
	return mirrored
}
