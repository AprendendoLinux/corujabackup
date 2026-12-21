package store

import (
	"context"
	"time"
)

// Dispositivos confiáveis do 2FA (0.0.89): o navegador guarda um token num cookie e aqui fica só o hash. Trocar a senha
// ou mexer no 2FA (ativar, desativar, recriar, reset pelo administrador) apaga todos os do usuário.

// AddTrustedDevice grava o dispositivo (hash do token) até expires.
func (s *Store) AddTrustedDevice(ctx context.Context, idHash string, userID int64, expires time.Time, ip, ua string) error {
	if len(ua) > 255 {
		ua = ua[:255]
	}
	if len(ip) > 64 {
		ip = ip[:64]
	}
	_, err := s.DB.ExecContext(ctx, "INSERT INTO trusted_devices (id, user_id, expires_at, ip, user_agent) VALUES (?,?,?,?,?)",
		idHash, userID, expires.UTC(), ip, ua)
	return err
}

// TrustedDeviceOK diz se o hash é um dispositivo confiável deste usuário, ainda no prazo (e anota o uso).
func (s *Store) TrustedDeviceOK(ctx context.Context, idHash string, userID int64) bool {
	res, err := s.DB.ExecContext(ctx, "UPDATE trusted_devices SET last_used_at=UTC_TIMESTAMP() WHERE id=? AND user_id=? AND expires_at > UTC_TIMESTAMP()", idHash, userID)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		return true
	}
	// last_used_at igual (dois logins no mesmo segundo) não conta linha afetada: confere de novo
	var c int
	_ = s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM trusted_devices WHERE id=? AND user_id=? AND expires_at > UTC_TIMESTAMP()", idHash, userID).Scan(&c)
	return c > 0
}

// CountTrustedDevices conta os dispositivos confiáveis no prazo (e apaga os vencidos do usuário).
func (s *Store) CountTrustedDevices(ctx context.Context, userID int64) (int, error) {
	_, _ = s.DB.ExecContext(ctx, "DELETE FROM trusted_devices WHERE user_id=? AND expires_at <= UTC_TIMESTAMP()", userID)
	var n int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM trusted_devices WHERE user_id=?", userID).Scan(&n)
	return n, err
}

// DeleteTrustedDevices esquece todos os dispositivos confiáveis do usuário.
func (s *Store) DeleteTrustedDevices(ctx context.Context, userID int64) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM trusted_devices WHERE user_id=?", userID)
	return err
}
