package teamimpl

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/configprovider"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/tracing"
	iamapi "github.com/grafana/grafana/pkg/registry/apis/iam"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/org/orgimpl"
	"github.com/grafana/grafana/pkg/services/quota/quotaimpl"
	"github.com/grafana/grafana/pkg/services/serviceaccounts"
	"github.com/grafana/grafana/pkg/services/supportbundles/supportbundlestest"
	"github.com/grafana/grafana/pkg/services/team"
	"github.com/grafana/grafana/pkg/services/team/sortopts"
	"github.com/grafana/grafana/pkg/services/team/teamdelete"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/services/user/userimpl"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func TestIntegrationTeamCommandsAndQueries(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	t.Run("Testing Team commands and queries", func(t *testing.T) {
		sqlStore, cfg := db.InitTestDBWithCfg(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
		teamSvc, err := ProvideService(legacysql.NewDatabaseProvider(sqlStore), cfg, tracing.InitializeTracerForTest(), nil, iamapi.Features{})
		require.NoError(t, err)
		testUser := &user.SignedInUser{
			OrgID: 1,
			Permissions: map[int64]map[string][]string{
				1: {
					ac.ActionTeamsRead:         []string{ac.ScopeTeamsAll},
					ac.ActionOrgUsersRead:      []string{ac.ScopeUsersAll},
					serviceaccounts.ActionRead: []string{serviceaccounts.ScopeAll},
				},
			},
		}
		cfgProvider, err := configprovider.ProvideService(cfg)
		require.NoError(t, err)
		quotaService := quotaimpl.ProvideService(t.Context(), legacysql.NewDatabaseProvider(sqlStore), cfgProvider)
		orgSvc, err := orgimpl.ProvideService(legacysql.NewDatabaseProvider(sqlStore), cfg, quotaService)
		require.NoError(t, err)
		userSvc, err := userimpl.ProvideService(
			legacysql.NewDatabaseProvider(sqlStore), orgSvc, cfg, teamSvc, nil, tracing.InitializeTracerForTest(),
			quotaService, supportbundlestest.NewFakeBundleService(), nil,
		)
		require.NoError(t, err)

		t.Run("Given saved users and two teams", func(t *testing.T) {
			var userIds []int64
			var userUIDs []string
			const testOrgID int64 = 1
			var team1, team2 team.Team
			var usr *user.User
			var userCmd user.CreateUserCommand
			var err error
			var dbHelper *legacysql.LegacyDatabaseHelper

			setup := func() {
				dbHelper, err = legacysql.NewDatabaseProvider(sqlStore)(t.Context())
				require.NoError(t, err)
				for i := range 5 {
					userCmd = user.CreateUserCommand{
						Email: fmt.Sprint("user", i, "@test.com"),
						Name:  fmt.Sprint("user", i),
						Login: fmt.Sprint("loginuser", i),
					}
					usr, err = userSvc.Create(t.Context(), &userCmd)
					require.NoError(t, err)
					userIds = append(userIds, usr.ID)
					userUIDs = append(userUIDs, usr.UID)
				}

				team1Cmd := team.CreateTeamCommand{
					Name:  "group1 name",
					Email: "test1@test.com",
					OrgID: testOrgID,
				}
				team1, err = teamSvc.CreateTeam(t.Context(), &team1Cmd)
				require.NoError(t, err)

				team2Cmd := team.CreateTeamCommand{
					Name:  "group2 name",
					Email: "test2@test.com",
					OrgID: testOrgID,
				}
				team2, err = teamSvc.CreateTeam(t.Context(), &team2Cmd)
				require.NoError(t, err)
			}
			setup()

			t.Run("Should be able to create teams and add users", func(t *testing.T) {
				query := &team.SearchTeamsQuery{OrgID: testOrgID, Name: "group1 name", Page: 1, Limit: 10, SignedInUser: testUser}
				queryResult, err := teamSvc.SearchTeams(t.Context(), query)
				require.NoError(t, err)
				require.Equal(t, query.Page, 1)

				team1 := queryResult.Teams[0]
				require.Equal(t, team1.Name, "group1 name")
				require.Equal(t, team1.Email, "test1@test.com")
				require.Equal(t, team1.OrgID, testOrgID)
				require.EqualValues(t, team1.MemberCount, 0)

				err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
					err := AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[0], testOrgID, team1.ID, false, 0)
					if err != nil {
						return err
					}
					return AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[1], testOrgID, team1.ID, true, 0)
				})
				require.NoError(t, err)

				q1 := &team.GetTeamMembersQuery{OrgID: testOrgID, TeamID: team1.ID, SignedInUser: testUser}
				q1Result, err := teamSvc.GetTeamMembers(t.Context(), q1)
				require.NoError(t, err)
				require.Equal(t, 2, len(q1Result))
				require.Equal(t, q1Result[0].TeamID, team1.ID)
				require.Contains(t, userIds[:2], q1Result[0].UserID)
				require.Contains(t, userUIDs[:2], q1Result[0].UserUID)
				require.Equal(t, q1Result[0].Login, "loginuser0")
				require.Equal(t, q1Result[0].OrgID, testOrgID)
				require.Equal(t, q1Result[1].TeamID, team1.ID)
				require.Contains(t, userIds[:2], q1Result[1].UserID)
				require.Contains(t, userUIDs[:2], q1Result[1].UserUID)
				require.Equal(t, q1Result[1].Login, "loginuser1")
				require.Equal(t, q1Result[1].OrgID, testOrgID)
				require.Equal(t, q1Result[1].External, true)

				q2 := &team.GetTeamMembersQuery{OrgID: testOrgID, TeamID: team1.ID, External: true, SignedInUser: testUser}
				q2Result, err := teamSvc.GetTeamMembers(t.Context(), q2)
				require.NoError(t, err)
				require.Equal(t, len(q2Result), 1)
				require.Equal(t, q2Result[0].TeamID, team1.ID)
				require.Equal(t, q2Result[0].Login, "loginuser1")
				require.Equal(t, q2Result[0].OrgID, testOrgID)
				require.Equal(t, q2Result[0].External, true)

				queryResult, err = teamSvc.SearchTeams(t.Context(), query)
				require.NoError(t, err)
				team1 = queryResult.Teams[0]
				require.EqualValues(t, team1.MemberCount, 2)

				getTeamQuery := &team.GetTeamByIDQuery{OrgID: testOrgID, ID: team1.ID, SignedInUser: testUser}
				getTeamQueryResult, err := teamSvc.GetTeamByID(t.Context(), getTeamQuery)
				require.NoError(t, err)
				team1 = getTeamQueryResult
				require.Equal(t, team1.Name, "group1 name")
				require.Equal(t, team1.Email, "test1@test.com")
				require.Equal(t, team1.OrgID, testOrgID)
				require.EqualValues(t, team1.MemberCount, 2)

				getIDsQuery := &team.GetTeamIDsByUserQuery{OrgID: testOrgID, UserID: userIds[0]}
				getIDResult, getUIDResult, err := teamSvc.GetTeamIDsByUser(t.Context(), getIDsQuery)
				require.NoError(t, err)

				require.Equal(t, len(getIDResult), 1)
				require.Equal(t, getIDResult[0], team1.ID)

				require.Equal(t, len(getUIDResult), 1)
				require.Equal(t, getUIDResult[0], team1.UID)
			})

			t.Run("Should return latest auth module for users when getting team members", func(t *testing.T) {
				sqlStore = db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
				setup()
				userId := userIds[1]

				teamQuery := &team.SearchTeamsQuery{OrgID: testOrgID, Name: "group1 name", Page: 1, Limit: 10, SignedInUser: testUser}
				teamQueryResult, err := teamSvc.SearchTeams(t.Context(), teamQuery)
				require.NoError(t, err)
				require.Equal(t, teamQuery.Page, 1)

				team1 := teamQueryResult.Teams[0]

				err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
					return AddOrUpdateTeamMemberHook(dbHelper, sess, userId, testOrgID, team1.ID, true, 0)
				})
				require.NoError(t, err)

				memberQuery := &team.GetTeamMembersQuery{OrgID: testOrgID, TeamID: team1.ID, External: true, SignedInUser: testUser}
				memberQueryResult, err := teamSvc.GetTeamMembers(t.Context(), memberQuery)
				require.NoError(t, err)
				require.Equal(t, len(memberQueryResult), 1)
				require.Equal(t, memberQueryResult[0].TeamID, team1.ID)
				require.Equal(t, memberQueryResult[0].Login, "loginuser1")
				require.Equal(t, memberQueryResult[0].OrgID, testOrgID)
				require.Equal(t, memberQueryResult[0].External, true)
			})

			t.Run("Should be able to update users in a team", func(t *testing.T) {
				userId := userIds[0]

				err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
					return AddOrUpdateTeamMemberHook(dbHelper, sess, userId, testOrgID, team1.ID, false, 0)
				})
				require.NoError(t, err)

				qBeforeUpdate := &team.GetTeamMembersQuery{OrgID: testOrgID, TeamID: team1.ID, SignedInUser: testUser}
				qBeforeUpdateResult, err := teamSvc.GetTeamMembers(t.Context(), qBeforeUpdate)
				require.NoError(t, err)
				require.EqualValues(t, qBeforeUpdateResult[0].Permission, 0)

				err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
					return AddOrUpdateTeamMemberHook(dbHelper, sess, userId, testOrgID, team1.ID, false, team.PermissionTypeAdmin)
				})
				require.NoError(t, err)

				qAfterUpdate := &team.GetTeamMembersQuery{OrgID: testOrgID, TeamID: team1.ID, SignedInUser: testUser}
				qAfterUpdateResult, err := teamSvc.GetTeamMembers(t.Context(), qAfterUpdate)
				require.NoError(t, err)
				require.Equal(t, qAfterUpdateResult[0].Permission, team.PermissionTypeAdmin)
			})

			t.Run("Should default to member permission level when updating a user with invalid permission level", func(t *testing.T) {
				sqlStore = db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
				setup()
				userID := userIds[0]

				err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
					return AddOrUpdateTeamMemberHook(dbHelper, sess, userID, testOrgID, team1.ID, false, 0)
				})
				require.NoError(t, err)

				qBeforeUpdate := &team.GetTeamMembersQuery{OrgID: testOrgID, TeamID: team1.ID, SignedInUser: testUser}
				qBeforeUpdateResult, err := teamSvc.GetTeamMembers(t.Context(), qBeforeUpdate)
				require.NoError(t, err)
				require.EqualValues(t, qBeforeUpdateResult[0].Permission, 0)

				invalidPermissionLevel := 2
				err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
					return AddOrUpdateTeamMemberHook(dbHelper, sess, userID, testOrgID, team1.ID, false, team.PermissionType(invalidPermissionLevel))
				})
				require.NoError(t, err)

				qAfterUpdate := &team.GetTeamMembersQuery{OrgID: testOrgID, TeamID: team1.ID, SignedInUser: testUser}
				qAfterUpdateResult, err := teamSvc.GetTeamMembers(t.Context(), qAfterUpdate)
				require.NoError(t, err)
				require.EqualValues(t, qAfterUpdateResult[0].Permission, 0)
			})

			t.Run("Should be able to search for teams", func(t *testing.T) {
				// Use mixed-case to test case-insensitive search.
				query := &team.SearchTeamsQuery{OrgID: testOrgID, Query: "GrOuP", Page: 1, SignedInUser: testUser}
				queryResult, err := teamSvc.SearchTeams(t.Context(), query)
				require.NoError(t, err)
				require.Equal(t, len(queryResult.Teams), 2)
				require.EqualValues(t, queryResult.TotalCount, 2)

				query2 := &team.SearchTeamsQuery{OrgID: testOrgID, Query: "", SignedInUser: testUser}
				require.Equal(t, len(queryResult.Teams), 2)
				query2Result, err := teamSvc.SearchTeams(t.Context(), query2)
				require.NoError(t, err)
				require.Equal(t, len(query2Result.Teams), 2)
			})

			t.Run("Should be able to sort teams by descending member count order", func(t *testing.T) {
				sortOpts, err := sortopts.ParseSortQueryParam("memberCount-desc")
				require.NoError(t, err)

				// Add a team member
				err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
					err := AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[2], testOrgID, team1.ID, false, 0)
					if err != nil {
						return err
					}
					err = AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[3], testOrgID, team1.ID, false, 0)
					if err != nil {
						return err
					}
					return AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[2], testOrgID, team2.ID, false, 0)
				})
				require.NoError(t, err)
				defer func() {
					err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
						err := RemoveTeamMemberHook(dbHelper, sess, &team.RemoveTeamMemberCommand{OrgID: testOrgID, UserID: userIds[2], TeamID: team1.ID})
						if err != nil {
							return err
						}
						err = RemoveTeamMemberHook(dbHelper, sess, &team.RemoveTeamMemberCommand{OrgID: testOrgID, UserID: userIds[3], TeamID: team1.ID})
						if err != nil {
							return err
						}
						return RemoveTeamMemberHook(dbHelper, sess, &team.RemoveTeamMemberCommand{OrgID: testOrgID, UserID: userIds[2], TeamID: team2.ID})
					})
					require.NoError(t, err)
				}()

				query := &team.SearchTeamsQuery{OrgID: testOrgID, SortOpts: sortOpts, SignedInUser: testUser}
				queryResult, err := teamSvc.SearchTeams(t.Context(), query)
				require.NoError(t, err)
				require.Equal(t, len(queryResult.Teams), 2)
				require.EqualValues(t, queryResult.TotalCount, 2)
				require.Greater(t, queryResult.Teams[0].MemberCount, queryResult.Teams[1].MemberCount)
			})

			t.Run("Should be able to sort teams by descending name order", func(t *testing.T) {
				sortOpts, err := sortopts.ParseSortQueryParam("name-desc")
				require.NoError(t, err)

				query := &team.SearchTeamsQuery{OrgID: testOrgID, SortOpts: sortOpts, SignedInUser: testUser}
				queryResult, err := teamSvc.SearchTeams(t.Context(), query)
				require.NoError(t, err)
				require.Equal(t, len(queryResult.Teams), 2)
				require.EqualValues(t, queryResult.TotalCount, 2)
				require.Equal(t, queryResult.Teams[0].Name, team2.Name)
				require.Equal(t, queryResult.Teams[1].Name, team1.Name)
			})

			t.Run("Should be able to query teams by ids", func(t *testing.T) {
				allTeamsQuery := &team.SearchTeamsQuery{OrgID: testOrgID, Query: "", SignedInUser: testUser}
				allTeamsQueryResult, err := teamSvc.SearchTeams(t.Context(), allTeamsQuery)
				require.NoError(t, err)
				require.Equal(t, len(allTeamsQueryResult.Teams), 2)

				teamIds := make([]int64, 0, len(allTeamsQueryResult.Teams))
				for _, team := range allTeamsQueryResult.Teams {
					teamIds = append(teamIds, team.ID)
				}

				query := &team.SearchTeamsQuery{OrgID: testOrgID, SignedInUser: testUser, TeamIds: teamIds}
				queryResult, err := teamSvc.SearchTeams(t.Context(), query)
				require.NoError(t, err)
				require.Equal(t, len(queryResult.Teams), 2)
				require.EqualValues(t, queryResult.TotalCount, 2)
				require.Equal(t, queryResult.Teams[0].ID, teamIds[0])
				require.Equal(t, queryResult.Teams[1].ID, teamIds[1])

				// Filtering by a single team id must also filter TotalCount, not
				// return the unfiltered org total.
				singleQuery := &team.SearchTeamsQuery{OrgID: testOrgID, SignedInUser: testUser, TeamIds: []int64{teamIds[0]}}
				singleQueryResult, err := teamSvc.SearchTeams(t.Context(), singleQuery)
				require.NoError(t, err)
				require.Len(t, singleQueryResult.Teams, 1)
				require.EqualValues(t, singleQueryResult.TotalCount, 1)
				require.Equal(t, singleQueryResult.Teams[0].ID, teamIds[0])
			})

			t.Run("Should be able to query teams by UIDs", func(t *testing.T) {
				allTeamsQuery := &team.SearchTeamsQuery{OrgID: testOrgID, Query: "", SignedInUser: testUser}
				allTeamsQueryResult, err := teamSvc.SearchTeams(t.Context(), allTeamsQuery)
				require.NoError(t, err)
				require.Equal(t, len(allTeamsQueryResult.Teams), 2)

				teamUIDs := make([]string, 0, len(allTeamsQueryResult.Teams))
				for _, tm := range allTeamsQueryResult.Teams {
					teamUIDs = append(teamUIDs, tm.UID)
				}

				query := &team.SearchTeamsQuery{OrgID: testOrgID, SignedInUser: testUser, UIDs: teamUIDs}
				queryResult, err := teamSvc.SearchTeams(t.Context(), query)
				require.NoError(t, err)
				require.Len(t, queryResult.Teams, 2)
				require.EqualValues(t, queryResult.TotalCount, 2)
				assert.Contains(t, teamUIDs, queryResult.Teams[0].UID)
				assert.Contains(t, teamUIDs, queryResult.Teams[1].UID)

				// Filtering by a single UID must also filter TotalCount, not
				// return the unfiltered org total.
				singleQuery := &team.SearchTeamsQuery{OrgID: testOrgID, SignedInUser: testUser, UIDs: []string{teamUIDs[0]}}
				singleQueryResult, err := teamSvc.SearchTeams(t.Context(), singleQuery)
				require.NoError(t, err)
				require.Len(t, singleQueryResult.Teams, 1)
				require.EqualValues(t, singleQueryResult.TotalCount, 1)
				require.Equal(t, singleQueryResult.Teams[0].UID, teamUIDs[0])
			})

			t.Run("Should be able to query teams by member UID", func(t *testing.T) {
				// setup appends on every DB reset, so the last user belongs to the current DB.
				memberID, memberUID := userIds[len(userIds)-1], userUIDs[len(userUIDs)-1]
				err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
					if err := AddOrUpdateTeamMemberHook(dbHelper, sess, memberID, testOrgID, team1.ID, false, 0); err != nil {
						return err
					}
					return AddOrUpdateTeamMemberHook(dbHelper, sess, memberID, testOrgID, team2.ID, false, 0)
				})
				require.NoError(t, err)
				defer func() {
					err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
						if err := RemoveTeamMemberHook(dbHelper, sess, &team.RemoveTeamMemberCommand{OrgID: testOrgID, UserID: memberID, TeamID: team1.ID}); err != nil {
							return err
						}
						return RemoveTeamMemberHook(dbHelper, sess, &team.RemoveTeamMemberCommand{OrgID: testOrgID, UserID: memberID, TeamID: team2.ID})
					})
					require.NoError(t, err)
				}()

				// TotalCount comes from a separate count query, so it must apply the member filter too.
				pageResult, err := teamSvc.SearchTeams(t.Context(), &team.SearchTeamsQuery{OrgID: testOrgID, SignedInUser: testUser, MemberUID: memberUID, Limit: 1, Page: 1})
				require.NoError(t, err)
				require.Len(t, pageResult.Teams, 1)
				require.EqualValues(t, 2, pageResult.TotalCount)

				nameResult, err := teamSvc.SearchTeams(t.Context(), &team.SearchTeamsQuery{OrgID: testOrgID, SignedInUser: testUser, MemberUID: memberUID, Name: team2.Name, Limit: 10, Page: 1})
				require.NoError(t, err)
				require.Len(t, nameResult.Teams, 1)
				require.EqualValues(t, 1, nameResult.TotalCount)
				require.Equal(t, team2.UID, nameResult.Teams[0].UID)

				missingResult, err := teamSvc.SearchTeams(t.Context(), &team.SearchTeamsQuery{OrgID: testOrgID, SignedInUser: testUser, MemberUID: "no-such-user", Limit: 10, Page: 1})
				require.NoError(t, err)
				require.Empty(t, missingResult.Teams)
				require.Zero(t, missingResult.TotalCount)
			})

			t.Run("Should be able to get a user's team memberships by user UID", func(t *testing.T) {
				// setup appends on every DB reset, so the last users belong to the current DB.
				memberID, memberUID := userIds[len(userIds)-1], userUIDs[len(userUIDs)-1]
				otherID := userIds[len(userIds)-2]
				err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
					if err := AddOrUpdateTeamMemberHook(dbHelper, sess, memberID, testOrgID, team1.ID, true, team.PermissionTypeAdmin); err != nil {
						return err
					}
					if err := AddOrUpdateTeamMemberHook(dbHelper, sess, memberID, testOrgID, team2.ID, false, team.PermissionTypeMember); err != nil {
						return err
					}
					return AddOrUpdateTeamMemberHook(dbHelper, sess, otherID, testOrgID, team2.ID, true, team.PermissionTypeMember)
				})
				require.NoError(t, err)
				defer func() {
					err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
						for _, m := range []struct{ userID, teamID int64 }{{memberID, team1.ID}, {memberID, team2.ID}, {otherID, team2.ID}} {
							if err := RemoveTeamMemberHook(dbHelper, sess, &team.RemoveTeamMemberCommand{OrgID: testOrgID, UserID: m.userID, TeamID: m.teamID}); err != nil {
								return err
							}
						}
						return nil
					})
					require.NoError(t, err)
				}()

				all, err := teamSvc.GetUserTeamMembershipsByUID(t.Context(), &team.GetUserTeamMembershipsByUIDQuery{OrgID: testOrgID, UserUID: memberUID})
				require.NoError(t, err)
				require.ElementsMatch(t, []team.UserTeamMembership{
					{TeamID: team1.ID, TeamUID: team1.UID, External: true, Permission: team.PermissionTypeAdmin},
					{TeamID: team2.ID, TeamUID: team2.UID, External: false, Permission: team.PermissionTypeMember},
				}, all)

				external, err := teamSvc.GetUserTeamMembershipsByUID(t.Context(), &team.GetUserTeamMembershipsByUIDQuery{OrgID: testOrgID, UserUID: memberUID, External: true})
				require.NoError(t, err)
				require.Equal(t, []team.UserTeamMembership{
					{TeamID: team1.ID, TeamUID: team1.UID, External: true, Permission: team.PermissionTypeAdmin},
				}, external)

				otherOrg, err := teamSvc.GetUserTeamMembershipsByUID(t.Context(), &team.GetUserTeamMembershipsByUIDQuery{OrgID: testOrgID + 1, UserUID: memberUID})
				require.NoError(t, err)
				require.Empty(t, otherOrg)

				_, err = teamSvc.GetUserTeamMembershipsByUID(t.Context(), &team.GetUserTeamMembershipsByUIDQuery{OrgID: testOrgID})
				require.ErrorContains(t, err, "user UID is required")
			})

			t.Run("Should be able to return all teams a user is member of", func(t *testing.T) {
				sqlStore = db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
				setup()
				groupId := team2.ID
				err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
					return AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[0], testOrgID, groupId, false, 0)
				})
				require.NoError(t, err)

				caller := &user.SignedInUser{
					OrgID:       testOrgID,
					Permissions: map[int64]map[string][]string{testOrgID: {ac.ActionOrgUsersRead: {ac.ScopeUsersAll}, ac.ActionTeamsRead: {ac.ScopeTeamsAll}}},
				}
				query := &team.GetTeamsByUserQuery{
					OrgID:        testOrgID,
					UserID:       userIds[0],
					SignedInUser: caller,
				}
				queryResult, err := teamSvc.GetTeamsByUser(t.Context(), query)
				require.NoError(t, err)
				require.Equal(t, len(queryResult), 1)
				require.Equal(t, queryResult[0].Name, "group2 name")
				require.Equal(t, queryResult[0].Email, "test2@test.com")

				query.OrgID = testOrgID + 1
				queryResult, err = teamSvc.GetTeamsByUser(t.Context(), query)
				require.NoError(t, err)
				require.Empty(t, queryResult)

				query.OrgID = testOrgID
				caller.Permissions[testOrgID][ac.ActionTeamsRead] = []string{fmt.Sprintf("teams:id:%d", team1.ID)}
				queryResult, err = teamSvc.GetTeamsByUser(t.Context(), query)
				require.NoError(t, err)
				require.Empty(t, queryResult)

				caller.Permissions[testOrgID][ac.ActionTeamsRead] = []string{fmt.Sprintf("teams:id:%d", team2.ID)}
				queryResult, err = teamSvc.GetTeamsByUser(t.Context(), query)
				require.NoError(t, err)
				require.Len(t, queryResult, 1)
				require.Equal(t, team2.ID, queryResult[0].ID)
			})

			t.Run("Should be able to remove users from a group", func(t *testing.T) {
				err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
					return AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[0], testOrgID, team1.ID, false, 0)
				})
				require.NoError(t, err)

				err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
					return RemoveTeamMemberHook(dbHelper, sess, &team.RemoveTeamMemberCommand{OrgID: testOrgID, TeamID: team1.ID, UserID: userIds[0]})
				})
				require.NoError(t, err)

				q2 := &team.GetTeamMembersQuery{OrgID: testOrgID, TeamID: team1.ID, SignedInUser: testUser}
				q2Result, err := teamSvc.GetTeamMembers(t.Context(), q2)
				require.NoError(t, err)
				require.Equal(t, len(q2Result), 0)
			})

			t.Run("Should have empty teams", func(t *testing.T) {
				err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
					return AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[0], testOrgID, team1.ID, false, team.PermissionTypeAdmin)
				})
				require.NoError(t, err)

				t.Run("A user should be able to remove the admin permission for the last admin", func(t *testing.T) {
					err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
						return AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[0], testOrgID, team1.ID, false, 0)
					})
					require.NoError(t, err)
				})

				t.Run("A user should be able to remove the last member", func(t *testing.T) {
					err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
						return RemoveTeamMemberHook(dbHelper, sess, &team.RemoveTeamMemberCommand{OrgID: testOrgID, TeamID: team1.ID, UserID: userIds[0]})
					})
					require.NoError(t, err)
				})

				t.Run("A user should be able to remove the admin permission if there are other admins", func(t *testing.T) {
					sqlStore = db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
					setup()

					err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
						err := AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[0], testOrgID, team1.ID, false, team.PermissionTypeAdmin)
						if err != nil {
							return err
						}
						return AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[1], testOrgID, team1.ID, false, team.PermissionTypeAdmin)
					})
					require.NoError(t, err)
					err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
						return AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[0], testOrgID, team1.ID, false, 0)
					})
					require.NoError(t, err)
				})
			})

			t.Run("Should not return hidden users in team member count", func(t *testing.T) {
				sqlStore = db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
				setup()
				signedInUser := &user.SignedInUser{
					Login: "loginuser0",
					OrgID: testOrgID,
					Permissions: map[int64]map[string][]string{
						testOrgID: {
							ac.ActionTeamsRead:    []string{ac.ScopeTeamsAll},
							ac.ActionOrgUsersRead: []string{ac.ScopeUsersAll},
						},
					},
				}
				hiddenUsers := map[string]struct{}{"loginuser0": {}, "loginuser1": {}}

				teamId := team1.ID
				err = sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
					err := AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[0], testOrgID, teamId, false, 0)
					if err != nil {
						return err
					}
					err = AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[1], testOrgID, teamId, false, 0)
					if err != nil {
						return err
					}
					return AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[2], testOrgID, teamId, false, 0)
				})

				searchQuery := &team.SearchTeamsQuery{OrgID: testOrgID, Page: 1, Limit: 10, SignedInUser: signedInUser, HiddenUsers: hiddenUsers}
				searchQueryResult, err := teamSvc.SearchTeams(t.Context(), searchQuery)
				require.NoError(t, err)
				require.Equal(t, len(searchQueryResult.Teams), 2)
				team1 := searchQueryResult.Teams[0]
				require.EqualValues(t, team1.MemberCount, 2)

				getTeamQuery := &team.GetTeamByIDQuery{OrgID: testOrgID, ID: teamId, SignedInUser: signedInUser, HiddenUsers: hiddenUsers}
				getTeamQueryResult, err := teamSvc.GetTeamByID(t.Context(), getTeamQuery)
				require.NoError(t, err)
				require.EqualValues(t, getTeamQueryResult.MemberCount, 2)
			})

			t.Run("Should be able to exclude service accounts from teamembers", func(t *testing.T) {
				sqlStore = db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
				cfgProvider, err := configprovider.ProvideService(cfg)
				require.NoError(t, err)
				quotaService := quotaimpl.ProvideService(t.Context(), legacysql.NewDatabaseProvider(sqlStore), cfgProvider)
				orgSvc, err := orgimpl.ProvideService(legacysql.NewDatabaseProvider(sqlStore), cfg, quotaService)
				require.NoError(t, err)
				userSvc, err := userimpl.ProvideService(
					legacysql.NewDatabaseProvider(sqlStore), orgSvc, cfg, teamSvc, nil, tracing.InitializeTracerForTest(),
					quotaService, supportbundlestest.NewFakeBundleService(), nil,
				)
				require.NoError(t, err)
				setup()
				userCmd = user.CreateUserCommand{
					Email:            fmt.Sprint("sa", 1, "@test.com"),
					Name:             fmt.Sprint("sa", 1),
					Login:            fmt.Sprint("login-sa", 1),
					IsServiceAccount: true,
				}
				serviceAccount, err := userSvc.Create(t.Context(), &userCmd)
				require.NoError(t, err)

				groupId := team2.ID
				dbErr := sqlStore.WithDbSession(t.Context(), func(sess *db.Session) error {
					// add service account to team
					err := AddOrUpdateTeamMemberHook(dbHelper, sess, serviceAccount.ID, testOrgID, groupId, false, 0)
					if err != nil {
						return err
					}
					// add user to team
					return AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[0], testOrgID, groupId, false, 0)
				})
				require.NoError(t, dbErr)

				teamMembersQuery := &team.GetTeamMembersQuery{
					OrgID:        testOrgID,
					SignedInUser: testUser,
					TeamID:       groupId,
				}
				teamMembersQueryResult, err := teamSvc.GetTeamMembers(t.Context(), teamMembersQuery)
				require.NoError(t, err)
				// should not receive service account from query
				require.Equal(t, len(teamMembersQueryResult), 1)
			})
		})
	})
}

func TestIntegrationTeamNameUniqueness(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	const orgID int64 = 1
	store, cfg := db.InitTestDBWithCfg(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	teamSvc, err := ProvideService(legacysql.NewDatabaseProvider(store), cfg, tracing.InitializeTracerForTest(), nil, iamapi.Features{})
	require.NoError(t, err)

	created, err := teamSvc.CreateTeam(t.Context(), &team.CreateTeamCommand{Name: "team-name-uniqueness", OrgID: orgID})
	require.NoError(t, err)

	// Name uniqueness comes from the unique index, so losing the insert race is a
	// typed conflict rather than the raw driver error that the API turns into a 500.
	_, err = teamSvc.CreateTeam(t.Context(), &team.CreateTeamCommand{Name: created.Name, OrgID: orgID})
	require.ErrorIs(t, err, team.ErrTeamNameTaken)

	other, err := teamSvc.CreateTeam(t.Context(), &team.CreateTeamCommand{Name: "team-name-uniqueness-other", OrgID: orgID})
	require.NoError(t, err)

	err = teamSvc.UpdateTeam(t.Context(), &team.UpdateTeamCommand{ID: other.ID, OrgID: orgID, Name: created.Name})
	require.ErrorIs(t, err, team.ErrTeamNameTaken)

	// Renaming a team to its own name stays valid.
	err = teamSvc.UpdateTeam(t.Context(), &team.UpdateTeamCommand{ID: other.ID, OrgID: orgID, Name: other.Name})
	require.NoError(t, err)
}

func TestIntegrationSQLStore_DeleteRenderers(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	const orgID int64 = 1
	type deleteRecord struct {
		OrgID  int64  `xorm:"org_id"`
		TeamID int64  `xorm:"team_id"`
		Marker string `xorm:"marker"`
	}

	setup := func(t *testing.T) (db.DB, *Service, team.Team) {
		t.Helper()
		store, cfg := db.InitTestDBWithCfg(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
		err := store.WithDbSession(t.Context(), func(sess *db.Session) error {
			if _, err := sess.Exec("DROP TABLE IF EXISTS team_delete_renderer_test"); err != nil {
				return err
			}
			_, err := sess.Exec("CREATE TABLE team_delete_renderer_test (org_id INTEGER, team_id INTEGER, marker TEXT)")
			return err
		})
		require.NoError(t, err)
		// InitTestDB hands back a package-shared database on postgres and mysql, so
		// drop the scratch table rather than leaving it for later tests to inherit.
		t.Cleanup(func() {
			err := store.WithDbSession(context.WithoutCancel(t.Context()), func(sess *db.Session) error {
				_, err := sess.Exec("DROP TABLE IF EXISTS team_delete_renderer_test")
				return err
			})
			require.NoError(t, err)
		})

		teamSvc, err := ProvideService(legacysql.NewDatabaseProvider(store), cfg, tracing.InitializeTracerForTest(), nil, iamapi.Features{})
		require.NoError(t, err)
		created, err := teamSvc.CreateTeam(t.Context(), &team.CreateTeamCommand{
			Name:  "delete-renderer-test",
			OrgID: orgID,
		})
		require.NoError(t, err)
		return store, teamSvc, created
	}

	renderInsert := func(marker string) teamdelete.Renderer {
		return func(dbHelper *legacysql.LegacyDatabaseHelper, orgID, teamID int64) (teamdelete.Query, error) {
			return teamdelete.Query{
				SQL: "INSERT INTO " + dbHelper.DB.Quote(dbHelper.Table("team_delete_renderer_test")) +
					" (org_id, team_id, marker) VALUES (?, ?, ?)",
				Args: []any{orgID, teamID, marker},
			}, nil
		}
	}

	readRecords := func(t *testing.T, store db.DB) []deleteRecord {
		t.Helper()
		var records []deleteRecord
		err := store.WithDbSession(t.Context(), func(sess *db.Session) error {
			return sess.Table("team_delete_renderer_test").Find(&records)
		})
		require.NoError(t, err)
		return records
	}

	t.Run("executes rendered SQL with supplied arguments", func(t *testing.T) {
		store, teamSvc, created := setup(t)
		teamSvc.RegisterDelete(renderInsert("rendered"))

		err := teamSvc.DeleteTeam(t.Context(), &team.DeleteTeamCommand{OrgID: orgID, ID: created.ID})
		require.NoError(t, err)
		require.Equal(t, []deleteRecord{{OrgID: orgID, TeamID: created.ID, Marker: "rendered"}}, readRecords(t, store))
	})

	t.Run("rolls back when a renderer fails", func(t *testing.T) {
		store, teamSvc, created := setup(t)
		teamSvc.RegisterDelete(renderInsert("rolled-back"))
		renderErr := errors.New("render delete query")
		teamSvc.RegisterDelete(func(_ *legacysql.LegacyDatabaseHelper, _, _ int64) (teamdelete.Query, error) {
			return teamdelete.Query{}, renderErr
		})

		err := teamSvc.DeleteTeam(t.Context(), &team.DeleteTeamCommand{OrgID: orgID, ID: created.ID})
		require.ErrorIs(t, err, renderErr)
		require.Empty(t, readRecords(t, store))
		persisted, err := teamSvc.GetTeamByID(t.Context(), &team.GetTeamByIDQuery{OrgID: orgID, ID: created.ID})
		require.NoError(t, err)
		require.Equal(t, created.ID, persisted.ID)
	})
}

func TestIntegrationSQLStore_SearchTeams(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	type searchTeamsTestCase struct {
		desc              string
		query             *team.SearchTeamsQuery
		expectedTeamCount int
	}

	tests := []searchTeamsTestCase{
		{
			desc: "should return all teams",
			query: &team.SearchTeamsQuery{
				OrgID: 1,
				SignedInUser: &user.SignedInUser{
					OrgID:       1,
					Permissions: map[int64]map[string][]string{1: {ac.ActionTeamsRead: {ac.ScopeTeamsAll}}},
				},
			},
			expectedTeamCount: 10,
		},
		{
			desc: "should return no teams",
			query: &team.SearchTeamsQuery{
				OrgID: 1,
				SignedInUser: &user.SignedInUser{
					OrgID:       1,
					Permissions: map[int64]map[string][]string{1: {ac.ActionTeamsRead: {""}}},
				},
			},
			expectedTeamCount: 0,
		},
		{
			desc: "should return some teams",
			query: &team.SearchTeamsQuery{
				OrgID: 1,
				SignedInUser: &user.SignedInUser{
					OrgID: 1,
					Permissions: map[int64]map[string][]string{1: {ac.ActionTeamsRead: {
						"teams:id:1",
						"teams:id:5",
						"teams:id:9",
					}}},
				},
			},
			expectedTeamCount: 3,
		},
	}

	store, cfg := db.InitTestDBWithCfg(t, db.InitTestDBOpt{}) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	teamSvc, err := ProvideService(legacysql.NewDatabaseProvider(store), cfg, tracing.InitializeTracerForTest(), nil, iamapi.Features{})
	require.NoError(t, err)

	// Seed 10 teams
	for i := 1; i <= 10; i++ {
		teamCmd := team.CreateTeamCommand{
			Name:  fmt.Sprintf("team-%d", i),
			Email: fmt.Sprintf("team-%d@example.org", i),
			OrgID: 1,
		}
		_, err := teamSvc.CreateTeam(t.Context(), &teamCmd)
		require.NoError(t, err)
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			queryResult, err := teamSvc.SearchTeams(t.Context(), tt.query)
			require.NoError(t, err)
			assert.Len(t, queryResult.Teams, tt.expectedTeamCount)
			assert.Equal(t, queryResult.TotalCount, int64(tt.expectedTeamCount))

			castSignedInUser := tt.query.SignedInUser.(*user.SignedInUser)
			if !hasWildcardScope(castSignedInUser, ac.ActionTeamsRead) {
				for _, team := range queryResult.Teams {
					assert.Contains(t, castSignedInUser.Permissions[castSignedInUser.OrgID][ac.ActionTeamsRead], fmt.Sprintf("teams:id:%d", team.ID))
				}
			}
		})
	}
}

// TestSQLStore_GetTeamMembers_ACFilter tests the accesscontrol filtering of
// team members based on the signed in user permissions
func TestIntegrationSQLStore_GetTeamMembers_ACFilter(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	testOrgID := int64(2)
	userIds := make([]int64, 4)

	// Seed 2 teams with 2 members
	setup := func(store db.DB, cfg *setting.Cfg) {
		dbHelper, err := legacysql.NewDatabaseProvider(store)(t.Context())
		require.NoError(t, err)

		teamSvc, err := ProvideService(legacysql.NewDatabaseProvider(store), cfg, tracing.InitializeTracerForTest(), nil, iamapi.Features{})
		require.NoError(t, err)

		team1Cmd := team.CreateTeamCommand{
			Name:  "group1 name",
			Email: "test1@example.org",
			OrgID: testOrgID,
		}
		team1, errCreateTeam := teamSvc.CreateTeam(t.Context(), &team1Cmd)
		require.NoError(t, errCreateTeam)

		team2Cmd := team.CreateTeamCommand{
			Name:  "group2 name",
			Email: "test2@example.org",
			OrgID: testOrgID,
		}
		team2, errCreateTeam := teamSvc.CreateTeam(t.Context(), &team2Cmd)
		require.NoError(t, errCreateTeam)

		cfgProvider, err := configprovider.ProvideService(cfg)
		require.NoError(t, err)
		quotaService := quotaimpl.ProvideService(t.Context(), legacysql.NewDatabaseProvider(store), cfgProvider)
		orgSvc, err := orgimpl.ProvideService(legacysql.NewDatabaseProvider(store), cfg, quotaService)
		require.NoError(t, err)
		userSvc, err := userimpl.ProvideService(
			legacysql.NewDatabaseProvider(store), orgSvc, cfg, teamSvc, nil, tracing.InitializeTracerForTest(),
			quotaService, supportbundlestest.NewFakeBundleService(), nil,
		)
		require.NoError(t, err)

		for i := range 4 {
			userCmd := user.CreateUserCommand{
				Email: fmt.Sprint("user", i, "@example.org"),
				Name:  fmt.Sprint("user", i),
				Login: fmt.Sprint("loginuser", i),
			}
			user, errCreateUser := userSvc.Create(t.Context(), &userCmd)
			require.NoError(t, errCreateUser)
			userIds[i] = user.ID
		}

		errAddMembers := store.WithDbSession(t.Context(), func(sess *db.Session) error {
			err := AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[0], testOrgID, team1.ID, false, 0)
			if err != nil {
				return err
			}
			err = AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[1], testOrgID, team1.ID, false, 0)
			if err != nil {
				return err
			}
			err = AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[2], testOrgID, team2.ID, false, 0)
			if err != nil {
				return err
			}
			return AddOrUpdateTeamMemberHook(dbHelper, sess, userIds[3], testOrgID, team2.ID, false, 0)
		})
		require.NoError(t, errAddMembers)
	}

	store, cfg := db.InitTestDBWithCfg(t, db.InitTestDBOpt{}) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	setup(store, cfg)
	teamSvc, err := ProvideService(legacysql.NewDatabaseProvider(store), cfg, tracing.InitializeTracerForTest(), nil, iamapi.Features{})
	require.NoError(t, err)

	type getTeamMembersTestCase struct {
		desc             string
		query            *team.GetTeamMembersQuery
		expectedNumUsers int
	}

	tests := []getTeamMembersTestCase{
		{
			desc: "should return all team members",
			query: &team.GetTeamMembersQuery{
				OrgID: testOrgID,
				SignedInUser: &user.SignedInUser{
					OrgID:       testOrgID,
					Permissions: map[int64]map[string][]string{testOrgID: {ac.ActionOrgUsersRead: {ac.ScopeUsersAll}}},
				},
			},
			expectedNumUsers: 4,
		},
		{
			desc: "should return no team members",
			query: &team.GetTeamMembersQuery{
				OrgID: testOrgID,
				SignedInUser: &user.SignedInUser{
					OrgID:       testOrgID,
					Permissions: map[int64]map[string][]string{testOrgID: {ac.ActionOrgUsersRead: {""}}},
				},
			},
			expectedNumUsers: 0,
		},
		{
			desc: "should return some team members",
			query: &team.GetTeamMembersQuery{
				OrgID: testOrgID,
				SignedInUser: &user.SignedInUser{
					OrgID: testOrgID,
					Permissions: map[int64]map[string][]string{testOrgID: {ac.ActionOrgUsersRead: {
						ac.Scope("users", "id", fmt.Sprintf("%d", userIds[0])),
						ac.Scope("users", "id", fmt.Sprintf("%d", userIds[2])),
						ac.Scope("users", "id", fmt.Sprintf("%d", userIds[3])),
					}}},
				},
			},
			expectedNumUsers: 3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			queryResult, err := teamSvc.GetTeamMembers(t.Context(), tt.query)
			require.NoError(t, err)
			assert.Len(t, queryResult, tt.expectedNumUsers)

			if !hasWildcardScope(tt.query.SignedInUser, ac.ActionOrgUsersRead) {
				for _, member := range queryResult {
					assert.Contains(t,
						tt.query.SignedInUser.GetPermissions()[ac.ActionOrgUsersRead],
						ac.Scope("users", "id", fmt.Sprintf("%d", member.UserID)),
					)
				}
			}
		})
	}
}

func hasWildcardScope(user identity.Requester, action string) bool {
	for _, scope := range user.GetPermissions()[action] {
		if strings.HasSuffix(scope, ":*") {
			return true
		}
	}
	return false
}
