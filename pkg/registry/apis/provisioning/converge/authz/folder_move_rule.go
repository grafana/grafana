package authz

import (
	"context"
	"fmt"

	authlib "github.com/grafana/authlib/types"
	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/folder"
)

// FolderMoveRule repeats the checks the folder API adds to a folder move. It
// should be deduplicated in the future, so that these checks run exactly the
// same code as the folder API. It applies to folder moves only, and allows one
// when the requester may create folders in the new parent, and its tier on the
// moved folder is not higher under the new parent than under the current one.
type FolderMoveRule struct{}

const (
	folderMoveCheckDestination = "destination"
	folderMoveCheckFromPrefix  = "from-"
	folderMoveCheckToPrefix    = "to-"
)

var folderResource = folders.FolderResourceInfo.GroupResource()

func (FolderMoveRule) Checks(_ context.Context, _ authlib.AuthInfo, c Change) ([]authlib.BatchCheckItem, bool, error) {
	if err := validate(c); err != nil {
		return nil, false, err
	}
	if !isFolderMove(c) {
		return nil, false, nil
	}

	checks := []authlib.BatchCheckItem{
		checkItem(folderMoveCheckDestination, utils.VerbCreate, folderResource, "", c.To.Folder),
	}
	for _, verb := range tierVerbs {
		checks = append(checks, checkItem(folderMoveCheckFromPrefix+verb, verb, folderResource, c.Name, c.From.Folder))
	}
	for _, verb := range tierVerbs {
		checks = append(checks, checkItem(folderMoveCheckToPrefix+verb, verb, folderResource, c.Name, c.To.Folder))
	}
	return checks, true, nil
}

func (FolderMoveRule) Allowed(_ authlib.AuthInfo, c Change, results map[string]bool) (bool, error) {
	if err := validate(c); err != nil {
		return false, err
	}
	if !isFolderMove(c) {
		return false, fmt.Errorf("%w: not a folder move", ErrInvalidChange)
	}

	destination, err := resultOf(results, folderMoveCheckDestination)
	if err != nil {
		return false, err
	}
	from, err := tierOf(results, folderMoveCheckFromPrefix)
	if err != nil {
		return false, err
	}
	to, err := tierOf(results, folderMoveCheckToPrefix)
	if err != nil {
		return false, err
	}
	return destination && to <= from, nil
}

// isFolderMove follows the folder API, which treats both root forms as the
// same parent; storage, and the probes, keep the folders as written. A folder
// the same change set creates is always a new parent.
func isFolderMove(c Change) bool {
	return c.Resource == folderResource && c.Action == ActionUpdate &&
		(c.To.Ancestor || folder.ToLegacyFolderUID(c.From.Folder) != folder.ToLegacyFolderUID(c.To.Folder))
}

// tier is the Viewer, Editor or Admin level a requester holds on a folder.
type tier int

const (
	tierNone tier = iota
	tierViewer
	tierEditor
	tierAdmin
)

var tierVerbs = []string{
	utils.VerbGet,
	utils.VerbCreate,
	utils.VerbUpdate,
	utils.VerbDelete,
	utils.VerbSetPermissions,
}

// tierOf reads the probe of each tier verb under prefix and picks the highest
// tier they grant: set_permissions is Admin; create, update or delete is
// Editor; get is Viewer.
func tierOf(results map[string]bool, prefix string) (tier, error) {
	allowed := make(map[string]bool, len(tierVerbs))
	for _, verb := range tierVerbs {
		ok, err := resultOf(results, prefix+verb)
		if err != nil {
			return tierNone, err
		}
		allowed[verb] = ok
	}

	switch {
	case allowed[utils.VerbSetPermissions]:
		return tierAdmin, nil
	case allowed[utils.VerbCreate] || allowed[utils.VerbUpdate] || allowed[utils.VerbDelete]:
		return tierEditor, nil
	case allowed[utils.VerbGet]:
		return tierViewer, nil
	default:
		return tierNone, nil
	}
}
