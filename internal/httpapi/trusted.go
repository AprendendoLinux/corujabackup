package httpapi

import (
	"net/http"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/auth"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Dispositivo confiável do 2FA (0.0.89): ao digitar o código, a pessoa pode marcar "Confiar neste dispositivo por 30
// dias"; o navegador recebe um cookie próprio (HttpOnly, SameSite=Strict) e, nos próximos logins desse usuário nesse
// navegador, o segundo fator não é pedido. A senha continua sendo pedida sempre. Trocar a senha ou mexer no 2FA esquece
// todos os dispositivos (no store), e a pessoa pode esquecê-los na tela Minha conta.
const (
	trustCookie = "coruja_dispositivo"
	trustTTL    = 30 * 24 * time.Hour
)

// trustedDevice diz se este navegador é um dispositivo confiável do usuário (pula o 2FA).
func (s *Server) trustedDevice(r *http.Request, u *store.User) bool {
	c, err := r.Cookie(trustCookie)
	if err != nil || len(c.Value) < 20 || len(c.Value) > 200 {
		return false
	}
	if !s.Store.TrustedDeviceOK(r.Context(), auth.SHA256Hex(c.Value), u.ID) {
		return false
	}
	s.Store.Audit(r.Context(), u.ID, u.Username, "login.2fa_dispositivo", "segundo fator dispensado: dispositivo confiável", s.clientIP(r))
	return true
}

// needSecondFactor: o 2FA está ligado e este navegador não é um dispositivo confiável do usuário.
func (s *Server) needSecondFactor(r *http.Request, u *store.User) bool {
	return u.TOTPEnabled && !s.trustedDevice(r, u)
}

// trustDevice grava este navegador como dispositivo confiável do usuário por 30 dias.
func (s *Server) trustDevice(w http.ResponseWriter, r *http.Request, u *store.User) error {
	tok, err := auth.RandomToken(32)
	if err != nil {
		return err
	}
	if err := s.Store.AddTrustedDevice(r.Context(), auth.SHA256Hex(tok), u.ID, s.clock().Add(trustTTL), s.clientIP(r), r.UserAgent()); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: trustCookie, Value: tok, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: s.isHTTPS(r), MaxAge: int(trustTTL.Seconds())})
	s.Store.Audit(r.Context(), u.ID, u.Username, "2fa.dispositivo_confiavel", "por 30 dias", s.clientIP(r))
	return nil
}

// myTrustedDevices conta os dispositivos confiáveis do próprio usuário (tela Minha conta).
func (s *Server) myTrustedDevices(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	n, err := s.Store.CountTrustedDevices(r.Context(), cu.User.ID)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	here := false
	if c, err := r.Cookie(trustCookie); err == nil && n > 0 {
		here = s.Store.TrustedDeviceOK(r.Context(), auth.SHA256Hex(c.Value), cu.User.ID)
	}
	writeJSON(w, 200, map[string]any{"count": n, "this_browser": here, "days": int(trustTTL.Hours() / 24)})
}

// forgetTrustedDevices esquece todos os dispositivos confiáveis do próprio usuário (o próximo login pede o código).
func (s *Server) forgetTrustedDevices(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	if err := s.Store.DeleteTrustedDevices(r.Context(), cu.User.ID); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: trustCookie, Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: s.isHTTPS(r), MaxAge: -1})
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "2fa.dispositivos_esquecidos", "", s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}
