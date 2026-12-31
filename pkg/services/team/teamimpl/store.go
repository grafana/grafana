package teamimpl

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"text/template"
	"time"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/db"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/team"
	"github.com/grafana/grafana/pkg/services/team/teamdelete"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/unified/sql/sqltemplate"
	"github.com/grafana/grafana/pkg/util"
)

type store interface {
	Create(ctx context.Context, cmd *team.CreateTeamCommand) (team.Team, error)
	Update(ctx context.Context, cmd *team.UpdateTeamCommand) error
	// Delete returns the deleted team's UID.
	Delete(ctx context.Context, cmd *team.DeleteTeamCommand) (string, error)
	GetUID(ctx context.Context, orgID, teamID int64) (string, error)
	Search(ctx context.Context, query *team.SearchTeamsQuery) (team.SearchTeamQueryResult, error)
	GetByID(ctx context.Context, query *team.GetTeamByIDQuery) (*team.TeamDTO, error)
	GetByUser(ctx context.Context, query *team.GetTeamsByUserQuery) ([]*team.TeamDTO, error)
	GetIDsByUser(ctx context.Context, query *team.GetTeamIDsByUserQuery) ([]int64, []string, error)
	RemoveUsersMemberships(ctx context.Context, userID int64) error
	IsMember(ctx context.Context, orgId int64, teamId int64, userId int64) (bool, error)
	GetMemberships(ctx context.Context, orgID, userID int64, external bool) ([]*team.TeamMemberDTO, error)
	GetMembershipsByUserUID(ctx context.Context, orgID int64, userUID string, external bool) ([]*team.TeamMemberDTO, error)
	GetMembers(ctx context.Context, query *team.GetTeamMembersQuery) ([]*team.TeamMemberDTO, error)
	RegisterDelete(renderer teamdelete.Renderer)
}

type xormStore struct {
	sql             legacysql.LegacyDatabaseProvider
	deleteRenderers []teamdelete.Renderer
}

var _ store = (*xormStore)(nil)

func getFilteredUsers(signedInUser identity.Requester, hiddenUsers map[string]struct{}) []string {
	filteredUsers := make([]string, 0, len(hiddenUsers))
	if signedInUser == nil || signedInUser.IsNil() || signedInUser.GetIsGrafanaAdmin() {
		return filteredUsers
	}

	for u := range hiddenUsers {
		if u == signedInUser.GetLogin() {
			continue
		}
		filteredUsers = append(filteredUsers, u)
	}

	return filteredUsers
}

func (ss *xormStore) Create(ctx context.Context, cmd *team.CreateTeamCommand) (team.Team, error) {
	t := team.Team{
		UID:           util.GenerateShortUID(),
		Name:          cmd.Name,
		Email:         cmd.Email,
		OrgID:         cmd.OrgID,
		ExternalUID:   cmd.ExternalUID,
		IsProvisioned: cmd.IsProvisioned,
		Created:       time.Now(),
		Updated:       time.Now(),
	}

	dbHelper, err := ss.sql(ctx)
	if err != nil {
		return t, err
	}

	err = dbHelper.DB.WithTransactionalDbSession(ctx, func(sess *db.Session) error {
		// The unique index on (org_id, name) is the source of truth for name
		// uniqueness. Checking the name first and then inserting leaves a window in
		// which a concurrent request creates the same name, so rely on the index and
		// translate its violation into the typed error instead.
		_, err := sess.Table(dbHelper.Table("team")).Insert(&t)
		if err != nil {
			if dbHelper.DB.GetDialect().IsUniqueConstraintViolation(err) {
				return team.ErrTeamNameTaken
			}
			return err
		}
		return nil
	})
	return t, err
}

func (ss *xormStore) Update(ctx context.Context, cmd *team.UpdateTeamCommand) error {
	dbHelper, err := ss.sql(ctx)
	if err != nil {
		return err
	}

	return dbHelper.DB.WithTransactionalDbSession(ctx, func(sess *db.Session) error {
		if isNameTaken, err := isTeamNameTaken(dbHelper, cmd.OrgID, cmd.Name, cmd.ID, sess); err != nil {
			return err
		} else if isNameTaken {
			return team.ErrTeamNameTaken
		}

		t := team.Team{
			Name:        cmd.Name,
			Email:       cmd.Email,
			ExternalUID: cmd.ExternalUID,
			Updated:     time.Now(),
		}

		sess.MustCols("email")

		affectedRows, err := sess.Table(dbHelper.Table("team")).ID(cmd.ID).Update(&t)

		if err != nil {
			// The name check above does not protect against another team being renamed
			// to the same name between the check and this update.
			if dbHelper.DB.GetDialect().IsUniqueConstraintViolation(err) {
				return team.ErrTeamNameTaken
			}
			return err
		}

		if affectedRows == 0 {
			return team.ErrTeamNotFound
		}

		return nil
	})
}

type deleteTeamMembersQuery struct {
	sqltemplate.SQLTemplate
	TeamMemberTable string
	OrgID           int64
	TeamID          int64
}

func (q deleteTeamMembersQuery) Validate() error { return nil }

type deleteTeamQuery struct {
	sqltemplate.SQLTemplate
	TeamTable string
	OrgID     int64
	TeamID    int64
}

func (q deleteTeamQuery) Validate() error { return nil }

type deleteDashboardACLQuery struct {
	sqltemplate.SQLTemplate
	DashboardACLTable string
	OrgID             int64
	TeamID            int64
}

func (q deleteDashboardACLQuery) Validate() error { return nil }

// DeleteTeam will delete a team, its members and any permissions connected to the team.
func (ss *xormStore) Delete(ctx context.Context, cmd *team.DeleteTeamCommand) (string, error) {
	dbHelper, err := ss.sql(ctx)
	if err != nil {
		return "", err
	}

	var uid string
	err = dbHelper.DB.WithTransactionalDbSession(ctx, func(sess *db.Session) error {
		if uid, err = teamExists(dbHelper, sess, cmd.OrgID, cmd.ID); err != nil {
			return err
		}

		deleteMembers := deleteTeamMembersQuery{
			SQLTemplate:     sqltemplate.New(dbHelper.DialectForDriver()),
			TeamMemberTable: dbHelper.Table("team_member"),
			OrgID:           cmd.OrgID,
			TeamID:          cmd.ID,
		}
		if err := execTemplate(sess, deleteTeamMembersTemplate, deleteMembers); err != nil {
			return err
		}

		deleteTeam := deleteTeamQuery{
			SQLTemplate: sqltemplate.New(dbHelper.DialectForDriver()),
			TeamTable:   dbHelper.Table("team"),
			OrgID:       cmd.OrgID,
			TeamID:      cmd.ID,
		}
		if err := execTemplate(sess, deleteTeamTemplate, deleteTeam); err != nil {
			return err
		}

		deleteACL := deleteDashboardACLQuery{
			SQLTemplate:       sqltemplate.New(dbHelper.DialectForDriver()),
			DashboardACLTable: dbHelper.Table("dashboard_acl"),
			OrgID:             cmd.OrgID,
			TeamID:            cmd.ID,
		}
		if err := execTemplate(sess, deleteDashboardACLTemplate, deleteACL); err != nil {
			return err
		}

		for _, render := range ss.deleteRenderers {
			query, err := render(dbHelper, cmd.OrgID, cmd.ID)
			if err != nil {
				return err
			}
			if _, err := sess.Exec(append([]any{query.SQL}, query.Args...)...); err != nil {
				return err
			}
		}
		return nil
	})
	return uid, err
}

type teamExistsQuery struct {
	sqltemplate.SQLTemplate
	TeamTable string
	OrgID     int64
	TeamID    int64
}

func (q teamExistsQuery) Validate() error { return nil }

// GetUID returns the UID of the team with the given internal ID.
func (ss *xormStore) GetUID(ctx context.Context, orgID, teamID int64) (string, error) {
	dbHelper, err := ss.sql(ctx)
	if err != nil {
		return "", err
	}
	var uid string
	err = dbHelper.DB.WithDbSession(ctx, func(sess *db.Session) error {
		uid, err = teamExists(dbHelper, sess, orgID, teamID)
		return err
	})
	return uid, err
}

// teamExists returns the team's UID, or team.ErrTeamNotFound.
func teamExists(dbHelper *legacysql.LegacyDatabaseHelper, sess *db.Session, orgID int64, teamID int64) (string, error) {
	query := teamExistsQuery{
		SQLTemplate: sqltemplate.New(dbHelper.DialectForDriver()),
		TeamTable:   dbHelper.Table("team"),
		OrgID:       orgID,
		TeamID:      teamID,
	}
	rawSQL, err := sqltemplate.Execute(teamExistsTemplate, query)
	if err != nil {
		return "", err
	}

	res, err := sess.Query(append([]any{rawSQL}, query.GetArgs()...)...)
	if err != nil {
		return "", err
	} else if len(res) != 1 {
		return "", team.ErrTeamNotFound
	}

	return string(res[0]["uid"]), nil
}

func isTeamNameTaken(dbHelper *legacysql.LegacyDatabaseHelper, orgId int64, name string, existingId int64, sess *db.Session) (bool, error) {
	var team team.Team
	exists, err := sess.Table(dbHelper.Table("team")).Where("org_id=? and name=?", orgId, name).Get(&team)
	if err != nil {
		return false, err
	}

	if exists && existingId != team.ID {
		return true, nil
	}

	return false, nil
}

type searchTeamsQuery struct {
	sqltemplate.SQLTemplate
	TeamTable       string
	TeamMemberTable string
	UserTable       string
	FilteredUsers   []string
	OrgID           int64
	MemberUID       string
	NamePattern     string
	Name            string
	TeamIDs         []int64
	UIDs            []string
	AccessAll       bool
	AccessTeamIDs   []any
	Sorts           []string
	Limit           int
	Offset          int
}

func (q searchTeamsQuery) Validate() error { return nil }

func (ss *xormStore) Search(ctx context.Context, query *team.SearchTeamsQuery) (team.SearchTeamQueryResult, error) {
	queryResult := team.SearchTeamQueryResult{
		Teams: make([]*team.TeamDTO, 0),
	}

	dbHelper, err := ss.sql(ctx)
	if err != nil {
		return queryResult, err
	}

	err = dbHelper.DB.WithDbSession(ctx, func(sess *db.Session) error {
		filteredUsers := getFilteredUsers(query.SignedInUser, query.HiddenUsers)
		acFilter, err := ac.Filter(query.SignedInUser, "team.id", "teams:id:", ac.ActionTeamsRead)
		if err != nil {
			return err
		}
		accessAll, accessTeamIDs := acFilter.AllowsAllRecords(), acFilter.Args

		sorts := make([]string, 0, len(query.SortOpts))
		for i := range query.SortOpts {
			for j := range query.SortOpts[i].Filter {
				sorts = append(sorts, query.SortOpts[i].Filter[j].OrderBy())
			}
		}

		offset := 0
		if query.Limit != 0 {
			offset = query.Limit * (query.Page - 1)
		}
		namePattern := ""
		if query.Query != "" {
			namePattern = "%" + query.Query + "%"
		}

		sqlQuery := searchTeamsQuery{
			SQLTemplate:     sqltemplate.New(dbHelper.DialectForDriver()),
			TeamTable:       dbHelper.Table("team"),
			TeamMemberTable: dbHelper.Table("team_member"),
			UserTable:       dbHelper.Table("user"),
			FilteredUsers:   filteredUsers,
			OrgID:           query.OrgID,
			MemberUID:       query.MemberUID,
			NamePattern:     namePattern,
			Name:            query.Name,
			TeamIDs:         query.TeamIds,
			UIDs:            query.UIDs,
			AccessAll:       accessAll,
			AccessTeamIDs:   accessTeamIDs,
			Sorts:           sorts,
			Limit:           query.Limit,
			Offset:          offset,
		}
		rawSQL, err := sqltemplate.Execute(searchTeamsTemplate, sqlQuery)
		if err != nil {
			return err
		}

		if err := sess.SQL(rawSQL, sqlQuery.GetArgs()...).Find(&queryResult.Teams); err != nil {
			return err
		}

		t := team.Team{}
		countSess := sess.Table(dbHelper.Table("team"))
		countSess.Where("team.org_id=?", query.OrgID)

		if query.Query != "" {
			like, param := dbHelper.DB.GetDialect().LikeOperator("name", true, query.Query, true)
			countSess.Where(like, param)
		}

		if query.Name != "" {
			countSess.Where("LOWER(name) = LOWER(?)", query.Name)
		}

		if len(query.TeamIds) > 0 {
			countSess.In("team.id", query.TeamIds)
		}

		if len(query.UIDs) > 0 {
			countSess.In("team.uid", query.UIDs)
		}

		if query.MemberUID != "" {
			countSess.Where("EXISTS (SELECT 1 FROM "+dbHelper.DB.Quote(dbHelper.Table("team_member"))+" AS membership INNER JOIN "+dbHelper.DB.Quote(dbHelper.Table("user"))+" AS member_user ON member_user.id = membership.user_id WHERE membership.team_id = team.id AND membership.org_id = team.org_id AND member_user.uid = ?)", query.MemberUID)
		}

		// Only count teams user can see
		countSess.Where(acFilter.Where, acFilter.Args...)

		count, err := countSess.Count(&t)
		queryResult.TotalCount = count

		return err
	})
	if err != nil {
		return team.SearchTeamQueryResult{}, err
	}
	return queryResult, nil
}

type getTeamByIDQuery struct {
	sqltemplate.SQLTemplate
	TeamTable       string
	TeamMemberTable string
	UserTable       string
	FilteredUsers   []string
	OrgID           int64
	ID              int64
	UID             string
}

func (q getTeamByIDQuery) Validate() error { return nil }

func (ss *xormStore) GetByID(ctx context.Context, query *team.GetTeamByIDQuery) (*team.TeamDTO, error) {
	var queryResult *team.TeamDTO

	// Check if both ID and UID are unset
	if query.ID == 0 && query.UID == "" {
		return nil, errors.New("either ID or UID must be set")
	}

	dbHelper, err := ss.sql(ctx)
	if err != nil {
		return nil, err
	}

	err = dbHelper.DB.WithDbSession(ctx, func(sess *db.Session) error {
		filteredUsers := getFilteredUsers(query.SignedInUser, query.HiddenUsers)
		sqlQuery := getTeamByIDQuery{
			SQLTemplate:     sqltemplate.New(dbHelper.DialectForDriver()),
			TeamTable:       dbHelper.Table("team"),
			TeamMemberTable: dbHelper.Table("team_member"),
			UserTable:       dbHelper.Table("user"),
			FilteredUsers:   filteredUsers,
			OrgID:           query.OrgID,
			ID:              query.ID,
			UID:             query.UID,
		}
		rawSQL, err := sqltemplate.Execute(getTeamByIDTemplate, sqlQuery)
		if err != nil {
			return err
		}

		var t team.TeamDTO
		exists, err := sess.SQL(rawSQL, sqlQuery.GetArgs()...).Get(&t)

		if err != nil {
			return err
		}

		if !exists {
			return team.ErrTeamNotFound
		}

		queryResult = &t
		return nil
	})
	if err != nil {
		return nil, err
	}
	return queryResult, nil
}

type getTeamsByUserQuery struct {
	sqltemplate.SQLTemplate
	TeamTable       string
	TeamMemberTable string
	OrgID           int64
	UserID          int64
	AccessAll       bool
	AccessTeamIDs   []any
}

func (q getTeamsByUserQuery) Validate() error { return nil }

// GetTeamsByUser is used by the Guardian when checking a users' permissions
func (ss *xormStore) GetByUser(ctx context.Context, query *team.GetTeamsByUserQuery) ([]*team.TeamDTO, error) {
	queryResult := make([]*team.TeamDTO, 0)
	dbHelper, err := ss.sql(ctx)
	if err != nil {
		return nil, err
	}

	err = dbHelper.DB.WithDbSession(ctx, func(sess *db.Session) error {
		acFilter, err := ac.Filter(query.SignedInUser, "team.id", "teams:id:", ac.ActionTeamsRead)
		if err != nil {
			return err
		}
		accessAll, accessTeamIDs := acFilter.AllowsAllRecords(), acFilter.Args

		sqlQuery := getTeamsByUserQuery{
			SQLTemplate:     sqltemplate.New(dbHelper.DialectForDriver()),
			TeamTable:       dbHelper.Table("team"),
			TeamMemberTable: dbHelper.Table("team_member"),
			OrgID:           query.OrgID,
			UserID:          query.UserID,
			AccessAll:       accessAll,
			AccessTeamIDs:   accessTeamIDs,
		}
		rawSQL, err := sqltemplate.Execute(getTeamsByUserTemplate, sqlQuery)
		if err != nil {
			return err
		}

		return sess.SQL(rawSQL, sqlQuery.GetArgs()...).Find(&queryResult)
	})
	if err != nil {
		return nil, err
	}
	return queryResult, nil
}

type getTeamIDsByUserQuery struct {
	sqltemplate.SQLTemplate
	TeamTable       string
	TeamMemberTable string
	UserID          int64
	OrgID           int64
}

func (q getTeamIDsByUserQuery) Validate() error { return nil }

// GetIDsByUser returns a list of team IDs for the given user
func (ss *xormStore) GetIDsByUser(ctx context.Context, query *team.GetTeamIDsByUserQuery) ([]int64, []string, error) {
	ids := make([]int64, 0)
	uids := make([]string, 0)

	dbHelper, err := ss.sql(ctx)
	if err != nil {
		return nil, nil, err
	}

	err = dbHelper.DB.WithDbSession(ctx, func(sess *db.Session) error {
		sqlQuery := getTeamIDsByUserQuery{
			SQLTemplate:     sqltemplate.New(dbHelper.DialectForDriver()),
			TeamTable:       dbHelper.Table("team"),
			TeamMemberTable: dbHelper.Table("team_member"),
			UserID:          query.UserID,
			OrgID:           query.OrgID,
		}
		rawSQL, err := sqltemplate.Execute(getTeamIDsByUserTemplate, sqlQuery)
		if err != nil {
			return err
		}

		rows, err := sess.QueryRows(rawSQL, sqlQuery.GetArgs()...)
		if err != nil {
			return err
		}
		defer func() {
			_ = rows.Close()
		}()
		var id int64
		var uid string
		for rows.Next() {
			err = rows.Scan(&id, &uid)
			if err != nil {
				return err
			}
			ids = append(ids, id)
			uids = append(uids, uid)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get team IDs by user: %w", err)
	}
	return ids, uids, nil
}

type isTeamMemberQuery struct {
	sqltemplate.SQLTemplate
	TeamMemberTable string
	OrgID           int64
	TeamID          int64
	UserID          int64
}

func (q isTeamMemberQuery) Validate() error { return nil }

type getTeamMemberQuery struct {
	sqltemplate.SQLTemplate
	TeamMemberTable string
	OrgID           int64
	TeamID          int64
	UserID          int64
}

func (q getTeamMemberQuery) Validate() error { return nil }

func getTeamMember(dbHelper *legacysql.LegacyDatabaseHelper, sess *db.Session, orgId int64, teamId int64, userId int64) (team.TeamMember, error) {
	query := getTeamMemberQuery{
		SQLTemplate:     sqltemplate.New(dbHelper.DialectForDriver()),
		TeamMemberTable: dbHelper.Table("team_member"),
		OrgID:           orgId,
		TeamID:          teamId,
		UserID:          userId,
	}
	rawSQL, err := sqltemplate.Execute(getTeamMemberTemplate, query)
	if err != nil {
		return team.TeamMember{}, err
	}

	var member team.TeamMember
	exists, err := sess.SQL(rawSQL, query.GetArgs()...).Get(&member)

	if err != nil {
		return member, err
	}
	if !exists {
		return member, team.ErrTeamMemberNotFound
	}

	return member, nil
}

func (ss *xormStore) IsMember(ctx context.Context, orgId int64, teamId int64, userId int64) (bool, error) {
	var isMember bool

	dbHelper, err := ss.sql(ctx)
	if err != nil {
		return false, err
	}

	err = dbHelper.DB.WithDbSession(ctx, func(sess *db.Session) error {
		var err error
		isMember, err = isTeamMember(dbHelper, sess, orgId, teamId, userId)
		return err
	})

	return isMember, err
}

func isTeamMember(dbHelper *legacysql.LegacyDatabaseHelper, sess *db.Session, orgId int64, teamId int64, userId int64) (bool, error) {
	query := isTeamMemberQuery{
		SQLTemplate:     sqltemplate.New(dbHelper.DialectForDriver()),
		TeamMemberTable: dbHelper.Table("team_member"),
		OrgID:           orgId,
		TeamID:          teamId,
		UserID:          userId,
	}
	rawSQL, err := sqltemplate.Execute(isTeamMemberTemplate, query)
	if err != nil {
		return false, err
	}

	if res, err := sess.Query(append([]any{rawSQL}, query.GetArgs()...)...); err != nil {
		return false, err
	} else if len(res) != 1 {
		return false, nil
	}

	return true, nil
}

// AddOrUpdateTeamMemberHook is called from team resource permission service
// it adds user to a team or updates user permissions in a team within the given transaction session
func AddOrUpdateTeamMemberHook(dbHelper *legacysql.LegacyDatabaseHelper, sess *db.Session, userID, orgID, teamID int64, isExternal bool, permission team.PermissionType) error {
	isMember, err := isTeamMember(dbHelper, sess, orgID, teamID, userID)
	if err != nil {
		return err
	}

	if isMember {
		err = updateTeamMember(dbHelper, sess, orgID, teamID, userID, permission)
	} else {
		err = addTeamMember(dbHelper, sess, orgID, teamID, userID, isExternal, permission)
	}

	return err
}

func addTeamMember(dbHelper *legacysql.LegacyDatabaseHelper, sess *db.Session, orgID, teamID, userID int64, isExternal bool, permission team.PermissionType) error {
	if _, err := teamExists(dbHelper, sess, orgID, teamID); err != nil {
		return err
	}

	entity := team.TeamMember{
		UID:        util.GenerateShortUID(),
		OrgID:      orgID,
		TeamID:     teamID,
		UserID:     userID,
		External:   isExternal,
		Created:    time.Now(),
		Updated:    time.Now(),
		Permission: permission,
	}

	_, err := sess.Table(dbHelper.Table("team_member")).Insert(&entity)
	return err
}

func updateTeamMember(dbHelper *legacysql.LegacyDatabaseHelper, sess *db.Session, orgID, teamID, userID int64, permission team.PermissionType) error {
	member, err := getTeamMember(dbHelper, sess, orgID, teamID, userID)
	if err != nil {
		return err
	}

	if permission != team.PermissionTypeAdmin {
		permission = team.PermissionTypeMember // make sure we don't get invalid permission levels in store
	}

	member.Permission = permission
	_, err = sess.Table(dbHelper.Table("team_member")).Cols("permission").Where("org_id=? and team_id=? and user_id=?", orgID, teamID, userID).Update(member)
	return err
}

// teamMemberBulkChunkSize bounds the number of users per IN clause or multi-row
// insert, keeping the bound parameters under the limits of the supported databases.
const teamMemberBulkChunkSize = 100

// AddOrUpdateTeamMembersHook is the bulk form of AddOrUpdateTeamMemberHook, called from
// the team resource permission service when it writes many members at once. It adds the
// users that aren't members of the team yet and updates the permission of those that are,
// within the given transaction session. The users must be distinct.
func AddOrUpdateTeamMembersHook(dbHelper *legacysql.LegacyDatabaseHelper, sess *db.Session, orgID, teamID int64, users []ac.User, permission team.PermissionType) error {
	if len(users) == 0 {
		return nil
	}

	if _, err := teamExists(dbHelper, sess, orgID, teamID); err != nil {
		return err
	}

	userIDs := make([]int64, 0, len(users))
	for _, u := range users {
		userIDs = append(userIDs, u.ID)
	}

	existing := make(map[int64]struct{}, len(users))
	for chunk := range slices.Chunk(userIDs, teamMemberBulkChunkSize) {
		var found []int64
		if err := sess.Table(dbHelper.Table("team_member")).
			Where("org_id = ? AND team_id = ?", orgID, teamID).
			In("user_id", chunk).
			Cols("user_id").
			Find(&found); err != nil {
			return err
		}
		for _, id := range found {
			existing[id] = struct{}{}
		}
	}

	now := time.Now()
	toUpdate := make([]int64, 0, len(existing))
	toInsert := make([]team.TeamMember, 0, len(users)-len(existing))
	for _, u := range users {
		if _, ok := existing[u.ID]; ok {
			toUpdate = append(toUpdate, u.ID)
			continue
		}
		toInsert = append(toInsert, team.TeamMember{
			UID:        util.GenerateShortUID(),
			OrgID:      orgID,
			TeamID:     teamID,
			UserID:     u.ID,
			External:   u.IsExternal,
			Created:    now,
			Updated:    now,
			Permission: permission,
		})
	}

	for chunk := range slices.Chunk(toInsert, teamMemberBulkChunkSize) {
		if _, err := sess.Table(dbHelper.Table("team_member")).InsertMulti(&chunk); err != nil {
			return err
		}
	}

	// Matches updateTeamMember, which stores anything but Admin as Member.
	updatePermission := permission
	if updatePermission != team.PermissionTypeAdmin {
		updatePermission = team.PermissionTypeMember
	}
	for chunk := range slices.Chunk(toUpdate, teamMemberBulkChunkSize) {
		if _, err := sess.Table(dbHelper.Table("team_member")).
			Where("org_id = ? AND team_id = ?", orgID, teamID).
			In("user_id", chunk).
			Cols("permission").
			Update(&team.TeamMember{Permission: updatePermission}); err != nil {
			return err
		}
	}

	return nil
}

// RemoveTeamMembersHook is the bulk form of RemoveTeamMemberHook, called from the team
// resource permission service when it removes many members at once. Like the single
// form, it fails with team.ErrTeamMemberNotFound if any of the users isn't a member.
// The user IDs must be distinct.
func RemoveTeamMembersHook(dbHelper *legacysql.LegacyDatabaseHelper, sess *db.Session, orgID, teamID int64, userIDs []int64) error {
	if len(userIDs) == 0 {
		return nil
	}

	if _, err := teamExists(dbHelper, sess, orgID, teamID); err != nil {
		return err
	}

	var removed int64
	for chunk := range slices.Chunk(userIDs, teamMemberBulkChunkSize) {
		n, err := sess.Table(dbHelper.Table("team_member")).
			Where("org_id = ? AND team_id = ?", orgID, teamID).
			In("user_id", chunk).
			Delete(&team.TeamMember{})
		if err != nil {
			return err
		}
		removed += n
	}

	if removed < int64(len(userIDs)) {
		return team.ErrTeamMemberNotFound
	}

	return nil
}

// RemoveTeamMemberHook is called from team resource permission service
// it removes a member from a team within the given transaction session
func RemoveTeamMemberHook(dbHelper *legacysql.LegacyDatabaseHelper, sess *db.Session, cmd *team.RemoveTeamMemberCommand) error {
	return removeTeamMember(dbHelper, sess, cmd)
}

type removeTeamMemberQuery struct {
	sqltemplate.SQLTemplate
	TeamMemberTable string
	OrgID           int64
	TeamID          int64
	UserID          int64
}

func (q removeTeamMemberQuery) Validate() error { return nil }

func removeTeamMember(dbHelper *legacysql.LegacyDatabaseHelper, sess *db.Session, cmd *team.RemoveTeamMemberCommand) error {
	if _, err := teamExists(dbHelper, sess, cmd.OrgID, cmd.TeamID); err != nil {
		return err
	}

	query := removeTeamMemberQuery{
		SQLTemplate:     sqltemplate.New(dbHelper.DialectForDriver()),
		TeamMemberTable: dbHelper.Table("team_member"),
		OrgID:           cmd.OrgID,
		TeamID:          cmd.TeamID,
		UserID:          cmd.UserID,
	}
	rawSQL, err := sqltemplate.Execute(removeTeamMemberTemplate, query)
	if err != nil {
		return err
	}
	res, err := sess.Exec(append([]any{rawSQL}, query.GetArgs()...)...)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if rows == 0 {
		return team.ErrTeamMemberNotFound
	}

	return err
}

type removeUserMembershipsQuery struct {
	sqltemplate.SQLTemplate
	TeamMemberTable string
	UserID          int64
}

func (q removeUserMembershipsQuery) Validate() error { return nil }

// RemoveUsersMemberships removes all the team membership entries for the given user.
// Only used when removing a user from a Grafana instance.
func (ss *xormStore) RemoveUsersMemberships(ctx context.Context, userID int64) error {
	dbHelper, err := ss.sql(ctx)
	if err != nil {
		return err
	}

	return dbHelper.DB.WithTransactionalDbSession(ctx, func(sess *db.Session) error {
		query := removeUserMembershipsQuery{
			SQLTemplate:     sqltemplate.New(dbHelper.DialectForDriver()),
			TeamMemberTable: dbHelper.Table("team_member"),
			UserID:          userID,
		}
		rawSQL, err := sqltemplate.Execute(removeUserMembershipsTemplate, query)
		if err != nil {
			return err
		}
		_, err = sess.Exec(append([]any{rawSQL}, query.GetArgs()...)...)
		return err
	})
}

// GetUserTeamMemberships return a list of memberships to teams granted to a user
// If external is specified, only memberships provided by an external auth provider will be listed
// This function doesn't perform any accesscontrol filtering.
func (ss *xormStore) GetMemberships(ctx context.Context, orgID, userID int64, external bool) ([]*team.TeamMemberDTO, error) {
	dbHelper, err := ss.sql(ctx)
	if err != nil {
		return nil, err
	}

	query := &team.GetTeamMembersQuery{
		OrgID:    orgID,
		UserID:   userID,
		External: external,
	}
	return ss.getTeamMembers(ctx, dbHelper, query, "", nil)
}

// GetMembershipsByUserUID is GetMemberships keyed by user UID. It doesn't perform any accesscontrol filtering.
func (ss *xormStore) GetMembershipsByUserUID(ctx context.Context, orgID int64, userUID string, external bool) ([]*team.TeamMemberDTO, error) {
	if userUID == "" {
		return nil, errors.New("user UID is required")
	}
	dbHelper, err := ss.sql(ctx)
	if err != nil {
		return nil, err
	}

	query := &team.GetTeamMembersQuery{
		OrgID:    orgID,
		External: external,
	}
	return ss.getTeamMembers(ctx, dbHelper, query, userUID, nil)
}

// GetTeamMembers return a list of members for the specified team filtered based on the user's permissions
func (ss *xormStore) GetMembers(ctx context.Context, query *team.GetTeamMembersQuery) ([]*team.TeamMemberDTO, error) {
	acFilter := &ac.SQLFilter{}
	dbHelper, err := ss.sql(ctx)
	if err != nil {
		return nil, err
	}

	// With accesscontrol we filter out users based on the SignedInUser's permissions
	// Note we assume that checking SignedInUser is allowed to see team members for this team has already been performed
	// If the signed in user is not set no member will be returned
	sqlID := fmt.Sprintf("%s.%s", dbHelper.DB.GetDialect().Quote("user"), dbHelper.DB.GetDialect().Quote("id"))
	*acFilter, err = ac.Filter(query.SignedInUser, sqlID, "users:id:", ac.ActionOrgUsersRead)
	if err != nil {
		return nil, err
	}

	return ss.getTeamMembers(ctx, dbHelper, query, "", acFilter)
}

type getTeamMembersQuery struct {
	sqltemplate.SQLTemplate
	TeamMemberTable  string
	UserTable        string
	TeamTable        string
	UserAuthTable    string
	IsServiceAccount any
	OrgID            int64
	TeamID           int64
	TeamUID          string
	UserID           int64
	UserUID          string
	External         bool
	IsExternal       any
	AccessAll        bool
	AccessUserIDs    []any
}

func (q getTeamMembersQuery) Validate() error { return nil }

// getTeamMembers return a list of members for the specified team
func (ss *xormStore) getTeamMembers(ctx context.Context, dbHelper *legacysql.LegacyDatabaseHelper, query *team.GetTeamMembersQuery, userUID string, acUserFilter *ac.SQLFilter) ([]*team.TeamMemberDTO, error) {
	queryResult := make([]*team.TeamMemberDTO, 0)

	err := dbHelper.DB.WithDbSession(ctx, func(sess *db.Session) error {
		accessAll := true
		var accessUserIDs []any
		if acUserFilter != nil {
			accessAll, accessUserIDs = acUserFilter.AllowsAllRecords(), acUserFilter.Args
		}

		sqlQuery := getTeamMembersQuery{
			SQLTemplate:      sqltemplate.New(dbHelper.DialectForDriver()),
			TeamMemberTable:  dbHelper.Table("team_member"),
			UserTable:        dbHelper.Table("user"),
			TeamTable:        dbHelper.Table("team"),
			UserAuthTable:    dbHelper.Table("user_auth"),
			IsServiceAccount: dbHelper.DB.GetDialect().BooleanValue(false),
			OrgID:            query.OrgID,
			TeamID:           query.TeamID,
			TeamUID:          query.TeamUID,
			UserID:           query.UserID,
			UserUID:          userUID,
			External:         query.External,
			IsExternal:       dbHelper.DB.GetDialect().BooleanValue(true),
			AccessAll:        accessAll,
			AccessUserIDs:    accessUserIDs,
		}
		rawSQL, err := sqltemplate.Execute(getTeamMembersTemplate, sqlQuery)
		if err != nil {
			return err
		}

		return sess.SQL(rawSQL, sqlQuery.GetArgs()...).Find(&queryResult)
	})
	if err != nil {
		return nil, err
	}
	return queryResult, nil
}

// RegisterDelete registers a query to run when a team is deleted.
func (ss *xormStore) RegisterDelete(renderer teamdelete.Renderer) {
	ss.deleteRenderers = append(ss.deleteRenderers, renderer)
}

func execTemplate(sess *db.Session, tmpl *template.Template, query sqltemplate.SQLTemplate) error {
	rawSQL, err := sqltemplate.Execute(tmpl, query)
	if err != nil {
		return err
	}
	_, err = sess.Exec(append([]any{rawSQL}, query.GetArgs()...)...)
	return err
}
