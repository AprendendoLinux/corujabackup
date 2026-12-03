package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"github.com/AprendendoLinux/corujabackup/internal/auth"
	"github.com/AprendendoLinux/corujabackup/internal/federation/fedtest"
)

// browser é um navegador que não segue redirecionamentos (o teste faz o papel do provedor no meio do caminho).
func (e *env) browser() *client {
	jar, _ := cookiejar.New(nil)
	return &client{e: e, c: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// get faz um GET de navegador e devolve o Location do redirecionamento.
func (c *client) get(t *testing.T, u string) (int, string) {
	t.Helper()
	if strings.HasPrefix(u, "/") {
		u = c.e.srv.URL + u
	}
	resp, err := c.c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Location")
}

// fedLogin faz o login inteiro: botão → provedor → retorno. Devolve o Location final.
func fedLoginVia(t *testing.T, b *client, idp *fedtest.IdP, id float64, test bool) string {
	t.Helper()
	path := "/auth/oidc/" + jsonNum(id) + "/start"
	if test {
		path += "?test=1"
	}
	code, loc := b.get(t, path)
	if code != 302 {
		t.Fatalf("start: %d %s", code, loc)
	}
	if !strings.HasPrefix(loc, idp.Issuer()+"/auth?") {
		return loc // erro antes de ir ao provedor
	}
	cb, _, _ := idp.Login(t, loc)
	code, loc = b.get(t, cb)
	if code != 302 {
		t.Fatalf("callback: %d", code)
	}
	return loc
}

func jsonNum(f float64) string { b, _ := json.Marshal(int64(f)); return string(b) }

func ssoErr(loc string) string {
	u, _ := url.Parse(loc)
	return u.Query().Get("sso_erro")
}

func TestLoginFederado(t *testing.T) {
	e := newEnv(t)
	idp := fedtest.New(t)
	adm := setupAdmin(e)
	ctx := context.Background()
	prov := map[string]any{"name": "Keycloak da empresa", "kind": "keycloak", "enabled": true, "issuer": idp.Issuer(), "client_id": "coruja",
		"client_secret": "segredo", "scopes": "profile email", "groups_claim": "groups", "login": "redirect"}

	// sem o endereço público, não liga (o endereço de retorno sai dele)
	if code, m := adm.do("POST", "/api/fed/providers", prov); code != 409 || !strings.Contains(m["error"].(string), "Sistema") {
		t.Fatalf("sem endereço público: %d %v", code, m)
	}
	if err := e.api.Store.SetSetting(ctx, keyBaseURL, e.srv.URL); err != nil {
		t.Fatal(err)
	}
	// validação
	bad := map[string]any{"name": "x", "kind": "keycloak", "issuer": "nao-e-url", "client_id": "a"}
	if code, _ := adm.do("POST", "/api/fed/providers", bad); code != 400 {
		t.Fatalf("emissor inválido: %d", code)
	}
	id := adm.mustOK("POST", "/api/fed/providers", prov)["provider"].(map[string]any)["id"].(float64)
	pid := jsonNum(id)

	// o segredo não volta para a tela (nem no banco aberto)
	g := adm.mustOK("GET", "/api/fed", nil)
	raw, _ := json.Marshal(g)
	if strings.Contains(string(raw), "segredo") || g["callback"] != e.srv.URL+"/auth/oidc/callback" {
		t.Fatalf("visão: %s", raw)
	}
	var cfgRaw string
	e.api.DB.QueryRow("SELECT config FROM fed_providers").Scan(&cfgRaw)
	if strings.Contains(cfgRaw, "segredo") || !strings.HasPrefix(cfgRaw, "v1:") {
		t.Fatalf("configuração gravada aberta: %s", cfgRaw)
	}
	p0 := g["providers"].([]any)[0].(map[string]any)
	if p0["has_secret"] != true || p0["scopes"] != "openid profile email" {
		t.Fatalf("provedor: %v", p0)
	}

	// teste de conexão: com o segredo gravado (campo vazio) e com um segredo errado
	if m := adm.mustOK("POST", "/api/fed/test", map[string]any{"id": id, "name": "x", "kind": "keycloak", "issuer": idp.Issuer(), "client_id": "coruja"}); m["ok"] != true {
		t.Fatalf("teste: %v", m)
	}
	if m := adm.mustOK("POST", "/api/fed/test", map[string]any{"id": id, "name": "x", "kind": "keycloak", "issuer": idp.Issuer(), "client_id": "coruja", "client_secret": "errado"}); m["ok"] != false {
		t.Fatalf("teste com segredo errado: %v", m)
	}

	// botão na tela de login (público)
	if l := e.client().mustOK("GET", "/api/login/providers", nil)["providers"].([]any); len(l) != 1 || l[0].(map[string]any)["name"] != "Keycloak da empresa" {
		t.Fatalf("botões: %v", l)
	}

	// sem permissão: não entra
	idp.Claims = map[string]any{"groups": []any{"/TI"}, "email": "maria@empresa.com", "email_verified": true}
	if loc := fedLoginVia(t, e.browser(), idp, id, false); !strings.Contains(ssoErr(loc), "não tem acesso") {
		t.Fatalf("sem permissão: %s", loc)
	}
	// grupo → operador
	adm.mustOK("POST", "/api/fed/providers/"+pid+"/mappings", map[string]any{"kind": "group", "value": "/ti", "role": "operator"})
	b := e.browser()
	if loc := fedLoginVia(t, b, idp, id, false); loc != "/" {
		t.Fatalf("login: %s (%s)", loc, ssoErr(loc))
	}
	me := b.mustOK("GET", "/api/me", nil)["user"].(map[string]any)
	if me["username"] != "maria" || me["role"] != "operator" || me["source"] != "oidc" || me["email"] != "maria@empresa.com" || me["last_name"] != "Silva" {
		t.Fatalf("usuário: %v", me)
	}
	// o maior perfil vale; mudar as permissões derruba a sessão de quem entrou pelo provedor
	adm.mustOK("POST", "/api/fed/providers/"+pid+"/mappings", map[string]any{"kind": "user", "value": "Maria@Empresa.com", "role": "admin"})
	if code, _ := b.do("GET", "/api/me", nil); code != 401 {
		t.Fatalf("sessão deveria cair ao mudar permissões: %d", code)
	}
	b = e.browser()
	fedLoginVia(t, b, idp, id, false)
	if me := b.mustOK("GET", "/api/me", nil)["user"].(map[string]any); me["role"] != "admin" {
		t.Fatalf("maior perfil: %v", me)
	}
	// a administradora que entrou pelo provedor mexe nas permissões dele sem perder a própria sessão
	b.mustOK("POST", "/api/fed/providers/"+pid+"/mappings", map[string]any{"kind": "domain", "value": "empresa.com", "role": "viewer"})
	if code, _ := b.do("GET", "/api/me", nil); code != 200 {
		t.Fatalf("sessão de quem mudou a permissão: %d", code)
	}
	// e-mail não confirmado: a permissão por e-mail não vale (só a do grupo)
	idp.Claims["email_verified"] = false
	b = e.browser()
	fedLoginVia(t, b, idp, id, false)
	if me := b.mustOK("GET", "/api/me", nil)["user"].(map[string]any); me["role"] != "operator" || me["email"] != "" {
		t.Fatalf("e-mail não confirmado: %v", me)
	}
	idp.Claims["email_verified"] = true

	// o usuário federado não entra com senha local, nem troca senha ou nome no Coruja
	if code, _ := e.client().do("POST", "/api/login", map[string]string{"username": "maria", "password": ""}); code != 401 {
		t.Fatalf("login com senha de usuário federado: %d", code)
	}
	if code, m := b.do("POST", "/api/me/password", map[string]string{"current": "", "new": "outra-senha-forte-123"}); code != 409 {
		t.Fatalf("troca de senha: %d %v", code, m)
	}
	if code, _ := b.do("PATCH", "/api/me", map[string]string{"first_name": "Outra"}); code != 409 {
		t.Fatalf("troca de nome: %d", code)
	}

	// retorno repetido, de outro navegador e com erro do provedor
	b = e.browser()
	_, loc := b.get(t, "/auth/oidc/"+pid+"/start")
	cb, _, _ := idp.Login(t, loc)
	other := e.browser()
	if _, loc2 := other.get(t, cb); !strings.Contains(ssoErr(loc2), "expirou") {
		t.Fatalf("retorno em outro navegador: %s", loc2)
	}
	if _, loc2 := b.get(t, cb); !strings.Contains(ssoErr(loc2), "expirou") { // o state já foi consumido
		t.Fatalf("retorno repetido: %s", loc2)
	}
	b = e.browser()
	_, loc = b.get(t, "/auth/oidc/"+pid+"/start")
	st, _ := url.Parse(loc)
	if _, loc2 := b.get(t, "/auth/oidc/callback?error=access_denied&state="+st.Query().Get("state")); !strings.Contains(ssoErr(loc2), "cancelado") {
		t.Fatalf("cancelado no provedor: %s", loc2)
	}

	// domínios permitidos
	prov["domains"] = []string{"empresa.com"}
	prov["client_secret"] = ""
	adm.mustOK("PUT", "/api/fed/providers/"+pid, prov)
	idp.Claims["email"] = "maria@outra.com"
	if loc := fedLoginVia(t, e.browser(), idp, id, false); !strings.Contains(ssoErr(loc), "domínio") {
		t.Fatalf("domínio fora: %s", loc)
	}
	idp.Claims["email"] = "maria@empresa.com"
	if loc := fedLoginVia(t, e.browser(), idp, id, false); loc != "/" {
		t.Fatalf("domínio liberado (segredo mantido): %s %s", loc, ssoErr(loc))
	}

	// conflito com usuário local de mesmo login
	adm.mustOK("POST", "/api/users", map[string]string{"username": "joao", "password": pw, "role": "viewer"})
	idp.Claims = map[string]any{"sub": "u-joao", "preferred_username": "joao", "groups": []any{"/TI"}}
	prov["domains"] = []string{}
	adm.mustOK("PUT", "/api/fed/providers/"+pid, prov)
	if loc := fedLoginVia(t, e.browser(), idp, id, false); !strings.Contains(ssoErr(loc), "já existe outro usuário") {
		t.Fatalf("conflito: %s", loc)
	}

	// testar login (só administrador): mostra os grupos e o perfil que a pessoa receberia, sem abrir sessão
	if code, _ := e.browser().get(t, "/auth/oidc/"+pid+"/start?test=1"); code != 403 {
		t.Fatalf("teste sem ser administrador: %d", code)
	}
	idp.Claims = map[string]any{"groups": []any{"/TI", "/Financeiro"}, "email": "maria@empresa.com", "email_verified": true}
	adm.c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	loc = fedLoginVia(t, adm, idp, id, true)
	if !strings.HasPrefix(loc, "/#/usuarios?aba=oidc&teste=") {
		t.Fatalf("teste de login: %s", loc)
	}
	tok := strings.TrimPrefix(loc, "/#/usuarios?aba=oidc&teste=")
	res := adm.mustOK("GET", "/api/fed/test-result/"+tok, nil)
	if res["role"] != "admin" || len(res["groups"].([]any)) != 2 || res["username"] != "maria" || res["claims"].(map[string]any)["nonce"] != nil {
		t.Fatalf("resultado do teste: %v", res)
	}
	if code, _ := adm.do("GET", "/api/fed/test-result/"+tok, nil); code != 404 {
		t.Fatalf("resultado é de uso único: %d", code)
	}
	adm.c.CheckRedirect = nil

	// 2FA do Coruja continua valendo para o usuário federado
	u, _ := e.api.Store.UserByFedSubject(ctx, int64(id), "u-123")
	secret, _ := auth.NewTOTPSecret()
	_ = e.api.Store.SetTOTP(ctx, u.ID, secret, true, "")
	b = e.browser()
	loc = fedLoginVia(t, b, idp, id, false)
	if !strings.HasPrefix(loc, "/?") || !strings.Contains(loc, "sso=2fa") || !strings.Contains(loc, "metodo=totp") {
		t.Fatalf("2FA: %s", loc)
	}
	if code, _ := b.do("GET", "/api/me", nil); code != 401 {
		t.Fatalf("sessão pendente: %d", code)
	}
	c2, _ := auth.TOTPCode(secret, e.now)
	b.mustOK("POST", "/api/login/2fa", map[string]string{"code": c2})
	if me := b.mustOK("GET", "/api/me", nil)["user"].(map[string]any); me["username"] != "maria" {
		t.Fatalf("depois do 2FA: %v", me)
	}
	// desativar o 2FA não pede senha (não há senha no Coruja), só o código
	e.now = e.now.Add(2 * 60e9)
	c3, _ := auth.TOTPCode(secret, e.now)
	b.mustOK("POST", "/api/me/2fa/disable", map[string]string{"code": c3})

	// desligar o provedor: some da tela de login e o botão não funciona
	prov["enabled"] = false
	adm.mustOK("PUT", "/api/fed/providers/"+pid, prov)
	if code, _ := b.do("GET", "/api/me", nil); code != 401 {
		t.Fatalf("desligar o provedor encerra as sessões: %d", code)
	}
	if l := e.client().mustOK("GET", "/api/login/providers", nil)["providers"].([]any); len(l) != 0 {
		t.Fatalf("provedor desligado na tela de login: %v", l)
	}
	if loc := fedLoginVia(t, e.browser(), idp, id, false); !strings.Contains(ssoErr(loc), "não está disponível") {
		t.Fatalf("provedor desligado: %s", loc)
	}

	// apagar o provedor desativa os usuários dele
	adm.mustOK("DELETE", "/api/fed/providers/"+pid, nil)
	if u, _ := e.api.Store.UserByFedSubject(ctx, int64(id), "u-123"); !u.Disabled {
		t.Fatal("usuário do provedor apagado deveria ficar desativado")
	}
	// o administrador local não é afetado por nada disso
	if code, _ := adm.do("GET", "/api/me", nil); code != 200 {
		t.Fatalf("administrador local: %d", code)
	}
}

// Modo senha: a tela de login do Coruja manda usuário e senha ao provedor (sem botão, sem endereço público).
func TestLoginFederadoComSenha(t *testing.T) {
	e := newEnv(t)
	idp := fedtest.New(t)
	idp.Users = map[string]string{"maria@empresa.com": "Senha-da-Maria1"}
	idp.Claims = map[string]any{"groups": []any{"TI"}, "email": "maria@empresa.com", "upn": "maria@empresa.com"}
	adm := setupAdmin(e)
	prov := map[string]any{"name": "Clube", "kind": "adfs", "enabled": true, "issuer": idp.Issuer(), "client_id": "coruja", "client_secret": "segredo",
		"scopes": "profile email", "username_claim": "upn", "groups_claim": "groups", "login_domain": "@Empresa.com"}
	// sem endereço público: liga mesmo assim (não há retorno de navegador)
	p := adm.mustOK("POST", "/api/fed/providers", prov)["provider"].(map[string]any)
	if p["login"] != "password" || p["login_domain"] != "empresa.com" {
		t.Fatalf("provedor: %v", p)
	}
	pid := jsonNum(p["id"].(float64))
	// nenhum botão na tela de login
	if l := e.client().mustOK("GET", "/api/login/providers", nil)["providers"].([]any); len(l) != 0 {
		t.Fatalf("não deveria haver botão: %v", l)
	}
	// testar login (administrador): login completado com o domínio, grupos visíveis
	r := adm.mustOK("POST", "/api/fed/providers/"+pid+"/test-login", map[string]any{"username": "maria", "password": "Senha-da-Maria1"})
	if r["ok"] != true || r["username"] != "maria@empresa.com" || idp.LastLogin != "maria@empresa.com" || len(r["groups"].([]any)) != 1 {
		t.Fatalf("teste de login: %v (%s)", r, idp.LastLogin)
	}
	if r := adm.mustOK("POST", "/api/fed/providers/"+pid+"/test-login", map[string]any{"username": "maria", "password": "errada"}); r["ok"] != false || !strings.Contains(r["error"].(string), "recusou") {
		t.Fatalf("teste com senha errada: %v", r)
	}
	// sem permissão: 403 com o motivo
	if code, m := e.client().do("POST", "/api/login", map[string]any{"username": "maria", "password": "Senha-da-Maria1"}); code != 403 || !strings.Contains(m["error"].(string), "não tem acesso") {
		t.Fatalf("sem permissão: %d %v", code, m)
	}
	adm.mustOK("POST", "/api/fed/providers/"+pid+"/mappings", map[string]any{"kind": "group", "value": "ti", "role": "operator"})
	// senha errada: a mensagem de sempre
	if code, m := e.client().do("POST", "/api/login", map[string]any{"username": "maria", "password": "errada"}); code != 401 || m["error"] != loginFailMsg {
		t.Fatalf("senha errada: %d %v", code, m)
	}
	// login pela tela: entra com o perfil das permissões
	c := e.client()
	if m := c.mustOK("POST", "/api/login", map[string]any{"username": "maria", "password": "Senha-da-Maria1"}); m["needs_2fa"] != false {
		t.Fatalf("login: %v", m)
	}
	me := c.mustOK("GET", "/api/me", nil)["user"].(map[string]any)
	if me["username"] != "maria@empresa.com" || me["role"] != "operator" || me["source"] != "oidc" {
		t.Fatalf("usuário: %v", me)
	}
	// da segunda vez, pelo login completo (já é um usuário do provedor)
	c2 := e.client()
	c2.mustOK("POST", "/api/login", map[string]any{"username": "Maria@empresa.com", "password": "Senha-da-Maria1"})
	// a conta exige MFA: explica que precisa do modo botão
	idp.MFA = true
	if code, m := e.client().do("POST", "/api/login", map[string]any{"username": "maria", "password": "Senha-da-Maria1"}); code != 401 || !strings.Contains(m["error"].(string), "duas etapas") {
		t.Fatalf("MFA: %d %v", code, m)
	}
	idp.MFA = false
	// cliente sem o login por senha liberado: erro de configuração (não conta como senha errada)
	idp.NoPassword = true
	if code, m := e.client().do("POST", "/api/login", map[string]any{"username": "maria", "password": "Senha-da-Maria1"}); code != 503 || !strings.Contains(m["error"].(string), "configuração") {
		t.Fatalf("sem password grant: %d %v", code, m)
	}
	idp.NoPassword = false
	// login de outro domínio não vai a este provedor (a senha de uma empresa não vaza para o provedor de outra)
	idp.LastLogin = ""
	if code, _ := e.client().do("POST", "/api/login", map[string]any{"username": "joao@outra.com", "password": "x"}); code != 401 || idp.LastLogin != "" {
		t.Fatalf("outro domínio não deveria ir ao provedor: %d %q", code, idp.LastLogin)
	}
	// usuário local continua entrando pelo hash, sem passar pelo provedor
	idp.LastLogin = ""
	if code, _ := e.client().do("POST", "/api/login", map[string]any{"username": "admin", "password": "errada"}); code != 401 || idp.LastLogin != "" {
		t.Fatalf("usuário local não deveria ir ao provedor: %d %q", code, idp.LastLogin)
	}
	// modo botão: volta o botão e o formulário não consulta mais o provedor
	prov["login"] = "redirect"
	if err := e.api.Store.SetSetting(context.Background(), keyBaseURL, e.srv.URL); err != nil {
		t.Fatal(err)
	}
	adm.mustOK("PUT", "/api/fed/providers/"+pid, prov)
	if l := e.client().mustOK("GET", "/api/login/providers", nil)["providers"].([]any); len(l) != 1 {
		t.Fatalf("botão: %v", l)
	}
	if code, _ := e.client().do("POST", "/api/login", map[string]any{"username": "maria", "password": "Senha-da-Maria1"}); code != 401 {
		t.Fatalf("modo botão não aceita senha pela tela: %d", code)
	}
}
