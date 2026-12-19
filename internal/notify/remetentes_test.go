package notify

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// 0.0.83: o SMTP e o bot de antes viram os remetentes padrão; cada destinatário manda pelo remetente escolhido (ou pelo
// padrão); o padrão fica espelhado nas chaves antigas, para uma volta à 0.0.82.
func TestVariosRemetentes(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	smtp1 := newFakeSMTP(t, "starttls", "relay@x.com", "segredo-1")
	smtp2 := newFakeSMTP(t, "starttls", "relay@y.com", "segredo-2")
	const tg2 = "654321:ZYXWVUTSRQPONMLKJIHGFEDCBA"
	tg := newFakeTG(t, tgToken)
	tg.Tokens[tg2] = true
	r.svc.Telegram = Telegram{Base: tg.URL}
	cfg1 := EmailConfig{Host: "127.0.0.1", Port: smtp1.Port(), Security: "starttls", Auth: "login", User: "relay@x.com", Password: "segredo-1", From: "backup@x.com", SkipVerify: true}
	cfg2 := EmailConfig{Host: "127.0.0.1", Port: smtp2.Port(), Security: "starttls", Auth: "login", User: "relay@y.com", Password: "segredo-2", From: "backup@y.com", SkipVerify: true}

	// instalação sem SMTP nem bot: a subida não inventa remetentes vazios
	if n, err := EnsureSenders(ctx, r.st, r.box); err != nil || n != 0 {
		t.Fatalf("sem remetentes: %d %v", n, err)
	}
	if _, err := ConvertToContacts(ctx, r.st, r.box); err != nil {
		t.Fatal(err)
	}
	if all, _ := r.st.ListSenders(ctx, ""); len(all) != 0 {
		t.Fatalf("nenhum remetente inventado: %+v", all)
	}

	// como a 0.0.82 deixou: o SMTP e o bot só nas chaves de settings
	seal := func(v any) string {
		b, _ := json.Marshal(v)
		s, err := r.box.Seal(string(b))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	_ = r.st.SetSetting(ctx, KeyMail, seal(cfg1))
	_ = r.st.SetSetting(ctx, KeyTelegram, seal(TelegramBot{Token: tgToken}))
	if n, err := EnsureSenders(ctx, r.st, r.box); err != nil || n != 2 {
		t.Fatalf("conversão: %d %v", n, err)
	}
	if n, _ := EnsureSenders(ctx, r.st, r.box); n != 0 {
		t.Fatalf("a conversão roda uma vez só: %d", n)
	}
	all, _ := r.st.ListSenders(ctx, "")
	if len(all) != 2 || !all[0].IsDefault || !all[1].IsDefault || all[0].Name != "SMTP principal" || all[1].Name != "Bot principal" {
		t.Fatalf("remetentes padrão: %+v", all)
	}
	if c, ok, _ := LoadMail(ctx, r.st, r.box); !ok || c.Password != "segredo-1" {
		t.Fatalf("2FA continua com o SMTP de antes: %+v", c)
	}

	// mais um SMTP e mais um bot; destinatários com e sem escolha
	m2, err := SaveSender(ctx, r.st, r.box, SenderMail, 0, "SMTP do cliente", cfg2)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := SaveSender(ctx, r.st, r.box, SenderTelegram, 0, "Bot do cliente", TelegramBot{Token: tg2})
	if err != nil {
		t.Fatal(err)
	}
	contact := func(name string, c Contact) int64 {
		id, err := r.st.CreateChannel(ctx, name, TypeContact, seal(c), true)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	cli := contact("Cliente", Contact{Emails: []string{"dono@cliente.com"}, Telegram: []string{"333"}, MailSender: m2, TgSender: b2})
	ti := contact("TI", Contact{Emails: []string{"ti@x.com"}, Telegram: []string{"111"}})
	r.rule("falhas", "run_failed", []int64{cli, ti}, store.RuleParams{})
	r.svc.OnRunFinished(ctx, r.finishRun("u1", "failed", "x"))
	r.svc.Tick(ctx)
	if ms := smtp2.Messages(); len(ms) != 1 || ms[0].Rcpts[0] != "dono@cliente.com" {
		t.Fatalf("o cliente recebe pelo SMTP dele: %+v", ms)
	}
	if ms := smtp1.Messages(); len(ms) != 1 || ms[0].Rcpts[0] != "ti@x.com" {
		t.Fatalf("a TI recebe pelo padrão: %+v", ms)
	}
	bots := map[string]string{}
	for _, m := range tg.Messages {
		bots[m["chat"]] = m["bot"]
	}
	if bots["333"] != tg2 || bots["111"] != tgToken {
		t.Fatalf("cada um pelo seu bot: %v", bots)
	}

	// o remetente escolhido sumiu: cai no padrão, sem perder o aviso
	if err := r.st.DeleteSender(ctx, m2); err != nil {
		t.Fatal(err)
	}
	r.svc.OnRunFinished(ctx, r.finishRun("u2", "failed", "x"))
	r.svc.Tick(ctx)
	if len(smtp1.Messages()) != 3 {
		t.Fatalf("sem o remetente escolhido, vai pelo padrão: %d", len(smtp1.Messages()))
	}

	// trocar o padrão espelha nas chaves antigas (uma volta à 0.0.82 manda pelo novo padrão)
	if err := r.st.SetDefaultSender(ctx, b2); err != nil {
		t.Fatal(err)
	}
	if err := MirrorDefault(ctx, r.st, SenderTelegram); err != nil {
		t.Fatal(err)
	}
	var old TelegramBot
	if ok, err := loadSealed(ctx, r.st, r.box, KeyTelegram, &old); !ok || err != nil || old.Token != tg2 {
		t.Fatalf("espelho do padrão: %+v %v", old, err)
	}

	// voltou para a 0.0.82 e trocou o SMTP por lá: ao avançar de novo, o padrão acompanha
	cfg3 := cfg1
	cfg3.From = "novo@x.com"
	_ = r.st.SetSetting(ctx, KeyMail, seal(cfg3))
	if n, _ := EnsureSenders(ctx, r.st, r.box); n != 1 {
		t.Fatalf("padrão atualizado pela versão anterior: %d", n)
	}
	if c, _, _ := LoadMail(ctx, r.st, r.box); c.From != "novo@x.com" {
		t.Fatalf("padrão atualizado: %+v", c)
	}
}
