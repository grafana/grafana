// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v1beta1

// +k8s:openapi-gen=true
type GetTagsBody struct {
	// List of unique tags and their counts.
	Tags []GetTagsV1beta1BodyTags `json:"tags"`
}

// NewGetTagsBody creates a new GetTagsBody object.
func NewGetTagsBody() *GetTagsBody {
	return &GetTagsBody{
		Tags: []GetTagsV1beta1BodyTags{},
	}
}

// OpenAPIModelName returns the OpenAPI model name for GetTagsBody.
func (GetTagsBody) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.annotation.pkg.apis.annotation.v1beta1.GetTagsBody"
}

// +k8s:openapi-gen=true
type GetTagsV1beta1BodyTags struct {
	// Tag value.
	Tag string `json:"tag"`
	// Count of annotations with this tag.
	Count float64 `json:"count"`
}

// NewGetTagsV1beta1BodyTags creates a new GetTagsV1beta1BodyTags object.
func NewGetTagsV1beta1BodyTags() *GetTagsV1beta1BodyTags {
	return &GetTagsV1beta1BodyTags{}
}

// OpenAPIModelName returns the OpenAPI model name for GetTagsV1beta1BodyTags.
func (GetTagsV1beta1BodyTags) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.annotation.pkg.apis.annotation.v1beta1.GetTagsV1beta1BodyTags"
}
