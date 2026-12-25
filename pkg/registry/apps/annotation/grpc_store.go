package annotation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	annotationv1beta1 "github.com/grafana/grafana/apps/annotation/pkg/apis/annotation/v1beta1"
	storev1 "github.com/grafana/grafana/pkg/registry/apps/annotation/storepb/v1"
)

// storeGRPC provides a gRPC client implementation of the Store,
// LifecycleManager, and TagProvider interfaces
type storeGRPC struct {
	client       storev1.AnnotationStoreClient
	conn         *grpc.ClientConn
	retentionTTL time.Duration
}

var _ Store = (*storeGRPC)(nil)
var _ LifecycleManager = (*storeGRPC)(nil)
var _ TagProvider = (*storeGRPC)(nil)

// NewStoreGRPC creates a new gRPC-based annotation store client
func NewStoreGRPC(conn *grpc.ClientConn, retentionTTL time.Duration) *storeGRPC {
	return &storeGRPC{
		client:       storev1.NewAnnotationStoreClient(conn),
		conn:         conn,
		retentionTTL: retentionTTL,
	}
}

// Close shuts down the underlying gRPC connection
func (s *storeGRPC) Close() error {
	if s.conn == nil {
		return nil
	}
	return s.conn.Close()
}

func (s *storeGRPC) Get(ctx context.Context, namespace, name string) (*annotationv1beta1.Annotation, error) {
	req := &storev1.GetRequest{
		Namespace: namespace,
		Name:      name,
	}

	resp, err := s.client.Get(ctx, req)
	if err != nil {
		return nil, mapGRPCError(err)
	}

	return fromProtoAnnotation(resp.Annotation), nil
}

func (s *storeGRPC) List(ctx context.Context, namespace string, opts ListOptions) (*AnnotationList, error) {
	req := &storev1.ListRequest{
		Namespace: namespace,
		Options:   toProtoListOptions(opts),
	}

	resp, err := s.client.List(ctx, req)
	if err != nil {
		return nil, mapGRPCError(err)
	}

	items := make([]annotationv1beta1.Annotation, 0, len(resp.Items))
	for _, protoAnno := range resp.Items {
		items = append(items, *fromProtoAnnotation(protoAnno))
	}

	return &AnnotationList{
		Items:    items,
		Continue: resp.Continue,
	}, nil
}

func (s *storeGRPC) Create(ctx context.Context, anno *annotationv1beta1.Annotation) (*annotationv1beta1.Annotation, error) {
	req := &storev1.CreateRequest{
		Annotation: toProtoAnnotation(anno),
	}

	resp, err := s.client.Create(ctx, req)
	if err != nil {
		return nil, mapGRPCError(err)
	}

	return fromProtoAnnotation(resp.Annotation), nil
}

func (s *storeGRPC) Update(ctx context.Context, anno *annotationv1beta1.Annotation) (*annotationv1beta1.Annotation, error) {
	req := &storev1.UpdateRequest{
		Annotation: toProtoAnnotation(anno),
	}

	resp, err := s.client.Update(ctx, req)
	if err != nil {
		return nil, mapGRPCError(err)
	}

	return fromProtoAnnotation(resp.Annotation), nil
}

func (s *storeGRPC) Delete(ctx context.Context, namespace, name string) error {
	req := &storev1.DeleteRequest{
		Namespace: namespace,
		Name:      name,
	}

	_, err := s.client.Delete(ctx, req)
	if err != nil {
		return mapGRPCError(err)
	}

	return nil
}

func (s *storeGRPC) Cleanup(ctx context.Context) (int64, error) {
	if s.retentionTTL <= 0 {
		return 0, nil
	}
	req := &storev1.CleanupRequest{
		BeforeMs: time.Now().UTC().Add(-s.retentionTTL).UnixMilli(),
	}

	resp, err := s.client.Cleanup(ctx, req)
	if err != nil {
		return 0, mapGRPCError(err)
	}

	return resp.DeletedCount, nil
}

func (s *storeGRPC) ListTags(ctx context.Context, namespace string, opts TagListOptions) ([]Tag, error) {
	req := &storev1.ListTagsRequest{
		Namespace: namespace,
		Options:   toProtoTagListOptions(opts),
	}

	resp, err := s.client.ListTags(ctx, req)
	if err != nil {
		return nil, mapGRPCError(err)
	}

	tags := make([]Tag, 0, len(resp.Tags))
	for _, protoTag := range resp.Tags {
		tags = append(tags, Tag{
			Name:  protoTag.Name,
			Count: protoTag.Count,
		})
	}

	return tags, nil
}

// toProtoListOptions converts ListOptions to proto ListOptions
func toProtoListOptions(opts ListOptions) *storev1.ListOptions {
	return &storev1.ListOptions{
		DashboardUid:   opts.DashboardUID,
		PanelId:        opts.PanelID,
		From:           opts.From,
		To:             opts.To,
		Limit:          opts.Limit,
		Continue:       opts.Continue,
		Tags:           opts.Tags,
		TagsMatchAny:   opts.TagsMatchAny,
		Scopes:         opts.Scopes,
		ScopesMatchAny: opts.ScopesMatchAny,
		CreatedBy:      opts.CreatedBy,
		Deleted:        storev1.DeletedFilter(opts.Deleted),
	}
}

// fromProtoListOptions converts proto ListOptions to internal ListOptions
func fromProtoListOptions(opts *storev1.ListOptions) ListOptions {
	if opts == nil {
		return ListOptions{}
	}

	return ListOptions{
		DashboardUID:   opts.DashboardUid,
		PanelID:        opts.PanelId,
		From:           opts.From,
		To:             opts.To,
		Limit:          opts.Limit,
		Continue:       opts.Continue,
		Tags:           opts.Tags,
		TagsMatchAny:   opts.TagsMatchAny,
		Scopes:         opts.Scopes,
		ScopesMatchAny: opts.ScopesMatchAny,
		CreatedBy:      opts.CreatedBy,
		Deleted:        DeletedFilter(opts.Deleted),
	}
}

// toProtoTagListOptions converts TagListOptions to proto TagListOptions
func toProtoTagListOptions(opts TagListOptions) *storev1.TagListOptions {
	return &storev1.TagListOptions{
		Prefix:   opts.Prefix,
		Contains: opts.Contains,
		Limit:    int32(opts.Limit),
	}
}

// fromProtoTagListOptions converts proto TagListOptions to internal TagListOptions
func fromProtoTagListOptions(opts *storev1.TagListOptions) TagListOptions {
	if opts == nil {
		return TagListOptions{}
	}

	return TagListOptions{
		Prefix:   opts.Prefix,
		Contains: opts.Contains,
		Limit:    int(opts.Limit),
	}
}

// mapGRPCError maps gRPC errors to appropriate application errors
func mapGRPCError(err error) error {
	if err == nil {
		return nil
	}

	st, ok := status.FromError(err)
	if !ok {
		return err
	}

	switch st.Code() {
	case codes.Canceled:
		// Wrap the sentinel so the caller still sees a cancellation: the code itself
		// does not survive, and a 500 here would count a client disconnect as a
		// server error.
		return fmt.Errorf("%w: %s", context.Canceled, st.Message())
	case codes.NotFound:
		return fmt.Errorf("%w: %s", ErrNotFound, st.Message())
	case codes.AlreadyExists:
		return fmt.Errorf("%w: %s", ErrAlreadyExists, st.Message())
	case codes.InvalidArgument:
		return fmt.Errorf("%w: %s", ErrInvalidInput, st.Message())
	default:
		return fmt.Errorf("grpc error: %s", st.Message())
	}
}

// mapToGRPCStatus maps application errors to gRPC status codes
func mapToGRPCStatus(err error) error {
	if err == nil {
		return nil
	}

	switch {
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, err.Error())
	case errors.Is(err, ErrNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, ErrAlreadyExists):
		return status.Error(codes.AlreadyExists, err.Error())
	case errors.Is(err, ErrInvalidInput):
		return status.Error(codes.InvalidArgument, err.Error())
	}

	return status.Error(codes.Internal, err.Error())
}

// toProtoAnnotation converts a v1beta1.Annotation to proto Annotation
func toProtoAnnotation(anno *annotationv1beta1.Annotation) *storev1.Annotation {
	if anno == nil {
		return nil
	}

	protoAnno := &storev1.Annotation{
		Name:      anno.Name,
		Namespace: anno.Namespace,
		CreatedBy: anno.GetCreatedBy(),
		Spec: &storev1.AnnotationSpec{
			Text:   anno.Spec.Text,
			Time:   anno.Spec.Time,
			Tags:   anno.Spec.Tags,
			Scopes: anno.Spec.Scopes,
		},
	}

	// Set optional fields
	if anno.Spec.TimeEnd != nil {
		protoAnno.Spec.TimeEnd = anno.Spec.TimeEnd
	}
	if anno.Spec.DashboardUID != nil {
		protoAnno.Spec.DashboardUid = anno.Spec.DashboardUID
	}
	if anno.Spec.PanelID != nil {
		protoAnno.Spec.PanelId = anno.Spec.PanelID
	}
	if anno.DeletionTimestamp != nil {
		deletedAt := anno.DeletionTimestamp.UnixMilli()
		protoAnno.DeletedAt = &deletedAt
	}

	return protoAnno
}

// fromProtoAnnotation converts a proto Annotation to v1beta1.Annotation
func fromProtoAnnotation(protoAnno *storev1.Annotation) *annotationv1beta1.Annotation {
	if protoAnno == nil {
		return nil
	}

	anno := &annotationv1beta1.Annotation{
		ObjectMeta: metav1.ObjectMeta{
			Name:      protoAnno.Name,
			Namespace: protoAnno.Namespace,
			UID:       types.UID(protoAnno.Name),
		},
	}

	if protoAnno.CreatedBy != "" {
		anno.SetCreatedBy(protoAnno.CreatedBy)
	}

	if protoAnno.DeletedAt != nil {
		ts := metav1.NewTime(time.UnixMilli(*protoAnno.DeletedAt))
		anno.DeletionTimestamp = &ts
	}

	if protoAnno.Spec != nil {
		anno.Spec = annotationv1beta1.AnnotationSpec{
			Text:   protoAnno.Spec.Text,
			Time:   protoAnno.Spec.Time,
			Tags:   protoAnno.Spec.Tags,
			Scopes: protoAnno.Spec.Scopes,
		}

		// Set optional fields
		if protoAnno.Spec.TimeEnd != nil {
			anno.Spec.TimeEnd = protoAnno.Spec.TimeEnd
		}
		if protoAnno.Spec.DashboardUid != nil {
			anno.Spec.DashboardUID = protoAnno.Spec.DashboardUid
		}
		if protoAnno.Spec.PanelId != nil {
			anno.Spec.PanelID = protoAnno.Spec.PanelId
		}
	}

	return anno
}
