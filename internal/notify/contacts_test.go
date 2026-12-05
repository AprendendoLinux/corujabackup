package notify

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Um destinatário com e-mail e Telegram recebe pelos dois, com o remetente e o bot centrais.
func TestDestinatarioComEmailETelegram(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	srv := newFakeSMTP(t, "starttls", "relay@x.com", "segredo-smtp")
	tg := newFakeTG(t, tgToken)
	r.svc.Telegram = Telegram{Base: tg.URL}
	contact := func(name string, c Contact) int64 {
		b, _ := json.Marshal(c)
		s, _ := r.box.Seal(string(b))
		id, err := r.st.CreateChannel(ctx, name, TypeContact, s, true)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	ti := contact("TI", Contact{Emails: []string{"ti@x.com", "chefe@x.com"}, Telegram: []string{"111", "-222"}})
	r.rule("falhas", "run_failed", []int64{ti}, store.RuleParams{})

	// sem remetentes: não manda e não fica repetindo (o problema é de configuração)
	r.svc.OnRunFinished(ctx, r.finishRun("u1", "failed", "x"))
	r.svc.Tick(ctx)
	if n := r.log()[0]; n.Status != "failed" || !strings.Contains(n.Error, "Remetentes") {
		t.Fatalf("sem remetentes: %+v", n)
	}

	if err := SaveMail(ctx, r.st, r.box, EmailConfig{Host: "127.0.0.1", Port: srv.Port(), Security: "starttls", Auth: "login", User: "relay@x.com", Password: "segredo-smtp", From: "backup@x.com", SkipVerify: true}); err != nil {
		t.Fatal(err)
	}
	if err := SaveBot(ctx, r.st, r.box, TelegramBot{Token: tgToken}); err != nil {
		t.Fatal(err)
	}
	r.svc.OnRunFinished(ctx, r.finishRun("u2", "failed", "x"))
	r.svc.Tick(ctx)
	if ms := srv.Messages(); len(ms) != 1 || len(ms[0].Rcpts) != 2 {
		t.Fatalf("e-mail: %+v", ms)
	}
	if len(tg.Messages) != 2 || tg.Messages[0]["chat"] != "111" || tg.Messages[1]["chat"] != "-222" {
		t.Fatalf("telegram: %v", tg.Messages)
	}
	if n := r.log()[0]; n.Status != "sent" || strings.Contains(n.Subject, "falhou") {
		t.Fatalf("enviado: %+v", n)
	}

	// entrega parcial: não repete (duplicaria), mas fica anotada
	tg.Fail["-222"] = "Forbidden: bot was kicked from the group chat"
	r.svc.OnRunFinished(ctx, r.finishRun("u3", "failed", "x"))
	r.svc.Tick(ctx)
	if n := r.log()[0]; n.Status != "sent" || !strings.Contains(n.Subject, "falhou em 1 de 3 envios") || !strings.Contains(n.Subject, "-222") {
		t.Fatalf("parcial: %+v", n)
	}
	r.svc.Tick(ctx)
	if len(srv.Messages()) != 2 {
		t.Fatalf("não reenvia o e-mail: %d", len(srv.Messages()))
	}

	// só Telegram, e ele falhou: tenta de novo mais tarde
	so := contact("Grupo", Contact{Telegram: []string{"-222"}})
	r.rule("falhas 2", "run_failed", []int64{so}, store.RuleParams{})
	r.svc.OnRunFinished(ctx, r.finishRun("u4", "failed", "x"))
	r.svc.Tick(ctx)
	pend := 0
	for _, n := range r.log() {
		if n.ChannelName == "Grupo" && n.Status == "pending" && n.Attempts == 1 {
			pend++
		}
	}
	if pend != 1 {
		t.Fatalf("nova tentativa: %+v", r.log())
	}
}

func TestNormalizeContact(t *testing.T) {
	c, err := NormalizeContact(Contact{Emails: []string{" a@x.com", "A@x.com", ""}, Telegram: []string{"123", " 123", "@canal_x", "-1001"}})
	if err != nil || len(c.Emails) != 1 || len(c.Telegram) != 3 {
		t.Fatalf("%+v %v", c, err)
	}
	for _, bad := range []Contact{{}, {Emails: []string{"x"}}, {Telegram: []string{"12a"}}, {Telegram: []string{"@ab"}}} {
		if _, err := NormalizeContact(bad); err == nil {
			t.Errorf("devia recusar %+v", bad)
		}
	}
}
