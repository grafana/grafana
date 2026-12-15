package annotation

import (
	"k8s.io/apimachinery/pkg/conversion"
	"k8s.io/apimachinery/pkg/runtime"

	annotationV0 "github.com/grafana/grafana/apps/annotation/pkg/apis/annotation/v0alpha1"
	annotationv1beta1 "github.com/grafana/grafana/apps/annotation/pkg/apis/annotation/v1beta1"
)

// AddToScheme replaces the SDK's conversions, which miss lists and fail on objects without a TypeMeta.
func (a *AppInstaller) AddToScheme(scheme *runtime.Scheme) error {
	if err := a.AppInstaller.AddToScheme(scheme); err != nil {
		return err
	}
	return registerConversions(scheme)
}

var v0alpha1GVK = annotationV0.AnnotationKind().GroupVersionKind()

func registerConversions(scheme *runtime.Scheme) error {
	for _, c := range []struct {
		src, dst any
		fn       conversion.ConversionFunc
	}{
		{(*annotationV0.Annotation)(nil), (*annotationv1beta1.Annotation)(nil), func(in, out any, _ conversion.Scope) error {
			*out.(*annotationv1beta1.Annotation) = toV1beta1(in.(*annotationV0.Annotation))
			return nil
		}},
		{(*annotationv1beta1.Annotation)(nil), (*annotationV0.Annotation)(nil), func(in, out any, _ conversion.Scope) error {
			*out.(*annotationV0.Annotation) = toV0alpha1(in.(*annotationv1beta1.Annotation))
			return nil
		}},
		{(*annotationV0.AnnotationList)(nil), (*annotationv1beta1.AnnotationList)(nil), func(in, out any, _ conversion.Scope) error {
			src, dst := in.(*annotationV0.AnnotationList), out.(*annotationv1beta1.AnnotationList)
			dst.ListMeta = src.ListMeta
			dst.Items = itemsToV1beta1(src.Items)
			return nil
		}},
		{(*annotationv1beta1.AnnotationList)(nil), (*annotationV0.AnnotationList)(nil), func(in, out any, _ conversion.Scope) error {
			src, dst := in.(*annotationv1beta1.AnnotationList), out.(*annotationV0.AnnotationList)
			dst.ListMeta = src.ListMeta
			dst.Items = itemsToV0alpha1(src.Items)
			return nil
		}},
	} {
		if err := scheme.AddConversionFunc(c.src, c.dst, c.fn); err != nil {
			return err
		}
	}
	return nil
}

func toVersion(anno *annotationv1beta1.Annotation, version string) runtime.Object {
	if version != annotationV0.APIVersion {
		return anno
	}
	out := toV0alpha1(anno)
	out.SetGroupVersionKind(v0alpha1GVK)
	return &out
}

func listToVersion(list *annotationv1beta1.AnnotationList, version string) runtime.Object {
	if version != annotationV0.APIVersion {
		return list
	}
	return &annotationV0.AnnotationList{ListMeta: list.ListMeta, Items: itemsToV0alpha1(list.Items)}
}

func itemsToV1beta1(items []annotationV0.Annotation) []annotationv1beta1.Annotation {
	out := make([]annotationv1beta1.Annotation, len(items))
	for i := range items {
		out[i] = toV1beta1(&items[i])
	}
	return out
}

func itemsToV0alpha1(items []annotationv1beta1.Annotation) []annotationV0.Annotation {
	out := make([]annotationV0.Annotation, len(items))
	for i := range items {
		out[i] = toV0alpha1(&items[i])
	}
	return out
}

func toV1beta1(in *annotationV0.Annotation) annotationv1beta1.Annotation {
	out := annotationv1beta1.Annotation{
		ObjectMeta: in.ObjectMeta,
		Spec:       annotationv1beta1.AnnotationSpec(in.Spec),
		Status:     annotationv1beta1.AnnotationStatus{AdditionalFields: in.Status.AdditionalFields},
	}
	if in.Status.OperatorStates != nil {
		out.Status.OperatorStates = make(map[string]annotationv1beta1.AnnotationstatusOperatorState, len(in.Status.OperatorStates))
		for k, s := range in.Status.OperatorStates {
			out.Status.OperatorStates[k] = annotationv1beta1.AnnotationstatusOperatorState{
				LastEvaluation:   s.LastEvaluation,
				State:            annotationv1beta1.AnnotationStatusOperatorStateState(s.State),
				DescriptiveState: s.DescriptiveState,
				Details:          s.Details,
			}
		}
	}
	return out
}

func toV0alpha1(in *annotationv1beta1.Annotation) annotationV0.Annotation {
	out := annotationV0.Annotation{
		ObjectMeta: in.ObjectMeta,
		Spec:       annotationV0.AnnotationSpec(in.Spec),
		Status:     annotationV0.AnnotationStatus{AdditionalFields: in.Status.AdditionalFields},
	}
	if in.Status.OperatorStates != nil {
		out.Status.OperatorStates = make(map[string]annotationV0.AnnotationstatusOperatorState, len(in.Status.OperatorStates))
		for k, s := range in.Status.OperatorStates {
			out.Status.OperatorStates[k] = annotationV0.AnnotationstatusOperatorState{
				LastEvaluation:   s.LastEvaluation,
				State:            annotationV0.AnnotationStatusOperatorStateState(s.State),
				DescriptiveState: s.DescriptiveState,
				Details:          s.Details,
			}
		}
	}
	return out
}
