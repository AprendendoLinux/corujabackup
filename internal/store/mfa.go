package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// SetEmail troca o e-mail do usuário.
func (s *Store) SetEmail(ctx context.Context, id int64, email string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE users SET email=? WHERE id=?", email, id)
	return err
}

// EnableMFA liga o 2FA com o método dado ("totp" ou "email") e grava os códigos de recuperação (hashes).
func (s *Store) EnableMFA(ctx context.Context, id int64, method, recoveryJSON string) error {
	if _, err := s.DB.ExecContext(ctx, "UPDATE users SET totp_enabled=1, mfa_method=?, recovery_codes=? WHERE id=?", method, recoveryJSON, id); err != nil {
		return err
	}
	return s.DeleteTrustedDevices(ctx, id)
}

// CountEmailMFAUsers conta quem usa o 2FA por e-mail (avisar antes de remover o remetente).
func (s *Store) CountEmailMFAUsers(ctx context.Context) (n int, err error) {
	err = s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE totp_enabled=1 AND mfa_method='email' AND disabled=0").Scan(&n)
	return
}

// EmailCode é o código de uso único enviado por e-mail (só o hash é guardado).
type EmailCode struct {
	UserID    int64
	Purpose   string
	Hash      string
	Email     string
	Attempts  int
	SentAt    time.Time
	ExpiresAt time.Time
}

// PutEmailCode grava (substituindo o anterior do mesmo propósito) um código novo.
func (s *Store) PutEmailCode(ctx context.Context, c EmailCode) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO mfa_email_codes (user_id, purpose, code_hash, email, attempts, sent_at, expires_at) VALUES (?,?,?,?,0,?,?)
  ON DUPLICATE KEY UPDATE code_hash=VALUES(code_hash), email=VALUES(email), attempts=0, sent_at=VALUES(sent_at), expires_at=VALUES(expires_at)`,
		c.UserID, c.Purpose, c.Hash, c.Email, c.SentAt.UTC(), c.ExpiresAt.UTC())
	return err
}

func (s *Store) GetEmailCode(ctx context.Context, userID int64, purpose string) (*EmailCode, error) {
	c := EmailCode{UserID: userID, Purpose: purpose}
	err := s.DB.QueryRowContext(ctx, "SELECT code_hash, email, attempts, sent_at, expires_at FROM mfa_email_codes WHERE user_id=? AND purpose=?", userID, purpose).
		Scan(&c.Hash, &c.Email, &c.Attempts, &c.SentAt, &c.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &c, err
}

// BumpEmailCode conta uma tentativa errada.
func (s *Store) BumpEmailCode(ctx context.Context, userID int64, purpose string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE mfa_email_codes SET attempts=attempts+1 WHERE user_id=? AND purpose=?", userID, purpose)
	return err
}

func (s *Store) DeleteEmailCode(ctx context.Context, userID int64, purpose string) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM mfa_email_codes WHERE user_id=? AND purpose=?", userID, purpose)
	return err
}
