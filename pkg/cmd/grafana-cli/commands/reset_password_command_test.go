package commands

import (
	"context"
	"errors"
	"flag"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v2"

	"github.com/grafana/grafana/pkg/cmd/grafana-cli/utils"
	"github.com/grafana/grafana/pkg/server"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/services/user/usertest"
	"github.com/grafana/grafana/pkg/setting"
)

func TestAdminFilterWhereCondition(t *testing.T) {
	// "is_admin = 1" is invalid on PostgreSQL where is_admin is a boolean column.
	// Condition must use a placeholder with Params: true.
	f := &adminFilter{}
	wc := f.WhereCondition()
	require.NotNil(t, wc)
	require.Contains(t, wc.Condition, "?", "condition must use a parameter placeholder, not a hardcoded integer")
	require.Equal(t, true, wc.Params)
}

func TestResetPassword(t *testing.T) {
	tests := map[string]struct {
		UserID    int64
		IsAdmin   bool
		ExpectErr error
	}{
		"basic success": {
			DefaultAdminUserId,
			true,
			nil,
		},
		"default user is not an admin": {
			DefaultAdminUserId,
			false,
			ErrMustBeAdmin,
		},
		"random user is not an admin": {
			11,
			false,
			ErrMustBeAdmin,
		},
		"random user is an admin": {
			11,
			true,
			nil,
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			svc := &usertest.FakeUserService{}
			svc.ExpectedUser = &user.User{
				IsAdmin: test.IsAdmin,
			}
			err := resetPassword(test.UserID, "s00pers3cure!", svc)
			if test.ExpectErr != nil {
				require.EqualError(t, err, test.ExpectErr.Error())
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestResetPasswordCommand(t *testing.T) {
	errDB := errors.New("database is locked")

	tests := map[string]struct {
		getErr    error
		updateErr error
		expectErr error
	}{
		"success": {},
		"same password as before": {
			updateErr: user.ErrNewPasswordSameAsOld.Errorf("new password cannot be the same as the current password"),
			expectErr: user.ErrNewPasswordSameAsOld,
		},
		"update fails": {
			updateErr: errDB,
			expectErr: errDB,
		},
		"admin user cannot be found": {
			getErr:    user.ErrUserNotFound,
			expectErr: ErrAdminCannotBeFound,
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			svc := &getByIDErrUserService{
				FakeUserService: &usertest.FakeUserService{
					ExpectedUser: &user.User{IsAdmin: true},
					UpdateFn: func(context.Context, *user.UpdateUserCommand) error {
						return test.updateErr
					},
				},
				getErr: test.getErr,
			}
			runner := server.Runner{Cfg: setting.NewCfg(), UserService: svc}

			err := resetPasswordCommand(newResetPasswordCommandLine(t, "s00pers3cure!"), runner)
			if test.expectErr != nil {
				require.ErrorIs(t, err, test.expectErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func newResetPasswordCommandLine(t *testing.T, password string) utils.CommandLine {
	t.Helper()
	flagSet := flag.NewFlagSet("reset-admin-password", flag.ContinueOnError)
	flagSet.Int("user-id", DefaultAdminUserId, "")
	flagSet.Bool("password-from-stdin", false, "")
	require.NoError(t, flagSet.Parse([]string{password}))
	return &utils.ContextCommandLine{Context: cli.NewContext(&cli.App{}, flagSet, nil)}
}

// getByIDErrUserService fails only GetByID, so listing the admins still works.
type getByIDErrUserService struct {
	*usertest.FakeUserService
	getErr error
}

func (s *getByIDErrUserService) GetByID(ctx context.Context, query *user.GetUserByIDQuery) (*user.User, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	return s.FakeUserService.GetByID(ctx, query)
}
