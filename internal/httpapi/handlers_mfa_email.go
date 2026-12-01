package httpapi

// 2FA por e-mail: um código de 6 dígitos, de uso único, enviado pelo remetente central. Só aparece com o envio de e-mail
// configurado. O código vale 10 minutos e aceita 5 tentativas; só o hash dele fica guardado.

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/auth"
	"github.com/AprendendoLinux/corujabackup/internal/notify"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

const (
	codeTTL      = 10 * time.Minute
	codeCooldown = 60 * time.Second
	codeMaxTries = 5
)

func codeHash(userID int64, purpose, code string) string {
	return auth.SHA256Hex(fmt.Sprintf("%d|%s|%s", userID, purpose, code))
}

// maskEmail mostra o suficiente para reconhecer o endereço: "a***@empresa.com.br".
func maskEmail(e string) string {
	at := strings.LastIndex(e, "@")
	if at < 1 {
		return "***"
	}
	return e[:1] + "***" + e[at:]
}

var errCooldown = errors.New("aguarde um minuto antes de pedir outro código")

// sendEmailCode gera e manda o código. O e-mail vai para "to" (na ativação, o endereço que está sendo confirmado).
func (s *Server) sendEmailCode(ctx context.Context, u *store.User, purpose, to string) error {
	if old, err := s.Store.GetEmailCode(ctx, u.ID, purpose); err == nil && s.clock().Sub(old.SentAt) < codeCooldown && old.Email == to {
		return errCooldown
	}
	cfg, ok, err := notify.LoadMail(ctx, s.Store, s.Box)
	if err != nil || !ok {
		return errNoMail
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return err
	}
	code := fmt.Sprintf("%06d", n.Int64())
	now := s.clock()
	if err := s.Store.PutEmailCode(ctx, store.EmailCode{UserID: u.ID, Purpose: purpose, Hash: codeHash(u.ID, purpose, code), Email: to, SentAt: now, ExpiresAt: now.Add(codeTTL)}); err != nil {
		return err
	}
	brand := notify.LoadBrand(ctx, s.Store)
	name := brand.Name
	what := map[string]string{"login": "entrar no", "enable": "ativar a verificação por e-mail no", "disable": "desativar a verificação em duas etapas no"}[purpose]
	subject := "[" + name + "] Seu código de verificação"
	text := fmt.Sprintf("Seu código para %s %s: %s\n\nEle vale por 10 minutos e só pode ser usado uma vez. Se não foi você, ignore este e-mail e avise o administrador.", what, name, code)
	body, inl := brandedMail(brand, "Seu código de verificação", `<p style="margin:0 0 6px;font-size:15px">Seu código para `+html.EscapeString(what)+` <b>`+html.EscapeString(name)+`</b>:</p>`+
		`<p style="font-size:32px;font-weight:bold;letter-spacing:8px;margin:14px 0;font-family:Consolas,monospace;color:`+brand.Primary+`">`+code+`</p>`+
		`<p style="margin:0;font-size:13px;color:`+brand.Muted+`">Ele vale por 10 minutos e só pode ser usado uma vez. Se não foi você, ignore este e-mail e avise o administrador.</p>`)
	sctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := s.msg().SendMail(sctx, cfg, to, subject, text, body, inl); err != nil {
		_ = s.Store.DeleteEmailCode(ctx, u.ID, purpose)
		return fmt.Errorf("não foi possível enviar o código: %s", mailErr(err))
	}
	return nil
}

// checkEmailCode confere o código (uso único). Devolve o e-mail para onde ele foi.
func (s *Server) checkEmailCode(ctx context.Context, u *store.User, purpose, code string) (string, bool) {
	code = strings.TrimSpace(code)
	c, err := s.Store.GetEmailCode(ctx, u.ID, purpose)
	if err != nil || len(code) != 6 {
		return "", false
	}
	if s.clock().After(c.ExpiresAt) || c.Attempts >= codeMaxTries {
		_ = s.Store.DeleteEmailCode(ctx, u.ID, purpose)
		return "", false
	}
	if subtle.ConstantTimeCompare([]byte(c.Hash), []byte(codeHash(u.ID, purpose, code))) != 1 {
		_ = s.Store.BumpEmailCode(ctx, u.ID, purpose)
		return "", false
	}
	_ = s.Store.DeleteEmailCode(ctx, u.ID, purpose)
	return c.Email, true
}

// begin2FA abre a sessão pendente do segundo fator; no 2FA por e-mail, já manda o código.
func (s *Server) begin2FA(w http.ResponseWriter, r *http.Request, u *store.User) {
	out, err := s.pending2FA(w, r, u)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	writeJSON(w, 200, out)
}

// pending2FA abre a sessão pendente do segundo fator (e manda o código, no 2FA por e-mail). Devolve o que a tela precisa
// saber: o método, a dica do e-mail e um erro de envio.
func (s *Server) pending2FA(w http.ResponseWriter, r *http.Request, u *store.User) (map[string]any, error) {
	if err := s.startSession(r.Context(), w, r, u.ID, true); err != nil {
		return nil, err
	}
	out := map[string]any{"ok": true, "needs_2fa": true, "method": "totp"}
	if u.MFAMethod == "email" {
		out["method"] = "email"
		out["email_hint"] = maskEmail(u.Email)
		if err := s.sendEmailCode(r.Context(), u, "login", u.Email); err != nil && !errors.Is(err, errCooldown) {
			out["send_error"] = err.Error() + ". Use um código de recuperação."
		}
	}
	return out, nil
}

// resend2FA manda de novo o código do login (sessão pendente do 2FA por e-mail).
func (s *Server) resend2FA(w http.ResponseWriter, r *http.Request) {
	cu, err := s.currentUser(r, true)
	if err != nil || !cu.Session.Pending2FA {
		writeErr(w, 401, "faça login novamente")
		return
	}
	if cu.User.MFAMethod != "email" {
		writeErr(w, 409, "a verificação desta conta é pelo aplicativo autenticador")
		return
	}
	if err := s.sendEmailCode(r.Context(), cu.User, "login", cu.User.Email); err != nil {
		code := 502
		if errors.Is(err, errCooldown) {
			code = 429
		}
		writeErr(w, code, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "email_hint": maskEmail(cu.User.Email)})
}

// mfaOptions diz quais métodos de 2FA a conta pode usar.
func (s *Server) mfaOptions(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	writeJSON(w, 200, map[string]any{
		"enabled": cu.User.TOTPEnabled, "method": cu.User.MFAMethod, "email": cu.User.Email,
		"email_available": notify.MailReady(r.Context(), s.Store, s.Box), "email_editable": !cu.User.External(),
	})
}

// setMyEmail troca o e-mail do usuário local (não com o 2FA por e-mail ativo: o código iria para outro lugar).
func (s *Server) setMyEmail(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in struct {
		Email string `json:"email"`
	}
	if !decode(w, r, &in) {
		return
	}
	if cu.User.External() {
		writeErr(w, 409, "seu e-mail vem do "+extName(cu.User))
		return
	}
	if cu.User.TOTPEnabled && cu.User.MFAMethod == "email" {
		writeErr(w, 409, "desative a verificação por e-mail antes de trocar o e-mail")
		return
	}
	e := ""
	if strings.TrimSpace(in.Email) != "" {
		var err error
		if e, err = notify.CheckAddress(in.Email); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}
	if err := s.Store.SetEmail(r.Context(), cu.User.ID, e); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "email.changed", e, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// emailCodeSend manda o código para ativar (ao e-mail informado, que fica confirmado) ou desativar o 2FA por e-mail.
func (s *Server) emailCodeSend(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in struct {
		Purpose string `json:"purpose"`
		Email   string `json:"email"`
	}
	if !decode(w, r, &in) {
		return
	}
	u := cu.User
	to := u.Email
	switch in.Purpose {
	case "enable":
		if u.TOTPEnabled {
			writeErr(w, 409, "o 2FA já está ativo: desative o atual para trocar de método")
			return
		}
		if !u.External() && strings.TrimSpace(in.Email) != "" {
			a, err := notify.CheckAddress(in.Email)
			if err != nil {
				writeErr(w, 400, err.Error())
				return
			}
			to = a
		}
	case "disable":
		if !u.TOTPEnabled || u.MFAMethod != "email" {
			writeErr(w, 409, "a verificação por e-mail não está ativa")
			return
		}
	default:
		writeErr(w, 400, "propósito inválido")
		return
	}
	if to == "" {
		writeErr(w, 400, "informe o seu e-mail")
		return
	}
	if !s.LoginLimiter.Allow("mail:" + u.Username) {
		writeErr(w, 429, "muitos códigos pedidos; aguarde alguns minutos")
		return
	}
	if err := s.sendEmailCode(r.Context(), u, in.Purpose, to); err != nil {
		code := 502
		switch {
		case errors.Is(err, errCooldown):
			code = 429
		case errors.Is(err, errNoMail):
			code = 409
		}
		writeErr(w, code, err.Error())
		return
	}
	s.LoginLimiter.Fail("mail:" + u.Username)
	writeJSON(w, 200, map[string]any{"ok": true, "email_hint": maskEmail(to)})
}

// emailMFAEnable confirma o código e liga o 2FA por e-mail (o endereço confirmado vira o e-mail da conta).
func (s *Server) emailMFAEnable(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in struct {
		Code string `json:"code"`
	}
	if !decode(w, r, &in) {
		return
	}
	if cu.User.TOTPEnabled {
		writeErr(w, 409, "o 2FA já está ativo")
		return
	}
	if !notify.MailReady(r.Context(), s.Store, s.Box) {
		writeErr(w, 409, "o envio de e-mail não está configurado")
		return
	}
	email, ok := s.checkEmailCode(r.Context(), cu.User, "enable", in.Code)
	if !ok {
		writeErr(w, 400, "código inválido ou vencido")
		return
	}
	codes, err := auth.NewRecoveryCodes(8)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	hashes := make([]string, len(codes))
	for i, x := range codes {
		hashes[i] = auth.SHA256Hex(x)
	}
	hj, _ := json.Marshal(hashes)
	if !cu.User.External() {
		_ = s.Store.SetEmail(r.Context(), cu.User.ID, email)
	}
	if err := s.Store.EnableMFA(r.Context(), cu.User.ID, "email", string(hj)); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "2fa.enabled", "e-mail", s.clientIP(r))
	writeJSON(w, 200, map[string]any{"recovery_codes": codes})
}
