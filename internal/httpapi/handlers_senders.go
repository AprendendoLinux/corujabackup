package httpapi

// Remetentes (Notificações › Remetentes): o servidor SMTP e o bot do Telegram do sistema, com teste de envio.
// Senha e token ficam cifrados; a tela só fica sabendo se estão gravados.

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/notify"
	"github.com/AprendendoLinux/corujabackup/internal/report"
)

// Messenger manda e-mail e mensagens do Telegram na hora (testes e códigos do 2FA). nil = os de verdade.
type Messenger interface {
	SendMail(ctx context.Context, cfg notify.EmailConfig, to, subject, text, htmlBody string, inlines []notify.Inline) error
	TelegramMe(ctx context.Context, token string) (string, error)
	TelegramSend(ctx context.Context, token, chat, htmlText string) error
}

type realMessenger struct{}

func (realMessenger) SendMail(ctx context.Context, cfg notify.EmailConfig, to, subject, text, htmlBody string, inlines []notify.Inline) error {
	raw, err := notify.BuildMessage(cfg, []string{to}, subject, text, htmlBody, inlines, nil, time.Now())
	if err != nil {
		return err
	}
	return notify.SendMail(ctx, cfg, []string{to}, raw)
}
func (realMessenger) TelegramMe(ctx context.Context, token string) (string, error) {
	return notify.Telegram{}.GetMe(ctx, token)
}
func (realMessenger) TelegramSend(ctx context.Context, token, chat, htmlText string) error {
	return notify.Telegram{}.SendMessage(ctx, notify.TelegramConfig{Token: token}, chat, htmlText)
}

func (s *Server) msg() Messenger {
	if s.Msg != nil {
		return s.Msg
	}
	return realMessenger{}
}

type mailView struct {
	Configured  bool   `json:"configured"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Security    string `json:"security"`
	Auth        string `json:"auth"`
	User        string `json:"user"`
	HasPassword bool   `json:"has_password"`
	From        string `json:"from"`
	FromName    string `json:"from_name"`
	ReplyTo     string `json:"reply_to"`
	SkipVerify  bool   `json:"skip_verify"`
}

type botView struct {
	Configured bool                 `json:"configured"`
	HasToken   bool                 `json:"has_token"`
	Recipients []notify.TgRecipient `json:"recipients"`
}

func (s *Server) getSenders(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	ctx := r.Context()
	m, mok, err := notify.LoadMail(ctx, s.Store, s.Box)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	b, bok, err := notify.LoadBot(ctx, s.Store, s.Box)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	mv := mailView{Security: "starttls", Port: 587, Auth: "login"}
	if mok {
		auth := m.Auth
		if auth == "" {
			auth = map[bool]string{true: "login", false: "none"}[m.User != ""]
		}
		mv = mailView{Configured: true, Host: m.Host, Port: m.Port, Security: m.Security, Auth: auth, User: m.User, HasPassword: m.Password != "",
			From: m.From, FromName: m.FromName, ReplyTo: m.ReplyTo, SkipVerify: m.SkipVerify}
	}
	if b.Recipients == nil {
		b.Recipients = []notify.TgRecipient{}
	}
	n, _ := s.Store.CountEmailMFAUsers(ctx)
	writeJSON(w, 200, map[string]any{"mail": mv, "telegram": botView{Configured: bok, HasToken: b.Token != "", Recipients: b.Recipients}, "email_2fa_users": n})
}

// mailInput lê o remetente da tela; senha vazia = manter a gravada.
func (s *Server) mailInput(w http.ResponseWriter, r *http.Request, dst any, cfg *notify.EmailConfig) bool {
	if !decode(w, r, dst) {
		return false
	}
	saved, _, err := notify.LoadMail(r.Context(), s.Store, s.Box)
	if err != nil {
		writeErr(w, 500, err.Error())
		return false
	}
	if cfg.Password == "" && cfg.Auth == "login" && strings.EqualFold(strings.TrimSpace(cfg.User), saved.User) {
		cfg.Password = saved.Password
	}
	c, err := notify.NormalizeMail(*cfg)
	if err != nil {
		writeErr(w, 400, err.Error())
		return false
	}
	if c.Auth == "login" && c.Password == "" {
		writeErr(w, 400, "informe a senha do SMTP")
		return false
	}
	*cfg = c
	return true
}

func (s *Server) saveMailSender(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var cfg notify.EmailConfig
	if !s.mailInput(w, r, &cfg, &cfg) {
		return
	}
	if err := notify.SaveMail(r.Context(), s.Store, s.Box, cfg); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.sender_mail", fmt.Sprintf("%s://%s:%d · %s", cfg.Security, cfg.Host, cfg.Port, cfg.From), s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) testMailSender(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in struct {
		notify.EmailConfig
		TestTo string `json:"test_to"`
	}
	if !s.mailInput(w, r, &in, &in.EmailConfig) {
		return
	}
	to, err := notify.CheckAddress(in.TestTo)
	if err != nil {
		writeErr(w, 400, "informe para qual e-mail mandar o teste")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	brand := notify.LoadBrand(ctx, s.Store)
	name := brand.Name
	subject := "[" + name + "] E-mail de teste"
	text := "Este é um e-mail de teste do " + name + ". Se ele chegou, o remetente está configurado corretamente.\n\nServidor: " + in.Host
	body, inl := brandedMail(brand, "E-mail de teste", `<p style="margin:0 0 10px">Este é um e-mail de teste do <b>`+html.EscapeString(name)+
		`</b>. Se ele chegou, o remetente está configurado corretamente.</p><p style="margin:0;color:`+brand.Muted+`">Servidor: `+html.EscapeString(in.Host)+`</p>`)
	if err := s.msg().SendMail(ctx, in.EmailConfig, to, subject, text, body, inl); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": mailErr(err)})
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.sender_mail_tested", to, s.clientIP(r))
	writeJSON(w, 200, map[string]any{"ok": true})
}

// mailErr deixa o erro de SMTP mais claro para a pessoa (a senha já sai mascarada do envio).
func mailErr(err error) string {
	m := err.Error()
	low := strings.ToLower(m)
	switch {
	case strings.Contains(low, "no such host"):
		return "o servidor SMTP não foi encontrado no DNS (confira o endereço): " + m
	case strings.Contains(low, "connection refused"):
		return "o servidor recusou a conexão nessa porta (porta errada ou serviço parado): " + m
	case strings.Contains(low, "i/o timeout") || strings.Contains(low, "deadline"):
		return "o servidor não respondeu (firewall bloqueando a porta ou endereço errado): " + m
	case strings.Contains(low, "certificate") || strings.Contains(low, "x509"):
		return "problema no certificado do servidor (marque \"aceitar certificado não confiável\" se ele for autoassinado): " + m
	case strings.Contains(low, "first record does not look like a tls") || strings.Contains(low, "tls: "):
		return "falha na conexão segura: confira se a segurança combina com a porta (465 = SSL/TLS; 587 = STARTTLS): " + m
	}
	return m
}

func (s *Server) deleteMailSender(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	if err := s.Store.DeleteSetting(r.Context(), notify.KeyMail); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.sender_mail_removed", "", s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) saveBot(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in notify.TelegramBot
	if !decode(w, r, &in) {
		return
	}
	b, err := notify.NormalizeBot(in)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	saved, _, err := notify.LoadBot(r.Context(), s.Store, s.Box)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if b.Token == "" {
		b.Token = saved.Token
	}
	if b.Token == "" {
		writeErr(w, 400, "informe o token do bot")
		return
	}
	if err := notify.SaveBot(r.Context(), s.Store, s.Box, b); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.sender_telegram", fmt.Sprintf("%d destinatário(s)", len(b.Recipients)), s.clientIP(r))
	writeJSON(w, 200, map[string]any{"ok": true, "recipients": b.Recipients})
}

// testBot confere o token (getMe) e manda uma mensagem de teste a um destinatário (ou a todos).
func (s *Server) testBot(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in struct {
		Token  string `json:"token"`
		ChatID string `json:"chat_id"`
		All    bool   `json:"all"`
	}
	if !decode(w, r, &in) {
		return
	}
	saved, _, err := notify.LoadBot(r.Context(), s.Store, s.Box)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	token := strings.TrimSpace(in.Token)
	if token == "" {
		token = saved.Token
	}
	if token == "" {
		writeErr(w, 400, "informe o token do bot")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	bot, err := s.msg().TelegramMe(ctx, token)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	var chats []string
	switch {
	case in.All:
		for _, rc := range saved.Recipients {
			chats = append(chats, rc.ChatID)
		}
	case in.ChatID != "":
		b, err := notify.NormalizeBot(notify.TelegramBot{Recipients: []notify.TgRecipient{{Name: "teste", ChatID: in.ChatID}}})
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		chats = []string{b.Recipients[0].ChatID}
	}
	name := notify.LoadBrand(ctx, s.Store).Name
	text := "<b>" + html.EscapeString(name) + "</b>\nMensagem de teste: o bot está configurado e consegue falar com este chat. ✅"
	var failed []string
	for _, c := range chats {
		if err := s.msg().TelegramSend(ctx, token, c, text); err != nil {
			failed = append(failed, c+": "+tgErr(err))
		}
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.sender_telegram_tested", fmt.Sprintf("@%s · %d chat(s)", bot, len(chats)), s.clientIP(r))
	if len(failed) > 0 {
		writeJSON(w, 200, map[string]any{"ok": false, "bot": bot, "error": strings.Join(failed, "; ")})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "bot": bot, "sent": len(chats)})
}

// tgErr explica os erros mais comuns do Telegram.
func tgErr(err error) string {
	m := err.Error()
	low := strings.ToLower(m)
	switch {
	case strings.Contains(low, "chat not found"):
		return "chat não encontrado: a pessoa precisa mandar uma mensagem ao bot antes (ou o bot precisa estar no grupo)"
	case strings.Contains(low, "bot was blocked"):
		return "a pessoa bloqueou o bot"
	case strings.Contains(low, "not enough rights") || strings.Contains(low, "have no rights"):
		return "o bot não tem permissão para escrever nesse grupo ou canal"
	case strings.Contains(low, "kicked"):
		return "o bot foi removido do grupo"
	}
	return m
}

func (s *Server) deleteBot(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	if err := s.Store.DeleteSetting(r.Context(), notify.KeyTelegram); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.sender_telegram_removed", "", s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

var errNoMail = errors.New("o envio de e-mail não está configurado")

// brandedMail devolve o HTML de um e-mail curto com a identidade visual do tema e o logo embutido (quando houver).
func brandedMail(b report.Brand, title, body string) (string, []notify.Inline) {
	var inl []notify.Inline
	if len(b.LogoPNG) > 0 {
		inl = []notify.Inline{{CID: "logo", MIME: b.LogoMIME, Data: b.LogoPNG}}
	}
	return report.Notice(b, title, body), inl
}
