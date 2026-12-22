package pluginroute

import (
	"io"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// listKindPreserving encodes each manifest list with the kind its store gave it.
//
// Every manifest list kind is registered to the same Go type,
// UnstructuredList, and the stock encoder converts a list by its Go type, so it
// would label every list in a version with whichever list kind was registered
// first. A list already in the target version needs no conversion (its items
// are encoded as they are either way), so it bypasses the stock encoder.
type listKindPreserving struct {
	runtime.NegotiatedSerializer
}

func (s listKindPreserving) EncoderForVersion(encoder runtime.Encoder, gv runtime.GroupVersioner) runtime.Encoder {
	return listKindEncoder{
		Encoder: s.NegotiatedSerializer.EncoderForVersion(encoder, gv),
		raw:     encoder,
		target:  gv,
	}
}

type listKindEncoder struct {
	runtime.Encoder // the stock versioning encoder
	raw             runtime.Encoder
	target          runtime.GroupVersioner
}

func (e listKindEncoder) Encode(obj runtime.Object, w io.Writer) error {
	return e.encoderFor(obj).Encode(obj, w)
}

// EncodeWithAllocator keeps the allocation-saving path, which the response
// writer looks for on the encoder it negotiated.
func (e listKindEncoder) EncodeWithAllocator(obj runtime.Object, w io.Writer, memAlloc runtime.MemoryAllocator) error {
	enc := e.encoderFor(obj)
	if a, ok := enc.(runtime.EncoderWithAllocator); ok {
		return a.EncodeWithAllocator(obj, w, memAlloc)
	}
	return enc.Encode(obj, w)
}

func (e listKindEncoder) encoderFor(obj runtime.Object) runtime.Encoder {
	list, ok := obj.(*unstructured.UnstructuredList)
	if !ok || e.target == nil {
		return e.Encoder
	}
	gvk := list.GroupVersionKind()
	if gvk.Version == "" || gvk.Kind == "" {
		return e.Encoder
	}
	if target, ok := e.target.KindForGroupVersionKinds([]schema.GroupVersionKind{gvk}); !ok || target != gvk {
		return e.Encoder
	}
	return e.raw
}
