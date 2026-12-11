package common

import (
	"fmt"
	"slices"
	"strings"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"google.golang.org/protobuf/types/known/structpb"

	annotationv0 "github.com/grafana/grafana/apps/annotation/pkg/apis/annotation/v0alpha1"
	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashboardV1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashv2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	folderV1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	authzextv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
)

const (
	TypeUser           string = "user"
	TypeServiceAccount string = "service-account"
	TypeRenderService  string = "render"
	TypeAnonymous      string = "anonymous"
	TypeTeam           string = "team"
	TypeRole           string = "role"
)

const (
	TypeFolder       string = "folder"
	TypeResource     string = "resource"
	TypeGroupResouce string = "group_resource"
)

const (
	TypeFolderPrefix       string = TypeFolder + ":"
	TypeResourcePrefix     string = TypeResource + ":"
	TypeGroupResoucePrefix string = TypeGroupResouce + ":"
	TypeTeamPrefix         string = TypeTeam + ":"
)

const (
	KindDashboards string = dashboardV1.DASHBOARD_RESOURCE
	KindFolders    string = folderV1.RESOURCE
)

var (
	KindAnnotations     string = annotationv0.AnnotationKind().GroupVersionResource().Resource
	KindSnapshots       string = dashv0.SnapshotResourceInfo.GroupResource().Resource
	KindNotebooks       string = dashv2beta1.NotebookResourceInfo.GroupResource().Resource
	KindTeams           string = iamv0.TeamKind().GroupVersionResource().Resource
	KindUsers           string = iamv0.UserKind().GroupVersionResource().Resource
	KindServiceAccounts string = iamv0.ServiceAccountKind().GroupVersionResource().Resource
)

const (
	RelationTeamMember string = "member"
	RelationTeamAdmin  string = "admin"
	RelationParent     string = "parent"
	RelationAssignee   string = "assignee"

	RelationSetView  string = "view"
	RelationSetEdit  string = "edit"
	RelationSetAdmin string = "admin"

	RelationGet    string = "get"
	RelationUpdate string = "update"
	RelationCreate string = "create"
	RelationDelete string = "delete"

	RelationGetPermissions string = "get_permissions"
	RelationSetPermissions string = "set_permissions"

	RelationCanGet            string = "can_get"
	RelationCanUpdate         string = "can_update"
	RelationCanDelete         string = "can_delete"
	RelationCanGetPermissions string = "can_get_permissions"
	RelationCanSetPermissions string = "can_set_permissions"

	RelationCanReadContents           string = "can_read_contents"
	RelationCanCreateContents         string = "can_create_contents"
	RelationCanUpdateContents         string = "can_update_contents"
	RelationCanDeleteContents         string = "can_delete_contents"
	RelationCanGetContentsPermissions string = "can_get_contents_permissions"
	RelationCanSetContentsPermissions string = "can_set_contents_permissions"

	RelationSubresourceSetView  string = "resource_" + RelationSetView
	RelationSubresourceSetEdit  string = "resource_" + RelationSetEdit
	RelationSubresourceSetAdmin string = "resource_" + RelationSetAdmin

	RelationSubresourceGet            string = "resource_" + RelationGet
	RelationSubresourceUpdate         string = "resource_" + RelationUpdate
	RelationSubresourceCreate         string = "resource_" + RelationCreate
	RelationSubresourceDelete         string = "resource_" + RelationDelete
	RelationSubresourceGetPermissions string = "resource_" + RelationGetPermissions
	RelationSubresourceSetPermissions string = "resource_" + RelationSetPermissions

	RelationCanSubresourceGet            string = "can_resource_" + RelationGet
	RelationCanSubresourceUpdate         string = "can_resource_" + RelationUpdate
	RelationCanSubresourceDelete         string = "can_resource_" + RelationDelete
	RelationCanSubresourceGetPermissions string = "can_resource_" + RelationGetPermissions
	RelationCanSubresourceSetPermissions string = "can_resource_" + RelationSetPermissions
)

// RelationsGroupResource are relations that can be added on type "group_resource".
var RelationsGroupResource = []string{
	RelationGet,
	RelationUpdate,
	RelationCreate,
	RelationDelete,
	RelationGetPermissions,
	RelationSetPermissions,
}

// RelationsResource are relations that can be added on type "resource".
var RelationsResource = []string{
	RelationGet,
	RelationUpdate,
	RelationDelete,
	RelationGetPermissions,
	RelationSetPermissions,
}

// RelationsSubresource are relations that can be added on typed resources for subresources.
var RelationsSubresource = []string{
	RelationSubresourceGet,
	RelationSubresourceUpdate,
	RelationSubresourceCreate,
	RelationSubresourceDelete,
	RelationSubresourceGetPermissions,
	RelationSubresourceSetPermissions,
}

// RelationsFolder are the relations valid on type "folder" (schema_folder.fga). Folders are the
// one typed object with a full per-object relation set; the flat IAM types use the vars below.
var RelationsFolder = append(
	RelationsSubresource,
	RelationGet,
	RelationUpdate,
	RelationCreate,
	RelationDelete,
	RelationGetPermissions,
	RelationSetPermissions,
)

// RelationsSubresourceTyped are the subresource relations valid on the flat IAM types.
// Unlike folders, these types have no resource_get_permissions / resource_set_permissions.
var RelationsSubresourceTyped = []string{
	RelationSubresourceGet,
	RelationSubresourceUpdate,
	RelationSubresourceCreate,
	RelationSubresourceDelete,
}

// RelationsTeam are the relations valid on type "team". Like user / service-account, teams
// have no per-object `create`: creation is governed by the group_resource (the team does not
// exist yet, so a `create` tuple can't target a specific team object).
var RelationsTeam = append(append([]string{}, RelationsSubresourceTyped...),
	RelationGet,
	RelationUpdate,
	RelationDelete,
	RelationGetPermissions,
	RelationSetPermissions,
)

// RelationsUser are the relations valid on type "user": no per-object `create`
// (governed by the group_resource), but get_permissions / set_permissions exist.
var RelationsUser = append(append([]string{}, RelationsSubresourceTyped...),
	RelationGet,
	RelationUpdate,
	RelationDelete,
	RelationGetPermissions,
	RelationSetPermissions,
)

// RelationsServiceAccount are the relations valid on type "service-account":
// no per-object `create`.
var RelationsServiceAccount = append(append([]string{}, RelationsSubresourceTyped...),
	RelationGet,
	RelationUpdate,
	RelationDelete,
	RelationGetPermissions,
	RelationSetPermissions,
)

// VerbMapping is mapping a k8s verb to a zanzana relation.
var VerbMapping = map[string]string{
	utils.VerbGet:              RelationGet,
	utils.VerbList:             RelationGet,
	utils.VerbWatch:            RelationGet,
	utils.VerbCreate:           RelationCreate,
	utils.VerbUpdate:           RelationUpdate,
	utils.VerbPatch:            RelationUpdate,
	utils.VerbDelete:           RelationDelete,
	utils.VerbDeleteCollection: RelationDelete,
	utils.VerbGetPermissions:   RelationGetPermissions,
	utils.VerbSetPermissions:   RelationSetPermissions,
}

// RelationToVerbMapping is mapping a zanzana relation to k8s verb.
var RelationToVerbMapping = map[string]string{
	RelationGet:            utils.VerbGet,
	RelationCreate:         utils.VerbCreate,
	RelationUpdate:         utils.VerbUpdate,
	RelationDelete:         utils.VerbDelete,
	RelationGetPermissions: utils.VerbGetPermissions,
	RelationSetPermissions: utils.VerbSetPermissions,
}

// FolderPermissionRelation returns the optimized folder relation for permission management.
func FolderPermissionRelation(relation string) string {
	switch relation {
	case RelationGet:
		return RelationCanGet
	case RelationUpdate:
		return RelationCanUpdate
	case RelationDelete:
		return RelationCanDelete
	case RelationGetPermissions:
		return RelationCanGetPermissions
	case RelationSetPermissions:
		return RelationCanSetPermissions
	default:
		return relation
	}
}

// FolderContentPermissionRelation keeps folder-only grants from authorizing contained resources.
func FolderContentPermissionRelation(relation string) string {
	switch relation {
	case RelationGet:
		return RelationCanReadContents
	case RelationCreate:
		return RelationCanCreateContents
	case RelationUpdate:
		return RelationCanUpdateContents
	case RelationDelete:
		return RelationCanDeleteContents
	case RelationGetPermissions:
		return RelationCanGetContentsPermissions
	case RelationSetPermissions:
		return RelationCanSetContentsPermissions
	default:
		return relation
	}
}

// SubresourcePermissionRelation returns computed subresource relations that include escalation.
func SubresourcePermissionRelation(relation string) string {
	switch relation {
	case RelationSubresourceGet:
		return RelationCanSubresourceGet
	case RelationSubresourceUpdate:
		return RelationCanSubresourceUpdate
	case RelationSubresourceDelete:
		return RelationCanSubresourceDelete
	case RelationSubresourceGetPermissions:
		return RelationCanSubresourceGetPermissions
	case RelationSubresourceSetPermissions:
		return RelationCanSubresourceSetPermissions
	default:
		return relation
	}
}

func IsGroupResourceRelation(relation string) bool {
	return isValidRelation(relation, RelationsGroupResource)
}

func IsSubresourceRelation(relation string) bool {
	return isValidRelation(relation, RelationsSubresource)
}

func isValidRelation(relation string, valid []string) bool {
	return slices.Contains(valid, relation)
}

func IsFolderResourceTuple(t *openfgav1.TupleKey) bool {
	return strings.HasPrefix(t.Object, TypeFolder) && strings.HasPrefix(t.Relation, "resource_")
}

func SubresourceRelation(relation string) string {
	return TypeResource + "_" + relation
}

func NewTypedIdent(typ string, name string) string {
	return typ + ":" + name
}

func NewResourceIdent(group, resource, subresource, name string) string {
	return TypeResourcePrefix + FormatGroupResource(group, resource, subresource) + "/" + name
}

func NewFolderIdent(name string) string {
	return TypeFolderPrefix + name
}

func NewGroupResourceIdent(group, resource, subresource string) string {
	return TypeGroupResoucePrefix + FormatGroupResource(group, resource, subresource)
}

func FormatGroupResource(group, resource, subresource string) string {
	b := strings.Builder{}
	b.WriteString(group)
	b.WriteRune('/')
	b.WriteString(resource)

	if subresource != "" {
		b.WriteRune('/')
		b.WriteString(subresource)
	}

	return b.String()
}

// NewTupleEntry constructs new openfga entry type:name[#relation].
// Relation allows to specify group of users (subjects) related to type:name
// (for example, team:devs#member refers to users which are members of team devs)
func NewTupleEntry(objectType, name, relation string) string {
	obj := fmt.Sprintf("%s:%s", objectType, name)
	if relation != "" {
		obj = fmt.Sprintf("%s#%s", obj, relation)
	}
	return obj
}

func NewObjectEntry(objectType, group, resource, subresource, name string) string {
	if objectType == TypeFolder {
		return TypeFolder + ":" + name
	}

	obj := fmt.Sprintf("%s:%s/%s", objectType, group, resource)
	if subresource != "" {
		obj = fmt.Sprintf("%s/%s", obj, subresource)
	}
	if name != "" {
		obj = fmt.Sprintf("%s/%s", obj, name)
	}
	return obj
}

// lookupActionMapping finds the translation and action mapping for the given kind and action.
// When kind is empty (unscoped permission), it searches all translations for a skipScope match.
func lookupActionMapping(kind, action string) (resourceTranslation, actionMapping, bool) {
	if kind != "" {
		translation, ok := resourceTranslations[kind]
		if !ok {
			return resourceTranslation{}, actionMapping{}, false
		}
		m, ok := translation.mapping[action]
		return translation, m, ok
	}
	for _, translation := range resourceTranslations {
		if m, ok := translation.mapping[action]; ok && m.skipScope {
			return translation, m, true
		}
	}
	return resourceTranslation{}, actionMapping{}, false
}

// TranslateToResourceTuples keeps action sets compact, adding only creation
// grants that cannot be inferred from a generic Edit/Admin relation.
func TranslateToResourceTuples(subject, action, kind, name string) ([]*openfgav1.TupleKey, bool) {
	translation, m, ok := lookupActionMapping(kind, action)
	if !ok {
		return nil, false
	}
	tuples := []*openfgav1.TupleKey{translateResourceTuple(subject, translation, m, name)}

	var relations []string
	switch action {
	case "folders:edit", "folders:admin":
		relations = []string{RelationCreate}
	case "reports.settings:write":
		relations = []string{RelationCreate, RelationDelete}
	case "dashboards:view", "dashboards:edit", "dashboards:admin":
		m.subresource = annotationsSubresource
		relations = DashboardAnnotationRelations(strings.TrimPrefix(action, "dashboards:"), translation.typ == TypeFolder)
	}
	for _, relation := range relations {
		m.relation = relation
		tuples = append(tuples, translateResourceTuple(subject, translation, m, name))
	}
	return tuples, true
}

// DashboardAnnotationRelations returns the relations to grant on a dashboard's annotations
// subresource alongside a dashboards view/edit/admin action set.
func DashboardAnnotationRelations(actionSet string, onFolder bool) []string {
	switch actionSet {
	case RelationSetView:
		if onFolder {
			return nil
		}
		return []string{RelationGet}
	case RelationSetEdit, RelationSetAdmin:
		if onFolder {
			return []string{RelationCreate}
		}
		return []string{RelationCreate, RelationGet, RelationUpdate, RelationDelete}
	}
	return nil
}

// TranslateToResourceTuple translates only the base action. Permission writers
// must use TranslateToResourceTuples to include action-set creation grants.
func TranslateToResourceTuple(subject string, action, kind, name string) (*openfgav1.TupleKey, bool) {
	translation, m, ok := lookupActionMapping(kind, action)
	if !ok {
		return nil, false
	}
	return translateResourceTuple(subject, translation, m, name), true
}

func translateResourceTuple(subject string, translation resourceTranslation, m actionMapping, name string) *openfgav1.TupleKey {
	if m.skipScope || name == "*" {
		if m.group != "" && m.resource != "" {
			return NewGroupResourceTuple(subject, m.relation, m.group, m.resource, m.subresource)
		}
		return NewGroupResourceTuple(subject, m.relation, translation.group, translation.resource, m.subresource)
	}

	if translation.typ == TypeResource {
		return NewResourceTuple(subject, m.relation, translation.group, translation.resource, m.subresource, name)
	}

	if translation.typ == TypeFolder {
		if m.group != "" && m.resource != "" {
			return NewFolderResourceTuple(subject, m.relation, m.group, m.resource, m.subresource, name)
		}
		return NewFolderTuple(subject, m.relation, name)
	}

	return NewTypedTuple(translation.typ, subject, m.relation, name)
}

func MergeFolderResourceTuples(a, b *openfgav1.TupleKey) {
	va := a.Condition.Context.Fields["subresources"]
	vb := b.Condition.Context.Fields["subresources"]
	va.GetListValue().Values = append(va.GetListValue().Values, vb.GetListValue().Values...)
}

func NewResourceTuple(subject, relation, group, resource, subresource, name string) *openfgav1.TupleKey {
	return &openfgav1.TupleKey{
		User:     subject,
		Relation: relation,
		Object:   NewResourceIdent(group, resource, subresource, name),
		Condition: &openfgav1.RelationshipCondition{
			Name: "group_filter",
			Context: &structpb.Struct{
				Fields: map[string]*structpb.Value{
					"group_resource": structpb.NewStringValue(FormatGroupResource(group, resource, subresource)),
				},
			},
		},
	}
}

func isSubresourceRelationSet(relation string) bool {
	return relation == RelationSubresourceSetView ||
		relation == RelationSubresourceSetEdit ||
		relation == RelationSubresourceSetAdmin
}

func NewFolderParentTuple(folder, parent string) *openfgav1.TupleKey {
	return &openfgav1.TupleKey{
		Object:   NewFolderIdent(folder),
		Relation: RelationParent,
		User:     NewFolderIdent(parent),
	}
}

func NewFolderTuple(subject, relation, name string) *openfgav1.TupleKey {
	return NewTypedTuple(TypeFolder, subject, relation, name)
}

func NewFolderResourceTuple(subject, relation, group, resource, subresource, folder string) *openfgav1.TupleKey {
	relation = SubresourceRelation(relation)
	var condition *openfgav1.RelationshipCondition
	if !isSubresourceRelationSet(relation) {
		condition = &openfgav1.RelationshipCondition{
			Name: "subresource_filter",
			Context: &structpb.Struct{
				Fields: map[string]*structpb.Value{
					"subresources": structpb.NewListValue(&structpb.ListValue{
						Values: []*structpb.Value{structpb.NewStringValue(FormatGroupResource(group, resource, subresource))},
					}),
				},
			},
		}
	}

	return &openfgav1.TupleKey{
		User:      subject,
		Relation:  relation,
		Object:    NewFolderIdent(folder),
		Condition: condition,
	}
}

func NewTypedResourceTuple(subject, relation, typ, group, resource, subresource, name string) *openfgav1.TupleKey {
	relation = SubresourceRelation(relation)
	var condition *openfgav1.RelationshipCondition
	if !isSubresourceRelationSet(relation) {
		condition = &openfgav1.RelationshipCondition{
			Name: "subresource_filter",
			Context: &structpb.Struct{
				Fields: map[string]*structpb.Value{
					"subresources": structpb.NewListValue(&structpb.ListValue{
						Values: []*structpb.Value{structpb.NewStringValue(FormatGroupResource(group, resource, subresource))},
					}),
				},
			},
		}
	}

	return &openfgav1.TupleKey{
		User:      subject,
		Relation:  relation,
		Object:    NewTypedIdent(typ, name),
		Condition: condition,
	}
}

func NewGroupResourceTuple(subject, relation, group, resource, subresource string) *openfgav1.TupleKey {
	return &openfgav1.TupleKey{
		User:     subject,
		Relation: relation,
		Object:   NewGroupResourceIdent(group, resource, subresource),
	}
}

func NewTypedTuple(typ, subject, relation, name string) *openfgav1.TupleKey {
	return &openfgav1.TupleKey{
		User:     subject,
		Relation: relation,
		Object:   NewTypedIdent(typ, name),
	}
}

func NewTuple(subject, relation, object string) *openfgav1.TupleKey {
	return &openfgav1.TupleKey{
		User:     subject,
		Relation: relation,
		Object:   object,
	}
}

func ToAuthzExtTupleKey(t *openfgav1.TupleKey) *authzextv1.TupleKey {
	tupleKey := &authzextv1.TupleKey{
		User:     t.GetUser(),
		Relation: t.GetRelation(),
		Object:   t.GetObject(),
	}

	if t.GetCondition() != nil {
		tupleKey.Condition = &authzextv1.RelationshipCondition{
			Name:    t.GetCondition().GetName(),
			Context: t.GetCondition().GetContext(),
		}
	}

	return tupleKey
}

func ToAuthzExtTupleKeys(tuples []*openfgav1.TupleKey) []*authzextv1.TupleKey {
	result := make([]*authzextv1.TupleKey, 0, len(tuples))
	for _, t := range tuples {
		result = append(result, ToAuthzExtTupleKey(t))
	}
	return result
}

func ToAuthzExtTupleKeyWithoutCondition(t *openfgav1.TupleKeyWithoutCondition) *authzextv1.TupleKeyWithoutCondition {
	return &authzextv1.TupleKeyWithoutCondition{
		User:     t.GetUser(),
		Relation: t.GetRelation(),
		Object:   t.GetObject(),
	}
}

func ToAuthzExtTupleKeysWithoutCondition(tuples []*openfgav1.TupleKeyWithoutCondition) []*authzextv1.TupleKeyWithoutCondition {
	result := make([]*authzextv1.TupleKeyWithoutCondition, 0, len(tuples))
	for _, t := range tuples {
		result = append(result, ToAuthzExtTupleKeyWithoutCondition(t))
	}
	return result
}

func ToOpenFGATupleKey(t *authzextv1.TupleKey) *openfgav1.TupleKey {
	tupleKey := &openfgav1.TupleKey{
		User:     t.GetUser(),
		Relation: t.GetRelation(),
		Object:   t.GetObject(),
	}

	if t.GetCondition() != nil {
		tupleKey.Condition = &openfgav1.RelationshipCondition{
			Name:    t.GetCondition().GetName(),
			Context: t.GetCondition().GetContext(),
		}
	}

	return tupleKey
}

func ToOpenFGATupleKeys(tuples []*authzextv1.TupleKey) []*openfgav1.TupleKey {
	result := make([]*openfgav1.TupleKey, 0, len(tuples))
	for _, t := range tuples {
		result = append(result, ToOpenFGATupleKey(t))
	}
	return result
}

func ToOpenFGATupleKeyWithoutCondition(t *authzextv1.TupleKeyWithoutCondition) *openfgav1.TupleKeyWithoutCondition {
	return &openfgav1.TupleKeyWithoutCondition{
		User:     t.GetUser(),
		Relation: t.GetRelation(),
		Object:   t.GetObject(),
	}
}

func ToOpenFGATuple(t *authzextv1.Tuple) *openfgav1.Tuple {
	return &openfgav1.Tuple{
		Key:       ToOpenFGATupleKey(t.GetKey()),
		Timestamp: t.GetTimestamp(),
	}
}

func ToOpenFGATuples(tuples []*authzextv1.Tuple) []*openfgav1.Tuple {
	result := make([]*openfgav1.Tuple, 0, len(tuples))
	for _, t := range tuples {
		result = append(result, ToOpenFGATuple(t))
	}
	return result
}

func ToOpenFGADeleteTupleKey(tuples *openfgav1.TupleKey) *openfgav1.TupleKeyWithoutCondition {
	return &openfgav1.TupleKeyWithoutCondition{
		User:     tuples.GetUser(),
		Relation: tuples.GetRelation(),
		Object:   tuples.GetObject(),
	}
}

func AddRenderContext(req *openfgav1.CheckRequest) {
	if req.ContextualTuples == nil {
		req.ContextualTuples = &openfgav1.ContextualTupleKeys{}
	}
	if req.ContextualTuples.TupleKeys == nil {
		req.ContextualTuples.TupleKeys = make([]*openfgav1.TupleKey, 0)
	}

	req.ContextualTuples.TupleKeys = append(req.ContextualTuples.TupleKeys, &openfgav1.TupleKey{
		User:     req.TupleKey.User,
		Relation: RelationSetView,
		Object: NewGroupResourceIdent(
			dashboardV1.DashboardResourceInfo.GroupResource().Group,
			dashboardV1.DashboardResourceInfo.GroupResource().Resource,
			"",
		),
	})
}

func SplitTupleObject(object string) (string, string, string) {
	var objectType, name, relation string
	parts := strings.Split(object, ":")
	if len(parts) < 2 {
		return "", "", ""
	}

	objectType = parts[0]
	nameRel := parts[1]
	parts = strings.Split(nameRel, "#")
	if len(parts) > 1 {
		relation = parts[1]
	}
	name = parts[0]

	return objectType, name, relation
}
