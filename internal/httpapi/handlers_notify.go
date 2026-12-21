package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/notify"
	"github.com/AprendendoLinux/corujabackup/internal/report"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// NotifyAdmin é o que a API precisa do serviço de notificações.
type NotifyAdmin interface {
	SendTest(ctx context.Context, channelID int64) error
	QueueRuleNow(ctx context.Context, ruleID int64) error
	Preview(ctx context.Context) (*report.Daily, []byte, error)
	PreviewIn(ctx context.Context, sc store.Scope) (*report.Daily, []byte, error)
}

var timeRE = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

var ruleEvents = map[string]bool{"run_failed": true, "run_warning": true, "run_ok": true, "daily_report": true, "agent_offline": true}

type channelIn struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"` // ignorado: todo destinatário pode ter e-mail e Telegram
	Enabled  *bool    `json:"enabled"`
	Emails   []string `json:"emails"`
	Telegram []string `json:"telegram"`
	// remetentes escolhidos (0.0.83): 0 = o padrão; nil = manter (na edição)
	MailSender *int64    `json:"mail_sender"`
	TgSender   *int64    `json:"tg_sender"`
	TeamID     int64     `json:"team_id"` // 0.0.90: a equipe do destinatário novo (0 = a única da pessoa, ou do sistema)
	Email      *struct { // formato até a 0.0.51 (lista de e-mails): ainda aceito
		To []string `json:"to"`
	} `json:"email"`
}

type channelView struct {
	store.Channel
	Emails   []string       `json:"emails"`
	Telegram []string       `json:"telegram"`
	Legacy   map[string]any `json:"legacy,omitempty"` // canal de antes dos remetentes, com SMTP ou bot próprios
	// MailSender e TgSender: o remetente escolhido (0 = o padrão)
	MailSender int64 `json:"mail_sender"`
	TgSender   int64 `json:"tg_sender"`
}

// channelView mostra para quem o destinatário manda. Canais antigos (com o próprio SMTP ou token) aparecem marcados.
func (s *Server) channelView(c store.Channel) channelView {
	v := channelView{Channel: c, Emails: []string{}, Telegram: []string{}}
	plain, err := s.Box.Open(c.Config)
	if err != nil {
		return v
	}
	switch c.Type {
	case notify.TypeContact:
		var ct notify.Contact
		if json.Unmarshal([]byte(plain), &ct) == nil {
			v.Emails, v.Telegram = append(v.Emails, ct.Emails...), append(v.Telegram, ct.Telegram...)
			v.MailSender, v.TgSender = ct.MailSender, ct.TgSender
		}
	case "email":
		var e notify.EmailConfig
		if json.Unmarshal([]byte(plain), &e) == nil {
			v.Emails = append(v.Emails, e.To...)
			v.Legacy = map[string]any{"own_server": e.Host}
		}
	case "telegram":
		var legacy notify.TelegramConfig
		if json.Unmarshal([]byte(plain), &legacy) == nil {
			v.Telegram = append(v.Telegram, legacy.ChatIDs...)
			v.Legacy = map[string]any{"own_bot": true}
		}
	}
	return v
}

func (s *Server) listChannels(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	cs, err := s.Store.ListChannels(r.Context())
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	out := make([]channelView, 0, len(cs))
	for _, c := range cs {
		if seesTeam(cu.Scope, c.TeamID) {
			out = append(out, s.channelView(c))
		}
	}
	writeJSON(w, 200, map[string]any{"channels": out})
}

// buildChannel valida e monta o destinatário (os remetentes ficam em Notificações › Remetentes). old: o destinatário
// gravado, de onde vêm os remetentes não informados na edição.
// team: a equipe do destinatário (os remetentes escolhidos são dela ou, para quem vê tudo, do sistema).
func (s *Server) buildChannel(ctx context.Context, sc store.Scope, team int64, in channelIn, old notify.Contact) (sealed, msg string) {
	c := notify.Contact{Emails: in.Emails, Telegram: in.Telegram, MailSender: old.MailSender, TgSender: old.TgSender}
	if in.Email != nil {
		c.Emails = append(c.Emails, in.Email.To...)
	}
	for _, x := range []struct {
		v    *int64
		dst  *int64
		kind string
		what string
	}{{in.MailSender, &c.MailSender, notify.SenderMail, "o remetente de e-mail"}, {in.TgSender, &c.TgSender, notify.SenderTelegram, "o bot do Telegram"}} {
		if x.v == nil {
			continue
		}
		if *x.v > 0 {
			if sd, err := s.Store.GetSender(ctx, *x.v); err != nil || sd.Kind != x.kind || !seesTeam(sc, sd.TeamID) || (sd.TeamID != 0 && sd.TeamID != team) {
				return "", x.what + " escolhido não existe mais: escolha outro"
			}
		}
		*x.dst = max(*x.v, 0)
	}
	c, err := notify.NormalizeContact(c)
	if err != nil {
		return "", err.Error()
	}
	b, _ := json.Marshal(c)
	sealed, _ = s.Box.Seal(string(b))
	return sealed, ""
}

func (s *Server) createChannel(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in channelIn
	if !decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !cloudNameRE.MatchString(in.Name) {
		writeErr(w, 400, "nome inválido: use 2 a 100 caracteres")
		return
	}
	team, msg := s.newItemTeam(r.Context(), cu, in.TeamID, "do destinatário")
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	sealed, msg := s.buildChannel(r.Context(), cu.Scope, team, in, notify.Contact{})
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	enabled := in.Enabled == nil || *in.Enabled
	id, err := s.Store.CreateChannelIn(r.Context(), team, in.Name, notify.TypeContact, sealed, enabled)
	if errors.Is(err, store.ErrDuplicate) {
		writeErr(w, 409, "já existe um destinatário com esse nome")
		return
	}
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.channel_created", in.Name, s.clientIP(r))
	writeJSON(w, 201, map[string]int64{"id": id})
}

func (s *Server) updateChannel(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	var in channelIn
	if !ok || !decode(w, r, &in) {
		return
	}
	old, err := s.Store.GetChannel(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "destinatário não encontrado")
		return
	}
	name := old.Name
	if in.Name != "" {
		name = strings.TrimSpace(in.Name)
		if !cloudNameRE.MatchString(name) {
			writeErr(w, 400, "nome inválido")
			return
		}
	}
	sealed, typ := old.Config, old.Type
	if in.Email != nil || in.Emails != nil || in.Telegram != nil || in.MailSender != nil || in.TgSender != nil {
		cur := s.channelView(*old)
		if in.Emails == nil && in.Email == nil {
			in.Emails = cur.Emails
		}
		if in.Telegram == nil {
			in.Telegram = cur.Telegram
		}
		sl, msg := s.buildChannel(r.Context(), cu.Scope, old.TeamID, in, notify.Contact{MailSender: cur.MailSender, TgSender: cur.TgSender})
		if msg != "" {
			writeErr(w, 400, msg)
			return
		}
		sealed, typ = sl, notify.TypeContact // um canal antigo, ao ser editado, passa a usar os remetentes centrais
	}
	enabled := old.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if err := s.Store.UpdateChannel(r.Context(), id, name, sealed, enabled); err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			writeErr(w, 409, "já existe um destinatário com esse nome")
			return
		}
		writeErr(w, 500, "erro interno")
		return
	}
	if typ != old.Type {
		if err := s.Store.SetChannelKind(r.Context(), id, typ, sealed); err != nil {
			writeErr(w, 500, "erro interno")
			return
		}
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.channel_updated", name, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) deleteChannel(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	c, err := s.Store.GetChannel(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "canal não encontrado")
		return
	}
	_ = s.Store.DeleteChannel(r.Context(), id)
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.channel_deleted", c.Name, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) testChannel(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok || s.Notifier == nil {
		writeErr(w, 400, "id inválido")
		return
	}
	if _, err := s.Store.GetChannel(r.Context(), id); err != nil {
		writeErr(w, 404, "canal não encontrado")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	if err := s.Notifier.SendTest(ctx, id); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.channel_tested", strconv.FormatInt(id, 10), s.clientIP(r))
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------------------------------------------------------------- regras

type ruleIn struct {
	Name       string           `json:"name"`
	Event      string           `json:"event"`
	Enabled    *bool            `json:"enabled"`
	JobIDs     []int64          `json:"job_ids"`
	ChannelIDs []int64          `json:"channel_ids"`
	Params     store.RuleParams `json:"params"`
}

func (s *Server) buildRule(ctx context.Context, in ruleIn, id int64) (*store.Rule, string) {
	in.Name = strings.TrimSpace(in.Name)
	if !cloudNameRE.MatchString(in.Name) {
		return nil, "nome inválido: use 2 a 100 caracteres"
	}
	if !ruleEvents[in.Event] {
		return nil, "tipo de evento inválido"
	}
	if len(in.ChannelIDs) == 0 {
		return nil, "escolha pelo menos um canal de envio"
	}
	for _, cid := range in.ChannelIDs {
		if _, err := s.Store.GetChannel(ctx, cid); err != nil {
			return nil, "canal inexistente"
		}
	}
	for _, jid := range in.JobIDs {
		if _, err := s.Store.GetJob(ctx, jid); err != nil {
			return nil, "job inexistente"
		}
	}
	p := in.Params
	switch in.Event {
	case "daily_report":
		if p.Time == "" {
			p.Time = "07:00"
		}
		if !timeRE.MatchString(p.Time) {
			return nil, "horário inválido (use HH:MM)"
		}
		if p.Timezone == "" {
			p.Timezone = notify.DefaultTZ
		}
		if _, err := time.LoadLocation(p.Timezone); err != nil {
			return nil, "fuso horário inválido"
		}
		in.JobIDs = nil
	case "agent_offline":
		if p.OfflineMin == 0 {
			p.OfflineMin = 15
		}
		if p.OfflineMin < 1 || p.OfflineMin > 1440 {
			return nil, "minutos de silêncio inválidos (1 a 1440)"
		}
		in.JobIDs, p.AttachPDF = nil, false
		p.Time, p.Timezone, p.OnlyProblems = "", notify.DefaultTZ, false
	default:
		p.Time, p.OnlyProblems, p.OfflineMin, p.AttachPDF = "", false, 0, false
		if p.Timezone == "" {
			p.Timezone = notify.DefaultTZ
		}
		if _, err := time.LoadLocation(p.Timezone); err != nil {
			return nil, "fuso horário inválido"
		}
	}
	enabled := in.Enabled == nil || *in.Enabled
	return &store.Rule{ID: id, Name: in.Name, Event: in.Event, Enabled: enabled, JobIDs: in.JobIDs, ChannelIDs: in.ChannelIDs, Params: p}, ""
}

func (s *Server) listRules(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	rs, err := s.Store.ListRules(r.Context())
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	writeJSON(w, 200, map[string]any{"rules": rs})
}

func (s *Server) createRule(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in ruleIn
	if !decode(w, r, &in) {
		return
	}
	rule, msg := s.buildRule(r.Context(), in, 0)
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	id, err := s.Store.CreateRule(r.Context(), rule)
	if errors.Is(err, store.ErrDuplicate) {
		writeErr(w, 409, "já existe uma regra com esse nome")
		return
	}
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.rule_created", rule.Name, s.clientIP(r))
	writeJSON(w, 201, map[string]int64{"id": id})
}

func (s *Server) updateRule(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	var in ruleIn
	if !ok || !decode(w, r, &in) {
		return
	}
	if _, err := s.Store.GetRule(r.Context(), id); err != nil {
		writeErr(w, 404, "regra não encontrada")
		return
	}
	rule, msg := s.buildRule(r.Context(), in, id)
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if err := s.Store.UpdateRule(r.Context(), rule); err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			writeErr(w, 409, "já existe uma regra com esse nome")
			return
		}
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.rule_updated", rule.Name, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) deleteRule(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	rule, err := s.Store.GetRule(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "regra não encontrada")
		return
	}
	_ = s.Store.DeleteRule(r.Context(), id)
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.rule_deleted", rule.Name, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) sendRuleNow(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok || s.Notifier == nil {
		writeErr(w, 400, "id inválido")
		return
	}
	if err := s.Notifier.QueueRuleNow(r.Context(), id); err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.send_now", strconv.FormatInt(id, 10), s.clientIP(r))
	writeJSON(w, 202, map[string]bool{"ok": true})
}

func (s *Server) notifyLog(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if n <= 0 || n > 500 {
		n = 100
	}
	var ns []store.Notification
	var err error
	if cu.Scope.All {
		ns, err = s.Store.ListNotifications(r.Context(), n)
	} else { // 0.0.90: só os envios dos destinatários das equipes da pessoa
		ns, err = s.Store.ListNotificationsOf(r.Context(), cu.Scope.TeamIDs(), n)
	}
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	writeJSON(w, 200, map[string]any{"notifications": ns})
}

// dailyPDF baixa o relatório diário (agora) em PDF A4.
func (s *Server) dailyPDF(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	if s.Notifier == nil {
		writeErr(w, 503, "relatórios indisponíveis")
		return
	}
	d, pdf, err := s.Notifier.PreviewIn(r.Context(), cu.Scope)
	if errors.Is(err, notify.ErrNothingInScope) {
		writeErr(w, 404, "nenhum servidor nas suas equipes")
		return
	}
	if err != nil {
		writeErr(w, 500, "não foi possível gerar o relatório")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/pdf")
	h.Set("Content-Disposition", fmt.Sprintf(`inline; filename="Relatorio-Backup-%s.pdf"`, d.Generated.Format("2006-01-02")))
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(pdf)
}

func (s *Server) getNotifySettings(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	m, _ := s.Store.GetSettings(r.Context(), "app.base_url")
	writeJSON(w, 200, map[string]string{"base_url": m["app.base_url"]})
}

func (s *Server) saveNotifySettings(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in struct {
		BaseURL string `json:"base_url"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	if in.BaseURL != "" {
		u, err := url.Parse(in.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(in.BaseURL) > 255 {
			writeErr(w, 400, "endereço inválido: use http:// ou https://")
			return
		}
	}
	if err := s.Store.SetSetting(r.Context(), "app.base_url", in.BaseURL); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "notify.settings", in.BaseURL, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}
