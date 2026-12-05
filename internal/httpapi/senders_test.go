package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/notify"
)

// fakeMsg captura os e-mails e mensagens do Telegram mandados na hora.
type fakeMsg struct {
	mails   []fakeMail
	tg      []string
	mailErr error
	tgErr   error
	lastCfg notify.EmailConfig
}

type fakeMail struct{ to, subject, text string }

func (f *fakeMsg) SendMail(_ context.Context, cfg notify.EmailConfig, to, subject, text, _ string, _ []notify.Inline) error {
	f.lastCfg = cfg
	if f.mailErr != nil {
		return f.mailErr
	}
	f.mails = append(f.mails, fakeMail{to, subject, text})
	return nil
}
func (f *fakeMsg) TelegramMe(_ context.Context, token string) (string, error) {
	if token == "123456:TOKEN-RECUSADO-XXXXXXXXXXX" {
		return "", errors.New("o Telegram recusou o token do bot (confira com o @BotFather)")
	}
	return "coruja_bot", nil
}
func (f *fakeMsg) TelegramSend(_ context.Context, _, chat, _ string) error {
	if f.tgErr != nil {
		return f.tgErr
	}
	f.tg = append(f.tg, chat)
	return nil
}

var smtpOK = map[string]any{"host": "smtp.exemplo.com", "port": 587, "security": "starttls", "auth": "login", "user": "backup@exemplo.com", "password": "senha-smtp-secreta",
	"from": "backup@exemplo.com", "from_name": "Coruja Backup", "reply_to": "ti@exemplo.com"}

func TestRemetentesECanais(t *testing.T) {
	e := newEnv(t)
	fm := &fakeMsg{}
	e.api.Msg = fm
	fn := &fakeNotifier{}
	e.api.Notifier = fn
	adm := setupAdmin(e)

	if m := adm.mustOK("GET", "/api/notify/senders", nil); m["mail"].(map[string]any)["configured"] != false || m["telegram"].(map[string]any)["configured"] != false {
		t.Fatalf("nada configurado: %v", m)
	}
	with := func(k string, v any) map[string]any {
		c := map[string]any{}
		for a, b := range smtpOK {
			c[a] = b
		}
		if v == nil {
			delete(c, k)
		} else {
			c[k] = v
		}
		return c
	}
	for name, body := range map[string]map[string]any{
		"servidor vazio":       with("host", ""),
		"servidor com espaço":  with("host", "a b"),
		"porta":                with("port", 70000),
		"segurança":            with("security", "ssl3"),
		"autenticação":         with("auth", "ntlm"),
		"sem usuário":          with("user", ""),
		"remetente":            with("from", "sem-arroba"),
		"responder para":       with("reply_to", "x@"),
		"remetente com quebra": with("from", "a@b.com\r\nBcc: x@y.com"),
		"sem senha":            with("password", nil),
	} {
		if code, _ := adm.do("PUT", "/api/notify/senders/mail", body); code != 400 {
			t.Errorf("%s: esperava 400, veio %d", name, code)
		}
	}
	// teste antes de salvar: e-mail de teste ao endereço escolhido, com o Reply-To
	r := adm.mustOK("POST", "/api/notify/senders/mail/test", with("test_to", "eu@exemplo.com"))
	if r["ok"] != true || len(fm.mails) != 1 || fm.mails[0].to != "eu@exemplo.com" || fm.lastCfg.ReplyTo != "ti@exemplo.com" || !fm.lastCfg.UsesAuth() {
		t.Fatalf("teste do SMTP: %v %+v %+v", r, fm.mails, fm.lastCfg)
	}
	fm.mailErr = errors.New("dial tcp: lookup smtp.exemplo.com: no such host")
	if r := adm.mustOK("POST", "/api/notify/senders/mail/test", with("test_to", "eu@exemplo.com")); r["ok"] != false || !strings.Contains(r["error"].(string), "DNS") {
		t.Fatalf("erro explicado: %v", r)
	}
	fm.mailErr = nil
	adm.mustOK("PUT", "/api/notify/senders/mail", smtpOK)
	got := adm.mustOK("GET", "/api/notify/senders", nil)
	raw := jsonString(got)
	if strings.Contains(raw, "senha-smtp-secreta") || got["mail"].(map[string]any)["has_password"] != true || got["mail"].(map[string]any)["reply_to"] != "ti@exemplo.com" {
		t.Fatalf("a senha nunca volta para a tela: %s", raw)
	}
	st, _ := e.api.Store.GetSettings(context.Background(), notify.KeyMail)
	if !strings.HasPrefix(st[notify.KeyMail], "v1:") || strings.Contains(st[notify.KeyMail], "smtp.exemplo.com") {
		t.Fatal("o remetente fica cifrado no banco")
	}
	// senha vazia com o mesmo usuário mantém a gravada; sem autenticação apaga usuário e senha
	adm.mustOK("PUT", "/api/notify/senders/mail", with("password", ""))
	if c, _, _ := notify.LoadMail(context.Background(), e.api.Store, e.api.Box); c.Password != "senha-smtp-secreta" {
		t.Fatalf("senha mantida: %+v", c)
	}
	adm.mustOK("PUT", "/api/notify/senders/mail", map[string]any{"host": "relay.interno", "port": 25, "security": "none", "auth": "none", "from": "backup@exemplo.com"})
	if c, _, _ := notify.LoadMail(context.Background(), e.api.Store, e.api.Box); c.User != "" || c.Password != "" || c.UsesAuth() {
		t.Fatalf("sem autenticação: %+v", c)
	}

	// bot do Telegram: só o token (os destinatários ficam em Destinatários)
	if code, _ := adm.do("PUT", "/api/notify/senders/telegram", map[string]any{"token": "abc"}); code != 400 {
		t.Fatalf("token ruim: %d", code)
	}
	adm.mustOK("PUT", "/api/notify/senders/telegram", map[string]any{"token": "123456:ABCDEFGHIJKLMNOPQRSTUVWX"})
	raw = jsonString(adm.mustOK("GET", "/api/notify/senders", nil))
	if strings.Contains(raw, "ABCDEFGHIJKLMNOPQRSTUVWX") || !strings.Contains(raw, `"has_token":true`) || strings.Contains(raw, "recipients") {
		t.Fatalf("o token nunca volta para a tela: %s", raw)
	}
	// salvar sem o token mantém o gravado
	adm.mustOK("PUT", "/api/notify/senders/telegram", map[string]any{})
	if bot, _, _ := notify.LoadBot(context.Background(), e.api.Store, e.api.Box); bot.Token != "123456:ABCDEFGHIJKLMNOPQRSTUVWX" || len(bot.Recipients) != 0 {
		t.Fatalf("token mantido: %+v", bot)
	}
	// teste do bot: confere o token e manda a um chat
	if r := adm.mustOK("POST", "/api/notify/senders/telegram/test", map[string]any{"chat_id": "87646403"}); r["ok"] != true || r["bot"] != "coruja_bot" || len(fm.tg) != 1 {
		t.Fatalf("teste do bot: %v %v", r, fm.tg)
	}
	if code, _ := adm.do("POST", "/api/notify/senders/telegram/test", map[string]any{"chat_id": "abc def"}); code != 400 {
		t.Fatalf("ID inválido: %d", code)
	}
	if r := adm.mustOK("POST", "/api/notify/senders/telegram/test", map[string]any{"token": "123456:TOKEN-RECUSADO-XXXXXXXXXXX"}); r["ok"] != false || !strings.Contains(r["error"].(string), "BotFather") {
		t.Fatalf("token recusado: %v", r)
	}
	fm.tgErr = errors.New("o Telegram recusou (HTTP 400): Bad Request: chat not found")
	if r := adm.mustOK("POST", "/api/notify/senders/telegram/test", map[string]any{"chat_id": "-1003931742209"}); r["ok"] != false || !strings.Contains(r["error"].(string), "mandar uma mensagem ao bot") {
		t.Fatalf("chat não encontrado explicado: %v", r)
	}
	fm.tgErr = nil

	// destinatários: e-mails e/ou IDs do Telegram no mesmo cadastro
	for name, body := range map[string]map[string]any{
		"vazio":         {"name": "Lista", "emails": []string{}, "telegram": []string{}},
		"e-mail ruim":   {"name": "Lista", "emails": []string{"nao-e-email"}},
		"telegram ruim": {"name": "TG", "telegram": []string{"abc def"}},
		"nome curto":    {"name": "X", "emails": []string{"a@x.com"}},
	} {
		if code, _ := adm.do("POST", "/api/notifications/channels", body); code != 400 {
			t.Errorf("destinatário %s: esperava 400, veio %d", name, code)
		}
	}
	lid := int(adm.mustOK("POST", "/api/notifications/channels", map[string]any{"name": "Equipe de TI", "emails": []string{"a@x.com", "b@x.com", "A@x.com"}, "telegram": []string{"-1003931742209", " -1003931742209 ", "@meucanal"}})["id"].(float64))
	adm.mustOK("POST", "/api/notifications/channels", map[string]any{"name": "Só e-mail", "type": "email", "email": map[string]any{"to": []string{"c@x.com"}}}) // formato antigo ainda aceito
	if code, _ := adm.do("POST", "/api/notifications/channels", map[string]any{"name": "Equipe de TI", "emails": []string{"z@x.com"}}); code != 409 {
		t.Fatalf("nome repetido: %d", code)
	}
	list := adm.mustOK("GET", "/api/notifications/channels", nil)["channels"].([]any)
	byName := map[string]map[string]any{}
	for _, c := range list {
		byName[c.(map[string]any)["name"].(string)] = c.(map[string]any)
	}
	ti := byName["Equipe de TI"]
	if ti["type"] != "contact" || len(ti["emails"].([]any)) != 2 || len(ti["telegram"].([]any)) != 2 {
		t.Fatalf("repetidos saem: %v", ti)
	}
	if so := byName["Só e-mail"]; len(so["emails"].([]any)) != 1 || len(so["telegram"].([]any)) != 0 {
		t.Fatalf("só e-mail: %v", so)
	}
	adm.mustOK("PATCH", "/api/notifications/channels/"+itoa(lid), map[string]any{"emails": []string{}, "telegram": []string{"87646403"}})
	if c := adm.mustOK("GET", "/api/notifications/channels", nil)["channels"].([]any)[0].(map[string]any); len(c["emails"].([]any)) != 0 || c["telegram"].([]any)[0] != "87646403" {
		t.Fatalf("editado: %v", c)
	}
	if r := adm.mustOK("POST", "/api/notifications/channels/"+itoa(lid)+"/test", nil); r["ok"] != true || len(fn.tested) != 1 {
		t.Fatalf("teste do destinatário: %v", r)
	}

	// só administradores
	adm.mustOK("POST", "/api/users", map[string]string{"username": "oper-rem", "password": pw, "role": "operator"})
	op := e.client()
	op.mustOK("POST", "/api/login", map[string]string{"username": "oper-rem", "password": pw})
	for _, p := range []string{"/api/notify/senders", "/api/notifications/channels"} {
		if code, _ := op.do("GET", p, nil); code != 403 {
			t.Errorf("operador em %s: %d", p, code)
		}
	}
}

// Canais criados antes dos remetentes centrais (cada um com o seu SMTP ou token) viram listas de destinatários.
func TestConversaoDosCanaisAntigos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	seal := func(v any) string { b, _ := json.Marshal(v); s, _ := e.api.Box.Seal(string(b)); return s }
	smtp := notify.EmailConfig{Host: "smtp.a.com", Port: 587, Security: "starttls", User: "u", Password: "p", From: "b@a.com", To: []string{"x@a.com"}}
	other := smtp
	other.Host, other.To = "smtp.outro.com", []string{"y@a.com"}
	id1, _ := e.api.Store.CreateChannel(ctx, "Mail A", "email", seal(smtp), true)
	id2, _ := e.api.Store.CreateChannel(ctx, "Mail outro", "email", seal(other), true)
	id3, _ := e.api.Store.CreateChannel(ctx, "TG", "telegram", seal(notify.TelegramConfig{Token: "111:TOKENTOKENTOKENTOKENTOKEN", ChatIDs: []string{"10", "-20"}}), true)
	n, err := notify.ConvertLegacyChannels(ctx, e.api.Store, e.api.Box)
	if err != nil || n != 2 {
		t.Fatalf("convertidos: %d %v", n, err)
	}
	m, ok, _ := notify.LoadMail(ctx, e.api.Store, e.api.Box)
	if !ok || m.Host != "smtp.a.com" || m.Auth != "login" || len(m.To) != 0 {
		t.Fatalf("remetente: %+v", m)
	}
	b, ok, _ := notify.LoadBot(ctx, e.api.Store, e.api.Box)
	if !ok || len(b.Recipients) != 2 {
		t.Fatalf("bot: %+v", b)
	}
	open := func(id int64) string {
		c, _ := e.api.Store.GetChannel(ctx, id)
		p, _ := e.api.Box.Open(c.Config)
		return p
	}
	if p := open(id1); strings.Contains(p, "smtp") || !strings.Contains(p, "x@a.com") {
		t.Fatalf("canal A vira lista: %s", p)
	}
	if p := open(id2); !strings.Contains(p, "smtp.outro.com") {
		t.Fatalf("o canal com outro SMTP mantém o dele: %s", p)
	}
	if p := open(id3); strings.Contains(p, "TOKEN") || !strings.Contains(p, b.Recipients[0].ID) {
		t.Fatalf("canal do Telegram vira lista: %s", p)
	}
	if n, _ := notify.ConvertLegacyChannels(ctx, e.api.Store, e.api.Box); n != 0 {
		t.Fatalf("rodar de novo não muda nada: %d", n)
	}

	// 0.0.52: as listas viram destinatários; quem estava só no bot vira um destinatário próprio
	b.Recipients = append(b.Recipients, notify.TgRecipient{ID: "solto", Name: "Mail A", ChatID: "-30"})
	_ = notify.SaveBot(ctx, e.api.Store, e.api.Box, b)
	n, err = notify.ConvertToContacts(ctx, e.api.Store, e.api.Box)
	if err != nil || n != 3 {
		t.Fatalf("convertidos para destinatários: %d %v", n, err)
	}
	kind := func(id int64) string { c, _ := e.api.Store.GetChannel(ctx, id); return c.Type }
	if kind(id1) != "contact" || kind(id2) != "email" || kind(id3) != "contact" {
		t.Fatalf("tipos: %s %s %s", kind(id1), kind(id2), kind(id3))
	}
	if p := open(id1); !strings.Contains(p, `"emails":["x@a.com"]`) {
		t.Fatalf("e-mails: %s", p)
	}
	if p := open(id3); !strings.Contains(p, `"telegram":["10","-20"]`) {
		t.Fatalf("IDs do Telegram: %s", p)
	}
	chans, _ := e.api.Store.ListChannels(ctx)
	found := false
	for _, c := range chans {
		if c.Name == "Mail A (Telegram 2)" && c.Type == "contact" {
			found = strings.Contains(open(c.ID), `"-30"`)
		}
	}
	if !found || len(chans) != 4 {
		t.Fatalf("destinatário criado a partir do bot (nome sem conflito): %+v", chans)
	}
	if b, ok, _ := notify.LoadBot(ctx, e.api.Store, e.api.Box); !ok || len(b.Recipients) != 0 {
		t.Fatalf("o bot fica só com o token: %+v", b)
	}
	if n, _ := notify.ConvertToContacts(ctx, e.api.Store, e.api.Box); n != 0 {
		t.Fatalf("rodar de novo não muda nada: %d", n)
	}
}

var codeRE = regexp.MustCompile(`\b(\d{6})\b`)

func lastCode(t *testing.T, fm *fakeMsg) string {
	t.Helper()
	if len(fm.mails) == 0 {
		t.Fatal("nenhum e-mail com código")
	}
	m := codeRE.FindStringSubmatch(fm.mails[len(fm.mails)-1].text)
	if m == nil {
		t.Fatalf("e-mail sem código: %q", fm.mails[len(fm.mails)-1].text)
	}
	return m[1]
}

func TestDoisFatoresPorEmail(t *testing.T) {
	e := newEnv(t)
	fm := &fakeMsg{}
	e.api.Msg = fm
	adm := setupAdmin(e)

	// sem o envio de e-mail configurado, a opção não aparece e não ativa
	if o := adm.mustOK("GET", "/api/me/2fa/options", nil); o["email_available"] != false {
		t.Fatalf("sem SMTP: %v", o)
	}
	if code, _ := adm.do("POST", "/api/me/2fa/email/code", map[string]any{"purpose": "enable", "email": "admin@exemplo.com"}); code != 409 {
		t.Fatalf("sem SMTP, sem código: %d", code)
	}
	adm.mustOK("PUT", "/api/notify/senders/mail", smtpOK)
	if o := adm.mustOK("GET", "/api/me/2fa/options", nil); o["email_available"] != true {
		t.Fatalf("com SMTP: %v", o)
	}

	// ativar: o código vai ao e-mail informado, que fica confirmado
	if code, _ := adm.do("POST", "/api/me/2fa/email/code", map[string]any{"purpose": "enable", "email": "nao-e-email"}); code != 400 {
		t.Fatalf("e-mail inválido: %d", code)
	}
	r := adm.mustOK("POST", "/api/me/2fa/email/code", map[string]any{"purpose": "enable", "email": "admin@exemplo.com"})
	if r["email_hint"] != "a***@exemplo.com" || fm.mails[0].to != "admin@exemplo.com" || !strings.Contains(fm.mails[0].subject, "código") {
		t.Fatalf("código de ativação: %v %+v", r, fm.mails)
	}
	if code, _ := adm.do("POST", "/api/me/2fa/email/code", map[string]any{"purpose": "enable", "email": "admin@exemplo.com"}); code != 429 {
		t.Fatalf("reenvio antes de 1 minuto: %d", code)
	}
	if code, _ := adm.do("POST", "/api/me/2fa/email/enable", map[string]any{"code": "000000"}); code != 400 {
		t.Fatalf("código errado: %d", code)
	}
	codes := adm.mustOK("POST", "/api/me/2fa/email/enable", map[string]any{"code": lastCode(t, fm)})["recovery_codes"].([]any)
	if len(codes) != 8 {
		t.Fatalf("códigos de recuperação: %v", codes)
	}
	me := adm.mustOK("GET", "/api/me", nil)["user"].(map[string]any)
	if me["totp_enabled"] != true || me["mfa_method"] != "email" || me["email"] != "admin@exemplo.com" {
		t.Fatalf("2FA por e-mail ativo: %v", me)
	}
	// com o 2FA por e-mail, o e-mail não muda (o código iria para outro lugar)
	if code, _ := adm.do("PUT", "/api/me/email", map[string]any{"email": "outro@exemplo.com"}); code != 409 {
		t.Fatalf("troca de e-mail com 2FA por e-mail: %d", code)
	}

	// login: o código chega por e-mail; senha certa não basta
	c := e.client()
	r = c.mustOK("POST", "/api/login", map[string]string{"username": "admin", "password": pw})
	if r["needs_2fa"] != true || r["method"] != "email" || r["email_hint"] != "a***@exemplo.com" {
		t.Fatalf("login pede o código: %v", r)
	}
	if code, _ := c.do("GET", "/api/me", nil); code != 401 {
		t.Fatalf("sem o código não entra: %d", code)
	}
	if code, _ := c.do("POST", "/api/login/2fa", map[string]string{"code": "123456"}); code != 401 {
		t.Fatalf("código errado: %d", code)
	}
	loginCode := lastCode(t, fm)
	c.mustOK("POST", "/api/login/2fa", map[string]string{"code": loginCode})
	if code, _ := c.do("GET", "/api/me", nil); code != 200 {
		t.Fatalf("entrou com o código: %d", code)
	}
	// o código é de uso único
	c2 := e.client()
	c2.mustOK("POST", "/api/login", map[string]string{"username": "admin", "password": pw})
	if code, _ := c2.do("POST", "/api/login/2fa", map[string]string{"code": loginCode}); code != 401 {
		t.Fatalf("código usado de novo: %d", code)
	}
	// vencido: depois de 10 minutos o código não vale mais
	e.now = e.now.Add(2 * time.Minute)
	c3 := e.client()
	c3.mustOK("POST", "/api/login", map[string]string{"username": "admin", "password": pw})
	stale := lastCode(t, fm)
	e.now = e.now.Add(11 * time.Minute)
	if code, _ := c3.do("POST", "/api/login/2fa", map[string]string{"code": stale}); code != 401 {
		t.Fatalf("código vencido: %d", code)
	}
	// reenviar: não antes de 1 minuto; depois, um código novo (o anterior deixa de valer)
	c6 := e.client()
	c6.mustOK("POST", "/api/login", map[string]string{"username": "admin", "password": pw})
	first := lastCode(t, fm)
	if code, _ := c6.do("POST", "/api/login/2fa/resend", nil); code != 429 {
		t.Fatalf("reenvio imediato: %d", code)
	}
	e.now = e.now.Add(61 * time.Second)
	if code, _ := c6.do("POST", "/api/login/2fa/resend", nil); code != 200 {
		t.Fatalf("reenvio depois de 1 minuto: %d", code)
	}
	second := lastCode(t, fm)
	if first != second {
		if code, _ := c6.do("POST", "/api/login/2fa", map[string]string{"code": first}); code != 401 {
			t.Fatalf("o código anterior deixa de valer: %d", code)
		}
	}
	c6.mustOK("POST", "/api/login/2fa", map[string]string{"code": second})
	// código de recuperação continua valendo
	c4 := e.client()
	c4.mustOK("POST", "/api/login", map[string]string{"username": "admin", "password": pw})
	c4.mustOK("POST", "/api/login/2fa", map[string]string{"code": codes[0].(string)})

	// SMTP fora do ar no login: o login avisa e o código de recuperação resolve
	fm.mailErr = errors.New("dial tcp: i/o timeout")
	e.now = e.now.Add(2 * time.Minute)
	c5 := e.client()
	r = c5.mustOK("POST", "/api/login", map[string]string{"username": "admin", "password": pw})
	if r["needs_2fa"] != true || !strings.Contains(r["send_error"].(string), "recuperação") {
		t.Fatalf("SMTP fora: %v", r)
	}
	c5.mustOK("POST", "/api/login/2fa", map[string]string{"code": codes[1].(string)})
	fm.mailErr = nil

	// desativar pede senha e um código novo (de desativação)
	e.now = e.now.Add(2 * time.Minute)
	adm.mustOK("POST", "/api/me/2fa/email/code", map[string]any{"purpose": "disable"})
	if code, _ := adm.do("POST", "/api/me/2fa/disable", map[string]any{"password": "errada", "code": lastCode(t, fm)}); code != 400 {
		t.Fatalf("senha errada: %d", code)
	}
	e.now = e.now.Add(2 * time.Minute)
	adm.mustOK("POST", "/api/me/2fa/email/code", map[string]any{"purpose": "disable"})
	adm.mustOK("POST", "/api/me/2fa/disable", map[string]any{"password": pw, "code": lastCode(t, fm)})
	if me := adm.mustOK("GET", "/api/me", nil)["user"].(map[string]any); me["totp_enabled"] != false {
		t.Fatalf("2FA desligado: %v", me)
	}
	adm.mustOK("PUT", "/api/me/email", map[string]any{"email": "outro@exemplo.com"})
	if code, _ := adm.do("PUT", "/api/me/email", map[string]any{"email": "x"}); code != 400 {
		t.Fatalf("e-mail inválido: %d", code)
	}
}
