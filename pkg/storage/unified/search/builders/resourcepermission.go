package builders

import (
	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

// RESOURCE_PERMISSION_SUBJECTS names the index field that holds the subjects of a
// resource permission (spec.permissions[*].name), declared in apps/iam/kinds/resourcepermission.cue.
const RESOURCE_PERMISSION_SUBJECTS = "subjects"

func GetResourcePermissionBuilder(registry *resource.SearchFieldsRegistry) (resource.DocumentBuilderInfo, error) {
	return iamBuilder(registry, iamv0.ResourcePermissionInfo)
}
