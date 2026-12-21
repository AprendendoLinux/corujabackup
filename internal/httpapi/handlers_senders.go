package httpapi

// Remetentes (Notificações › Remetentes): o servidor SMTP e o bot do Telegram do sistema, com teste de envio.
// Senha e token ficam cifrados; a tela só fica sabendo se estão gravados.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/notify"
	"github.com/AprendendoLinux/corujabackup/internal/report"
	"github.com/AprendendoLinux/corujabackup/internal/store"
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
	Configured bool `json:"configured"`
	HasToken   bool `json:"has_token"`
}

func (s *Server) getSenders(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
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
	n, _ := s.Store.CountEmailMFAUsers(ctx)
	mails, bots, err := s.senderLists(ctx, cu.Scope)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	tv := botView{Configured: bok, HasToken: b.Token != ""}
	if !cu.Scope.All { // 0.0.90: a equipe sabe só se o padrão do sistema existe, sem ver a configuração dele
		mv, tv, n = mailView{Configured: mok}, botView{Configured: bok}, 0
	}
	writeJSON(w, 200, map[string]any{"mail": mv, "telegram": tv, "email_2fa_users": n,
		"mail_senders": mails, "telegram_senders": bots, "system_default": map[string]bool{"mail": mok, "telegram": bok}})
}

// senderItem é um remetente na lista (0.0.83): o SMTP (sem a senha) ou o bot (sem o token), e quem o usa.
type senderItem struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	IsDefault bool      `json:"is_default"`
	UsedBy    []string  `json:"used_by"` // destinatários que mandam por ele (o padrão: os que não escolheram outro)
	Mail      *mailView `json:"mail,omitempty"`
	HasToken  bool      `json:"has_token,omitempty"`
	TeamID    int64     `json:"team_id"` // 0.0.90: 0 = do sistema
}

// senderUse diz, para cada remetente, os destinatários que mandam por ele (por tipo). Os sem escolha (id 0) ficam em
// dflt, pela equipe do destinatário (0.0.90): mandam pelo padrão da equipe ou, sem ele, pelo do sistema. Só entram os
// destinatários do escopo (sc).
func (s *Server) senderUse(ctx context.Context, sc store.Scope) (use, dflt map[string]map[int64][]string, err error) {
	chans, err := s.Store.ListChannels(ctx)
	if err != nil {
		return nil, nil, err
	}
	use = map[string]map[int64][]string{notify.SenderMail: {}, notify.SenderTelegram: {}}
	dflt = map[string]map[int64][]string{notify.SenderMail: {}, notify.SenderTelegram: {}}
	for _, ch := range chans {
		if ch.Type != notify.TypeContact || !seesTeam(sc, ch.TeamID) {
			continue
		}
		plain, err := s.Box.Open(ch.Config)
		if err != nil {
			continue
		}
		var c notify.Contact
		if json.Unmarshal([]byte(plain), &c) != nil {
			continue
		}
		for _, x := range []struct {
			kind string
			id   int64
			has  bool
		}{{notify.SenderMail, c.MailSender, len(c.Emails) > 0}, {notify.SenderTelegram, c.TgSender, len(c.Telegram) > 0}} {
			switch {
			case !x.has:
			case x.id > 0:
				use[x.kind][x.id] = append(use[x.kind][x.id], ch.Name)
			default:
				dflt[x.kind][ch.TeamID] = append(dflt[x.kind][ch.TeamID], ch.Name)
			}
		}
	}
	return use, dflt, nil
}

func (s *Server) senderLists(ctx context.Context, sc store.Scope) ([]senderItem, []senderItem, error) {
	all, err := s.Store.ListSenders(ctx, "")
	if err != nil {
		return nil, nil, err
	}
	use, dflt, err := s.senderUse(ctx, sc)
	if err != nil {
		return nil, nil, err
	}
	hasDefault := map[string]map[int64]bool{notify.SenderMail: {}, notify.SenderTelegram: {}} // equipes com padrão próprio
	for _, x := range all {
		if x.IsDefault {
			hasDefault[x.Kind][x.TeamID] = true
		}
	}
	mails, bots := []senderItem{}, []senderItem{}
	for _, x := range all {
		if !seesTeam(sc, x.TeamID) {
			continue
		}
		it := senderItem{ID: x.ID, Name: x.Name, IsDefault: x.IsDefault, TeamID: x.TeamID, UsedBy: append([]string{}, use[x.Kind][x.ID]...)}
		if x.IsDefault {
			it.UsedBy = append(it.UsedBy, dflt[x.Kind][x.TeamID]...)
			if x.TeamID == 0 { // o do sistema também é o das equipes sem padrão próprio
				for t, names := range dflt[x.Kind] {
					if t != 0 && !hasDefault[x.Kind][t] {
						it.UsedBy = append(it.UsedBy, names...)
					}
				}
			}
		}
		switch x.Kind {
		case notify.SenderMail:
			m, _, ok, _ := notify.LoadMailID(ctx, s.Store, s.Box, x.ID)
			if ok {
				v := viewOfMail(m)
				it.Mail = &v
			}
			mails = append(mails, it)
		case notify.SenderTelegram:
			b, _, ok, _ := notify.LoadBotID(ctx, s.Store, s.Box, x.ID)
			it.HasToken = ok && b.Token != ""
			bots = append(bots, it)
		}
	}
	return mails, bots, nil
}

func viewOfMail(m notify.EmailConfig) mailView {
	auth := m.Auth
	if auth == "" {
		auth = map[bool]string{true: "login", false: "none"}[m.User != ""]
	}
	return mailView{Configured: true, Host: m.Host, Port: m.Port, Security: m.Security, Auth: auth, User: m.User, HasPassword: m.Password != "",
		From: m.From, FromName: m.FromName, ReplyTo: m.ReplyTo, SkipVerify: m.SkipVerify}
}

// senderName confere o nome de um remetente.
func senderName(n string) (string, bool) {
	n = strings.TrimSpace(n)
	return n, cloudNameRE.MatchString(n)
}

// senderOf lê o id da rota e confere o tipo.
func (s *Server) senderOf(w http.ResponseWriter, r *http.Request, kind string) (*store.Sender, bool) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return nil, false
	}
	x, err := s.Store.GetSender(r.Context(), id)
	if err != nil || x.Kind != kind {
		writeErr(w, 404, "remetente não encontrado")
		return nil, false
	}
	return x, true
}

// createMail e updateMail: um servidor SMTP com nome (0.0.83). Na edição, senha vazia = manter a deste remetente.
func (s *Server) createMail(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	s.putMail(w, r, cu, nil)
}
func (s *Server) updateMail(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	if x, ok := s.senderOf(w, r, notify.SenderMail); ok {
		s.putMail(w, r, cu, x)
	}
}

func (s *Server) putMail(w http.ResponseWriter, r *http.Request, cu *ctxUser, x *store.Sender) {
	var in struct {
		notify.EmailConfig
		Name   string `json:"name"`
		TeamID int64  `json:"team_id"` // 0.0.90: a equipe do remetente novo
	}
	var id int64
	if x != nil {
		id = x.ID
	}
	if !s.mailInputFor(w, r, &in, &in.EmailConfig, func() int64 {
		if x == nil {
			return -1 // remetente novo: nenhuma senha gravada para reaproveitar
		}
		return id
	}) {
		return
	}
	name, ok := senderName(in.Name)
	if !ok {
		writeErr(w, 400, "dê um nome ao remetente (2 a 100 caracteres)")
		return
	}
	team, msg := s.senderTeam(r, cu, x, in.TeamID)
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	id, err := notify.SaveSenderIn(r.Context(), s.Store, s.Box, team, notify.SenderMail, id, name, in.EmailConfig)
	if errors.Is(err, store.ErrDuplicate) {
		writeErr(w, 409, "já existe um remetente de e-mail com esse nome")
		return
	}
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.sender_mail", fmt.Sprintf("%s · %s://%s:%d · %s", name, in.Security, in.Host, in.Port, in.From), s.clientIP(r))
	writeJSON(w, 200, map[string]any{"ok": true, "id": id})
}

// createBotSender e updateBotSender: um bot com nome (0.0.83). Na edição, token vazio = manter o deste bot.
func (s *Server) createBotSender(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	s.putBot(w, r, cu, nil)
}
func (s *Server) updateBotSender(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	if x, ok := s.senderOf(w, r, notify.SenderTelegram); ok {
		s.putBot(w, r, cu, x)
	}
}

func (s *Server) putBot(w http.ResponseWriter, r *http.Request, cu *ctxUser, x *store.Sender) {
	var in struct {
		notify.TelegramBot
		Name   string `json:"name"`
		TeamID int64  `json:"team_id"` // 0.0.90: a equipe do bot novo
	}
	if !decode(w, r, &in) {
		return
	}
	name, ok := senderName(in.Name)
	if !ok {
		writeErr(w, 400, "dê um nome ao bot (2 a 100 caracteres)")
		return
	}
	team, msg := s.senderTeam(r, cu, x, in.TeamID)
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	b, err := notify.NormalizeBot(in.TelegramBot)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var id int64
	if x != nil {
		id = x.ID
		saved, _, _, _ := notify.LoadBotID(r.Context(), s.Store, s.Box, id) // ilegível: o token precisa ser digitado
		if b.Token == "" {
			b.Token = saved.Token
		}
		b.Recipients = saved.Recipients // destinatários de antes da 0.0.52 (lidos só pela conversão)
	}
	if b.Token == "" {
		writeErr(w, 400, "informe o token do bot")
		return
	}
	id, err = notify.SaveSenderIn(r.Context(), s.Store, s.Box, team, notify.SenderTelegram, id, name, b)
	if errors.Is(err, store.ErrDuplicate) {
		writeErr(w, 409, "já existe um bot com esse nome")
		return
	}
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.sender_telegram", name, s.clientIP(r))
	writeJSON(w, 200, map[string]any{"ok": true, "id": id})
}

// senderTeam: a equipe do remetente (0.0.90). Na edição, a dele (não muda); no novo, a escolhida ou a única da pessoa.
func (s *Server) senderTeam(r *http.Request, cu *ctxUser, x *store.Sender, asked int64) (int64, string) {
	if x != nil {
		return x.TeamID, ""
	}
	return s.newItemTeam(r.Context(), cu, asked, "do remetente")
}

// savedSenderOK: o teste pode reaproveitar a senha ou o token gravados do remetente id (0 = o padrão do sistema; -1 =
// nenhum) só se a pessoa enxerga esse remetente (0.0.90). Sem isso, um operador apontaria o teste do SMTP do sistema
// para um servidor dele e receberia a senha.
func (s *Server) savedSenderOK(r *http.Request, cu *ctxUser, id int64) bool {
	if id < 0 || cu.Scope.All {
		return true
	}
	if id == 0 {
		return false
	}
	x, err := s.Store.GetSender(r.Context(), id)
	return err == nil && seesTeam(cu.Scope, x.TeamID)
}

// defaultMail e defaultBot tornam o remetente o padrão do tipo (o dos destinatários sem escolha e, no e-mail, o do 2FA).
func (s *Server) defaultMail(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	s.makeDefault(w, r, cu, notify.SenderMail)
}
func (s *Server) defaultBot(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	s.makeDefault(w, r, cu, notify.SenderTelegram)
}

func (s *Server) makeDefault(w http.ResponseWriter, r *http.Request, cu *ctxUser, kind string) {
	x, ok := s.senderOf(w, r, kind)
	if !ok {
		return
	}
	if err := s.Store.SetDefaultSender(r.Context(), x.ID); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	if err := notify.MirrorDefault(r.Context(), s.Store, kind); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.sender_default", x.Name, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// deleteMailID e deleteBotID excluem um remetente que ninguém usa. O padrão só sai se for o único do tipo.
func (s *Server) deleteMailID(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	if x, ok := s.senderOf(w, r, notify.SenderMail); ok {
		s.removeSender(w, r, cu, x)
	}
}
func (s *Server) deleteBotID(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	if x, ok := s.senderOf(w, r, notify.SenderTelegram); ok {
		s.removeSender(w, r, cu, x)
	}
}

func (s *Server) removeSender(w http.ResponseWriter, r *http.Request, cu *ctxUser, x *store.Sender) {
	ctx := r.Context()
	use, _, err := s.senderUse(ctx, store.Scope{All: true})
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	if names := use[x.Kind][x.ID]; len(names) > 0 {
		writeErr(w, 409, "este remetente é usado por: "+strings.Join(names, ", ")+". Escolha outro remetente nesses destinatários antes de excluí-lo")
		return
	}
	if x.IsDefault {
		all, err := s.Store.ListSenders(ctx, x.Kind)
		if err != nil {
			writeErr(w, 500, "erro interno")
			return
		}
		others := 0 // os da mesma equipe (0.0.90)
		for _, o := range all {
			if o.TeamID == x.TeamID {
				others++
			}
		}
		if others > 1 {
			writeErr(w, 409, "este é o remetente padrão: torne outro o padrão antes de excluí-lo")
			return
		}
	}
	if err := s.Store.DeleteSender(ctx, x.ID); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	if err := notify.MirrorDefault(ctx, s.Store, x.Kind); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(ctx, cu.User.ID, cu.User.Username, "notify.sender_removed", x.Name, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// mailInput lê o remetente padrão da tela; senha vazia = manter a gravada.
func (s *Server) mailInput(w http.ResponseWriter, r *http.Request, dst any, cfg *notify.EmailConfig) bool {
	return s.mailInputFor(w, r, dst, cfg, func() int64 { return 0 })
}

// mailInputFor lê um remetente de e-mail da tela; senha vazia (com o mesmo usuário) = manter a do remetente id (0 = padrão;
// -1 = nenhum, num remetente novo).
func (s *Server) mailInputFor(w http.ResponseWriter, r *http.Request, dst any, cfg *notify.EmailConfig, idOf func() int64) bool {
	if !decode(w, r, dst) {
		return false
	}
	var saved notify.EmailConfig // gravado ilegível (secret.key trocada): não reaproveita; a senha precisa ser digitada
	if id := idOf(); id >= 0 {
		saved, _, _, _ = notify.LoadMailID(r.Context(), s.Store, s.Box, id)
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
		ID     int64  `json:"id"`   // remetente salvo de quem vem a senha (0 = o padrão; -1 = remetente novo)
		Name   string `json:"name"` // ignorado (vem junto do formulário)
	}
	if !s.mailInputFor(w, r, &in, &in.EmailConfig, func() int64 {
		if !s.savedSenderOK(r, cu, in.ID) {
			return -1 // remetente que a pessoa não vê: nada gravado é reaproveitado
		}
		return in.ID
	}) {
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

// deleteMailSender (formato até a 0.0.82) exclui o remetente de e-mail padrão, com as mesmas regras do excluir por id.
func (s *Server) deleteMailSender(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	s.deleteDefault(w, r, cu, notify.SenderMail)
}

func (s *Server) deleteDefault(w http.ResponseWriter, r *http.Request, cu *ctxUser, kind string) {
	x, err := s.Store.DefaultSender(r.Context(), kind)
	if errors.Is(err, store.ErrNotFound) {
		_ = notify.MirrorDefault(r.Context(), s.Store, kind) // sem nenhum remetente: apaga a chave antiga deste tipo
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.removeSender(w, r, cu, x)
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
	saved, _, _ := notify.LoadBot(r.Context(), s.Store, s.Box) // ilegível: o token precisa ser digitado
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
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.sender_telegram", "", s.clientIP(r))
	writeJSON(w, 200, map[string]any{"ok": true})
}

// testBot confere o token (getMe) e, se vier um ID, manda uma mensagem de teste a esse chat.
func (s *Server) testBot(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in struct {
		Token  string `json:"token"`
		ChatID string `json:"chat_id"`
		ID     int64  `json:"id"`   // bot salvo de quem vem o token (0 = o padrão; -1 = bot novo)
		Name   string `json:"name"` // ignorado (vem junto do formulário)
		TeamID int64  `json:"team_id"`
	}
	if !decode(w, r, &in) {
		return
	}
	token := strings.TrimSpace(in.Token)
	switch {
	case token != "" || in.ID < 0:
	case s.savedSenderOK(r, cu, in.ID):
		saved, _, _, _ := notify.LoadBotID(r.Context(), s.Store, s.Box, in.ID)
		token = saved.Token
	case in.ID == 0:
		// 0.0.90: o operador testa os IDs pelo bot que a equipe usa (o padrão dela ou, sem ele, o do sistema). O token
		// só vai ao Telegram, nunca volta para a tela.
		team, msg := s.newItemTeam(r.Context(), cu, in.TeamID, "do destinatário")
		if msg != "" || team == 0 {
			writeErr(w, 400, "escolha a equipe do destinatário")
			return
		}
		saved, _, _, _ := notify.LoadBotIn(r.Context(), s.Store, s.Box, team, 0)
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
	if strings.TrimSpace(in.ChatID) != "" {
		c, err := notify.CheckChatID(in.ChatID)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		chats = []string{c}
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

// deleteBot (formato até a 0.0.82) exclui o bot padrão, com as mesmas regras do excluir por id.
func (s *Server) deleteBot(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	s.deleteDefault(w, r, cu, notify.SenderTelegram)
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
