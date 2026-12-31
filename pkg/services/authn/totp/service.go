// Package totp implements an optional second factor for local Grafana passwords.
package totp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/png"
	"strconv"
	"time"

	otp "github.com/pquerna/otp/totp"

	"github.com/grafana/grafana/pkg/services/secrets"
	"github.com/grafana/grafana/pkg/services/sqlstore/session"
)

var (
	ErrRequired = errors.New("second factor required")
	ErrInvalid  = errors.New("invalid or expired second factor")
	errConflict = errors.New("second factor changed concurrently")
)

type Service struct {
	db      session.Session
	secrets secrets.Service
	now     func() time.Time
}

func New(db session.Session, svc secrets.Service) *Service {
	return &Service{db: db, secrets: svc, now: time.Now}
}

type record struct {
	UserID      int64
	Secret      string
	Enabled     bool
	Expires     int64
	LastStep    int64
	Recovery    [][32]byte
	Failures    int
	LockedUntil int64
	previous    string
}

// Local accounts are instance-wide, independent of the currently selected org.
const selector = "org_id = 0 AND namespace = 'auth.totp' AND type = ?"

func (s *Service) load(ctx context.Context, id int64) (*record, error) {
	if id <= 0 {
		return nil, ErrInvalid
	}
	var value string
	err := s.db.Get(ctx, &value, "SELECT value FROM secrets WHERE "+selector, strconv.FormatInt(id, 10))
	if errors.Is(err, sql.ErrNoRows) {
		return &record{UserID: id}, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := base64.RawStdEncoding.DecodeString(value)
	if err != nil {
		return nil, err
	}
	plain, err := s.secrets.Decrypt(ctx, data)
	if err != nil {
		return nil, err
	}
	r := &record{previous: value}
	if err := json.Unmarshal(plain, r); err != nil {
		return nil, ErrInvalid
	}
	if r.UserID != id || r.Secret == "" || r.Enabled != (r.Expires == 0) {
		return nil, ErrInvalid
	}
	return r, nil
}

// Match the encrypted value we read so concurrent requests cannot both
// consume a code, or overwrite a more recent enrollment.
func (s *Service) save(ctx context.Context, r *record) error {
	plain, err := json.Marshal(r)
	if err != nil {
		return err
	}
	encrypted, err := s.secrets.Encrypt(ctx, plain, secrets.WithoutScope())
	if err != nil {
		return err
	}
	value := base64.RawStdEncoding.EncodeToString(encrypted)
	now := s.now().UTC()
	id := strconv.FormatInt(r.UserID, 10)
	if r.previous == "" {
		_, err = s.db.Exec(ctx, "INSERT INTO secrets (org_id,namespace,type,value,created,updated) VALUES (0,'auth.totp',?,?,?,?)", id, value, now, now)
		return err
	}
	return changed(s.db.Exec(ctx, "UPDATE secrets SET value=?,updated=? WHERE "+selector+" AND value=?", value, now, id, r.previous))
}

func changed(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errConflict
	}
	return nil
}

func (s *Service) Enabled(ctx context.Context, id int64) (bool, error) {
	r, err := s.load(ctx, id)
	if err != nil {
		return false, err
	}
	return r.Enabled, nil
}

type Setup struct {
	Secret string `json:"secret"`
	QR     string `json:"qr"`
}

func (s *Service) Begin(ctx context.Context, id int64, login string) (*Setup, error) {
	r, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.Enabled || r.LockedUntil > s.now().Unix() {
		return nil, ErrInvalid
	}
	key, err := otp.Generate(otp.GenerateOpts{Issuer: "Grafana", AccountName: login})
	if err != nil {
		return nil, err
	}
	img, err := key.Image(256, 256)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err = png.Encode(&buf, img); err != nil {
		return nil, err
	}
	r.Secret = key.Secret()
	r.Expires = s.now().Add(10 * time.Minute).Unix()
	if err = s.save(ctx, r); err != nil {
		return nil, err
	}
	return &Setup{Secret: r.Secret, QR: base64.StdEncoding.EncodeToString(buf.Bytes())}, nil
}

func (s *Service) Confirm(ctx context.Context, id int64, code string) ([]string, error) {
	r, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.Enabled || r.Expires <= s.now().Unix() {
		return nil, ErrInvalid
	}
	if err = s.check(ctx, r, code); err != nil {
		return nil, err
	}
	r.Enabled = true
	r.Expires = 0
	codes := make([]string, 8)
	for i := range codes {
		codes[i] = rand.Text()
		r.Recovery = append(r.Recovery, sha256.Sum256([]byte(codes[i])))
	}
	if err = s.save(ctx, r); err != nil {
		return nil, err
	}
	return codes, nil
}

// Verify is called only after the local password has been verified.
func (s *Service) Verify(ctx context.Context, id int64, code string) error {
	r, err := s.load(ctx, id)
	if err != nil {
		return err
	}
	if !r.Enabled {
		return nil
	}
	if err = s.check(ctx, r, code); err != nil {
		return err
	}
	return s.save(ctx, r)
}

func (s *Service) Disable(ctx context.Context, id int64, code string) error {
	r, err := s.load(ctx, id)
	if err != nil {
		return err
	}
	if !r.Enabled {
		return ErrInvalid
	}
	if err = s.check(ctx, r, code); err != nil {
		return err
	}
	return changed(s.db.Exec(ctx, "DELETE FROM secrets WHERE "+selector+" AND value=?", strconv.FormatInt(id, 10), r.previous))
}

func (s *Service) check(ctx context.Context, r *record, code string) error {
	if code == "" {
		return ErrRequired
	}
	now := s.now()
	if r.LockedUntil > now.Unix() {
		return ErrInvalid
	}
	if r.consume(code, now.Unix()/30) {
		r.Failures = 0
		r.LockedUntil = 0
		return nil
	}
	r.Failures++
	if r.Failures >= 5 {
		r.LockedUntil = now.Add(5 * time.Minute).Unix()
		r.Failures = 0
	}
	if err := s.save(ctx, r); err != nil {
		return err
	}
	return ErrInvalid
}

func (r *record) consume(code string, step int64) bool {
	if len(code) == 6 {
		// Accept one interval of clock drift, but never a previously used step.
		for i := step + 1; i >= step-1 && i > r.LastStep; i-- {
			want, err := otp.GenerateCode(r.Secret, time.Unix(i*30, 0))
			if err == nil && subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
				r.LastStep = i
				return true
			}
		}
	} else if r.Enabled {
		digest := sha256.Sum256([]byte(code))
		for i, hash := range r.Recovery {
			if subtle.ConstantTimeCompare(hash[:], digest[:]) == 1 {
				r.Recovery = append(r.Recovery[:i], r.Recovery[i+1:]...)
				return true
			}
		}
	}
	return false
}
