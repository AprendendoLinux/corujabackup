package mikrotik

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// Restauração num RouterOS de verdade (um CHR em contêiner; veja docs/MIKROTIK.md): CORUJA_TEST_MIKROTIK=host,
// com o usuário "coruja" (senha Senha-Coruja-123, num grupo próprio) já criado. Testa o .backup (a configuração feita
// depois some), o "zerar e aplicar" do export (o usuário do Coruja é recriado, com o grupo original) e a recusa do
// /import num roteador que já tem configuração.
func TestRestauracaoNoRouterOS(t *testing.T) {
	host := os.Getenv("CORUJA_TEST_MIKROTIK")
	if host == "" {
		t.Skip("CORUJA_TEST_MIKROTIK não definido")
	}
	c := Config{Host: host, User: "coruja", Password: "Senha-Coruja-123"}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	dial := func() *Router {
		t.Helper()
		r, err := Dial(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	has := func(r *Router, comment string) bool {
		out, err := r.run(`:put [:len [/ip address find where comment=` + quote(comment) + `]]`)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out) != "0"
	}
	r := dial()
	info, err := r.Info()
	if err != nil {
		t.Fatal(err)
	}
	c.HostKey = info.HostKey
	// o usuário de teste fica num grupo próprio (só as políticas do backup), como em produção
	r.run(`:do { /user group add name=coruja-backup policy=ssh,ftp,read,write,policy,test,sensitive } on-error={}`)
	r.run(`/user set [find name="coruja"] group=coruja-backup`)
	r.run(`/system identity set name=sede-teste`)
	r.run(`:do { /ip address add address=192.168.77.1/24 interface=ether1 comment=antes } on-error={}`)
	r.run(`/ip address remove [find where comment~"depois"]`)
	for _, f := range []string{"coruja-restaurar.rsc", "coruja-teste.rsc", "coruja-teste.backup"} {
		r.Remove(f)
	}
	info.Identity = "sede-teste"
	group := r.UserGroup("coruja")
	if group != "coruja-backup" {
		t.Fatalf("grupo do usuário de teste: %q", group)
	}
	export, err := r.Export(info, true)
	if err != nil {
		t.Fatal(err)
	}
	var bk bytes.Buffer
	if _, err := r.Backup(ctx, "Backup-Senha-1", &bk); err != nil {
		t.Fatal(err)
	}
	// 1) .backup: o que foi feito depois some; senha errada é recusada sem mexer no roteador
	r.run(`/ip address add address=10.99.1.1/24 interface=ether1 comment=depois-backup`)
	name, err := r.Upload("coruja-teste.backup", bk.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if err := r.LoadBackup(name, "senha-errada"); err == nil || !strings.Contains(err.Error(), "senha") {
		t.Fatalf("senha errada deveria ser recusada: %v", err)
	}
	if !has(r, "depois-backup") {
		t.Fatal("com a senha errada, nada deveria mudar")
	}
	if err := r.LoadBackup(name, "Backup-Senha-1"); err != nil {
		t.Fatal(err)
	}
	r.Close()
	back, err := WaitBack(ctx, 8*time.Minute, nil, c)
	if err != nil {
		t.Fatal(err)
	}
	if back.HostKey != c.HostKey {
		t.Logf("a chave SSH mudou com o .backup: %s → %s", c.HostKey, back.HostKey)
		c.HostKey = back.HostKey
	}
	r = dial()
	if has(r, "depois-backup") {
		t.Fatal("o endereço criado depois do backup deveria ter sumido")
	}
	r.Remove(name)

	// 2) /import num roteador com configuração: para com erro claro
	sc, err := r.Upload("coruja-teste.rsc", export)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Import(sc); err == nil || !strings.Contains(err.Error(), "zerar e aplicar") {
		t.Fatalf("o /import por cima da configuração deveria parar com erro: %v", err)
	}
	r.Remove(sc)

	// 3) zerar e aplicar: a configuração volta, o que foi feito depois some e o usuário do Coruja continua entrando
	r.run(`/ip address add address=10.99.2.1/24 interface=ether1 comment=depois-rsc`)
	ex, err := r.Upload("coruja-export.rsc", ExportScript(export))
	if err != nil {
		t.Fatal(err)
	}
	sc, err = r.Upload("coruja-restaurar.rsc", AccessScript(c, group, "", ex, "coruja-restaurar.rsc"))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.ResetApply(sc); err == nil || !strings.Contains(err.Error(), "grupo full") {
		t.Fatalf("o usuário de backup não zera o roteador; a mensagem deveria explicar: %v", err)
	}
	r.Close()
	// zerar com o admin (informado só para a restauração); o script recria o usuário do job
	adm := c
	adm.User, adm.Password = "admin", "Admin-Teste-123"
	ra, err := Dial(ctx, adm)
	if err != nil {
		t.Fatal(err)
	}
	if err := ra.ResetApply(sc); err != nil {
		t.Fatal(err)
	}
	ra.Close()
	back, err = WaitBack(ctx, 8*time.Minute, nil, c)
	if err != nil {
		t.Fatalf("depois de zerar, o usuário do Coruja deveria entrar de novo: %v", err)
	}
	c.HostKey = back.HostKey
	r = dial()
	// o script roda no boot, às vezes depois do SSH subir: espera o fim (ele apaga o próprio arquivo)
	if err := r.ScriptDone(ctx, sc, 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	for _, f := range r.ScriptFailures() {
		t.Logf("comando do export que falhou (esperado no CHR, que já nasce com cliente DHCP): %s", f)
	}
	if id, _ := r.Info(); id.Identity != info.Identity {
		t.Fatalf("a identidade deveria voltar: %q (era %q)", id.Identity, info.Identity)
	}
	if g := r.UserGroup("coruja"); g != group {
		t.Fatalf("o usuário do Coruja deveria voltar ao grupo %q: %q", group, g)
	}
	if has(r, "depois-rsc") || !has(r, "antes") {
		t.Fatal("depois de zerar e aplicar, só a configuração do backup deveria existir")
	}
	r.Close()
}

func TestScriptDeAcessoComChave(t *testing.T) {
	s := string(AccessScript(Config{User: "co\"ruja"}, "leitura", "chave.pub", "e.rsc", "x.rsc"))
	for _, want := range []string{`/user add name="co\"ruja" group=full }`, `public-key-file="chave.pub" user="co\"ruja"`, `/import file-name="e.rsc"`, `group="leitura"`, `name="x.rsc"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("faltou %q em:\n%s", want, s)
		}
	}
	if strings.Contains(s, "password=") {
		t.Fatal("com chave, o script não define senha")
	}
	for _, r := range s {
		if r > 126 {
			t.Fatalf("o script de acesso deve ser só ASCII: %q", r)
		}
	}
	e := string(ExportScript([]byte("/system identity\nset name=x\n")))
	if !strings.Contains(e, ":do { /system identity set name=x } on-error=") {
		t.Fatal(e)
	}
}

func TestComandosDoExport(t *testing.T) {
	exp := "# 2026-12-10 by RouterOS 7.24.8\r\n/interface ethernet\r\nset [ find default-name=ether1 ] disable-running-check=no\r\n/user group\r\nadd name=g policy=\"ssh,ftp,read,write,policy,test,sensitive,!local\\\r\n    ,!telnet\"\r\n/ip address\r\nadd address=192.168.77.1/24 comment=antes interface=ether1 network=\\\r\n    192.168.77.0\r\n/system identity set name=x\r\n"
	got := exportCommands([]byte(exp))
	want := []string{
		"/interface ethernet set [ find default-name=ether1 ] disable-running-check=no",
		`/user group add name=g policy="ssh,ftp,read,write,policy,test,sensitive,!local,!telnet"`,
		"/ip address add address=192.168.77.1/24 comment=antes interface=ether1 network=192.168.77.0",
		"/system identity set name=x",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("comandos:\n%s", strings.Join(got, "\n"))
	}
}
