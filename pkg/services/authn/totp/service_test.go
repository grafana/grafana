package totp

import (
	"context"
	"encoding/base64"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	otp "github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/secrets"
	"github.com/grafana/grafana/pkg/services/sqlstore/session"
	_ "github.com/grafana/grafana/pkg/util/sqlite"
)

type testSecrets struct{ secrets.Service }

func (testSecrets) Encrypt(_ context.Context, b []byte, _ secrets.EncryptionOptions) ([]byte, error) {
	return append([]byte("test:"), b...), nil
}
func (testSecrets) Decrypt(_ context.Context, b []byte) ([]byte, error) { return b[5:], nil }

func fixture(t *testing.T) (*Service, *sqlx.DB, *time.Time) {
	t.Helper()
	db, err := sqlx.Open("sqlite3", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	db.SetMaxOpenConns(1)
	db.MustExec("CREATE TABLE secrets (org_id INTEGER, namespace TEXT, type TEXT, value TEXT, created DATETIME, updated DATETIME, UNIQUE(org_id,namespace,type))")
	s := New(session.GetSession(db), testSecrets{})
	now := time.Unix(1800000000, 0)
	s.now = func() time.Time { return now }
	return s, db, &now
}

func TestEnrollment(t *testing.T) {
	s, db, now := fixture(t)
	ctx := t.Context()
	require.NoError(t, s.Verify(ctx, 1, ""))
	setup, err := s.Begin(ctx, 1, "test")
	require.NoError(t, err)
	require.NotEmpty(t, setup.QR)
	require.NoError(t, s.Verify(ctx, 1, ""))
	_, err = s.Confirm(ctx, 1, "bad")
	require.ErrorIs(t, err, ErrInvalid)
	code, err := otp.GenerateCode(setup.Secret, *now)
	require.NoError(t, err)
	codes, err := s.Confirm(ctx, 1, code)
	require.NoError(t, err)
	require.Len(t, codes, 8)
	var value string
	require.NoError(t, db.Get(&value, "SELECT value FROM secrets"))
	data, err := base64.RawStdEncoding.DecodeString(value)
	require.NoError(t, err)
	require.NotContains(t, string(data), codes[0])
	_, err = s.Begin(ctx, 1, "test")
	require.ErrorIs(t, err, ErrInvalid)
	require.ErrorIs(t, s.Verify(ctx, 1, ""), ErrRequired)
	require.ErrorIs(t, s.Verify(ctx, 1, code), ErrInvalid)
	require.NoError(t, s.Verify(ctx, 2, ""))
	*now = now.Add(30 * time.Second)
	code, err = otp.GenerateCode(setup.Secret, *now)
	require.NoError(t, err)
	for _, token := range []string{code, codes[0]} {
		results := make(chan error, 2)
		for range 2 {
			go func() { results <- s.Verify(ctx, 1, token) }()
		}
		a, b := <-results, <-results
		require.NotEqual(t, a == nil, b == nil, "only one request should succeed: %v, %v", a, b)
		require.ErrorIs(t, s.Verify(ctx, 1, token), ErrInvalid)
	}
	require.ErrorIs(t, s.Disable(ctx, 1, codes[0]), ErrInvalid)
	require.NoError(t, s.Disable(ctx, 1, codes[1]))
	require.NoError(t, s.Verify(ctx, 1, ""))
}

func TestExpiryAndLockout(t *testing.T) {
	s, db, now := fixture(t)
	ctx := t.Context()
	_, err := s.Begin(ctx, 1, "test")
	require.NoError(t, err)
	*now = now.Add(10 * time.Minute)
	_, err = s.Confirm(ctx, 1, "123456")
	require.ErrorIs(t, err, ErrInvalid)
	setup, err := s.Begin(ctx, 1, "test")
	require.NoError(t, err)
	code, err := otp.GenerateCode(setup.Secret, *now)
	require.NoError(t, err)
	codes, err := s.Confirm(ctx, 1, code)
	require.NoError(t, err)
	for range 5 {
		require.ErrorIs(t, s.Verify(ctx, 1, "wrong"), ErrInvalid)
	}
	require.ErrorIs(t, s.Verify(ctx, 1, codes[0]), ErrInvalid)
	*now = now.Add(5 * time.Minute)
	require.NoError(t, s.Verify(ctx, 1, codes[0]))
	db.MustExec("UPDATE secrets SET value='invalid!'")
	require.Error(t, s.Verify(ctx, 1, ""))
}
