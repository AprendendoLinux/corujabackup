package directory

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

// Teste contra um AD de verdade (ex.: Samba AD DC em contêiner). Só roda com as variáveis:
//
//	CORUJA_TEST_AD_HOST  endereço do controlador de domínio
//	CORUJA_TEST_AD_PASS  senha da conta de consulta (svc-coruja) e dos usuários de teste
//
// O diretório esperado: domínio empresa.local; OUs Empresa/{TI,Financeiro,Grupos}; usuários svc-coruja, ana.souza (TI),
// bruno.lima, carla.dias (desativada), davi.rocha (troca de senha obrigatória); grupos TI ⊂ "Backup Operadores" e
// "Backup Leitura" (bruno, carla).
func TestADReal(t *testing.T) {
	host, pass := os.Getenv("CORUJA_TEST_AD_HOST"), os.Getenv("CORUJA_TEST_AD_PASS")
	if host == "" || pass == "" {
		t.Skip("sem AD de teste (CORUJA_TEST_AD_HOST/CORUJA_TEST_AD_PASS)")
	}
	ctx := context.Background()
	base := Config{Host: host, Domain: "empresa.local", BindUser: "svc-coruja", BindPassword: pass, Security: SecLDAPS, SkipVerify: true}
	cfg, err := base.Normalize()
	if err != nil {
		t.Fatal(err)
	}

	// teste em etapas: tudo certo
	steps, err := Test(ctx, cfg)
	if err != nil {
		t.Fatalf("teste: %v %+v", err, steps)
	}
	t.Logf("etapas: %+v", steps)

	// erros com a etapa e a mensagem certas
	expect := func(c Config, step, frag string) {
		t.Helper()
		c, _ = c.Normalize()
		steps, err := Test(ctx, c)
		var e *Error
		if !errors.As(err, &e) || e.Step != step || !strings.Contains(e.Msg, frag) {
			t.Errorf("esperava etapa %s com %q: %v", step, frag, err)
		}
		if len(steps) == 0 || steps[len(steps)-1].OK {
			t.Errorf("a última etapa deveria ser a que falhou: %+v", steps)
		}
	}
	strict := cfg
	strict.SkipVerify = false
	expect(strict, "tls", "certificado do servidor") // não confiável ou com outro nome: as duas valem
	plain := cfg
	plain.Security, plain.Port = SecNone, 389
	expect(plain, "bind", "conexão segura")
	wrongPass := cfg
	wrongPass.BindPassword = "senha-errada"
	expect(wrongPass, "bind", "usuário ou senha incorretos")
	wrongPort := cfg
	wrongPort.Port = 3389
	expect(wrongPort, "tcp", "porta 3389")
	noHost := cfg
	noHost.Host = "nao-existe.invalid"
	expect(noHost, "dns", "não foi encontrado no DNS")
	wrongBase := cfg
	wrongBase.BaseDN = "DC=outra,DC=coisa"
	expect(wrongBase, "base", "não foi encontrada")
	tlsOnPlain := cfg
	tlsOnPlain.Port = 389
	expect(tlsOnPlain, "tls", "não fala TLS")

	// StartTLS na 389
	st := cfg
	st.Security, st.Port = SecStartTLS, 389
	if _, err := Test(ctx, st); err != nil {
		t.Fatalf("StartTLS: %v", err)
	}

	// navegação
	c, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	root, _, err := c.Children("")
	if err != nil {
		t.Fatal(err)
	}
	var empresa string
	for _, e := range root {
		if e.Name == "Empresa" && e.Kind == KindOU {
			empresa = e.DN
		}
	}
	if empresa == "" || root[0].Kind != KindOU {
		t.Fatalf("raiz: a OU Empresa e as OUs primeiro: %+v", root)
	}
	ous, _, _ := c.Children(empresa)
	if len(ous) != 3 {
		t.Fatalf("OUs da Empresa: %+v", ous)
	}
	grupos, _, _ := c.Children("OU=Grupos," + empresa)
	names := map[string]Entry{}
	for _, g := range grupos {
		names[g.Name] = g
	}
	if names["TI"].Kind != KindGroup || names["Backup Operadores"].Detail != "Operam os backups" {
		t.Fatalf("grupos: %+v", grupos)
	}
	fin, _, _ := c.Children("OU=Financeiro," + empresa)
	for _, u := range fin {
		if u.Detail == "carla.dias" && !u.Disabled {
			t.Fatalf("carla está desativada: %+v", u)
		}
	}
	// busca e GUID (ida e volta)
	found, err := c.Search("ana")
	if err != nil || len(found) != 1 || found[0].Kind != KindUser || found[0].Detail != "ana.souza" {
		t.Fatalf("busca: %+v %v", found, err)
	}
	back, err := c.ByGUID(found[0].GUID)
	if err != nil || back.DN != found[0].DN {
		t.Fatalf("por GUID: %+v %v", back, err)
	}
	if _, err := c.Search("a"); err == nil {
		t.Fatal("busca com 1 letra")
	}
	if r, _ := c.Search("*)(objectClass=*"); len(r) != 0 {
		t.Fatalf("filtro escapado: %+v", r)
	}

	// login: grupos diretos e aninhados
	id, err := Authenticate(ctx, cfg, "EMPRESA\\ana.souza", pass)
	if err != nil {
		t.Fatal(err)
	}
	has := map[string]bool{}
	for _, g := range id.GroupGUIDs {
		has[g] = true
	}
	if !has[names["TI"].GUID] || !has[names["Backup Operadores"].GUID] || has[names["Backup Leitura"].GUID] {
		t.Fatalf("grupos da ana (TI e, aninhado, Backup Operadores): %+v", id)
	}
	if id.Login != "ana.souza" || id.FirstName != "Ana" || id.LastName != "Souza" || id.GUID != found[0].GUID {
		t.Fatalf("identidade: %+v", id)
	}
	if _, err := Authenticate(ctx, cfg, "ana.souza@empresa.local", pass); err != nil {
		t.Fatalf("login com UPN: %v", err)
	}
	// perfil pela conta de consulta (login federado sem nome ou e-mail)
	if pf, err := Profile(ctx, cfg, "ana.souza@empresa.local"); err != nil || pf.Login != "ana.souza" || pf.DisplayName == "" {
		t.Fatalf("perfil: %+v %v", pf, err)
	}
	if _, err := Profile(ctx, cfg, "ninguem"); !errors.Is(err, ErrNoUser) {
		t.Fatalf("perfil de quem não existe: %v", err)
	}
	if _, err := Authenticate(ctx, cfg, "ana.souza", "errada"); err == nil || !strings.Contains(err.Error(), "usuário ou senha incorretos") {
		t.Fatalf("senha errada: %v", err)
	}
	if _, err := Authenticate(ctx, cfg, "ana.souza", ""); !errors.Is(err, ErrNoUser) {
		t.Fatalf("senha vazia nunca vira login anônimo: %v", err)
	}
	if _, err := Authenticate(ctx, cfg, "carla.dias", pass); err == nil || !strings.Contains(err.Error(), "desativada") {
		t.Fatalf("conta desativada: %v", err)
	}
	if _, err := Authenticate(ctx, cfg, "davi.rocha", pass); err == nil {
		t.Fatal("troca de senha obrigatória deveria impedir o login")
	} else {
		t.Logf("davi (troca obrigatória): %v", err)
	}
	if _, err := Authenticate(ctx, cfg, "ninguem", pass); !errors.Is(err, ErrNoUser) {
		t.Fatalf("usuário inexistente: %v", err)
	}
	if _, err := Authenticate(ctx, cfg, "*", pass); !errors.Is(err, ErrNoUser) {
		t.Fatalf("curinga no login: %v", err)
	}
	m, err := c.Membership("bruno.lima")
	if err != nil || len(m.GroupGUIDs) == 0 {
		t.Fatalf("grupos sem senha: %+v %v", m, err)
	}
}
