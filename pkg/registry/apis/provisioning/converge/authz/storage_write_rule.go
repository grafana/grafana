package authz

import (
	"context"
	"fmt"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

// StorageWriteRule repeats the checks unified storage applies to a direct write
// of any resource. It should be deduplicated in the future, so that these checks
// run exactly the same code as the storage write. It allows the change only if
// all of them are allowed:
//   - create: create on the kind, without a name, in the destination folder;
//   - update in place: update on the resource in its folder;
//   - move: update on the resource in its current folder, and create in the
//     destination folder. For folders the create carries the name, as unified
//     storage passes it; for other kinds it has no name, which also matches the
//     dashboard API's create in the destination;
//   - delete: delete on the resource in its current folder.
type StorageWriteRule struct{}

const (
	storageCheckCreate = "create"
	storageCheckUpdate = "update"
	storageCheckDelete = "delete"
)

func (StorageWriteRule) Checks(_ context.Context, _ authlib.AuthInfo, c Change) ([]authlib.BatchCheckItem, bool, error) {
	checks, err := storageWriteChecks(c)
	if err != nil {
		return nil, false, err
	}
	return checks, true, nil
}

func (StorageWriteRule) Allowed(_ authlib.AuthInfo, c Change, results map[string]bool) (bool, error) {
	checks, err := storageWriteChecks(c)
	if err != nil {
		return false, err
	}

	allowed := true
	for _, check := range checks {
		ok, err := resultOf(results, check.CorrelationID)
		if err != nil {
			return false, err
		}
		allowed = allowed && ok
	}
	return allowed, nil
}

func storageWriteChecks(c Change) ([]authlib.BatchCheckItem, error) {
	if err := validate(c); err != nil {
		return nil, err
	}

	switch c.Action {
	case ActionCreate:
		return []authlib.BatchCheckItem{
			checkItem(storageCheckCreate, utils.VerbCreate, c.Resource, "", c.To.Folder),
		}, nil
	case ActionUpdate:
		update := checkItem(storageCheckUpdate, utils.VerbUpdate, c.Resource, c.Name, c.From.Folder)
		if !c.isMove() {
			return []authlib.BatchCheckItem{update}, nil
		}
		name := ""
		if c.Resource == folderResource {
			name = c.Name
		}
		return []authlib.BatchCheckItem{
			update,
			checkItem(storageCheckCreate, utils.VerbCreate, c.Resource, name, c.To.Folder),
		}, nil
	case ActionDelete:
		return []authlib.BatchCheckItem{
			checkItem(storageCheckDelete, utils.VerbDelete, c.Resource, c.Name, c.From.Folder),
		}, nil
	}
	return nil, fmt.Errorf("%w: unknown action %q", ErrInvalidChange, c.Action)
}
