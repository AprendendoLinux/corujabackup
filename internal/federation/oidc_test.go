package federation

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/federation/fedtest"
)

func newIdP(t *testing.T) *fedtest.IdP { return fedtest.New(t) }

func login(t *testing.T, f *fedtest.IdP, authURL string) string {
	_, code, _ := f.Login(t, authURL)
	return code
}

func provider(f *fedtest.IdP) Provider {
	p, _ := Normalize(Provider{Name: "Teste", Kind: KindKeycloak, Issuer: f.Issuer() + "/", ClientID: "coruja", ClientSecret: "segredo", Scopes: []string{"profile email"}, GroupsClaim: "groups"})
	return p
}

func flow() Flow { return Flow{State: "st", Nonce: "nn", Verifier: strings.Repeat("v", 50)} }

func run(t *testing.T, f *fedtest.IdP, c *Client, p Provider) (*Identity, error) {
	t.Helper()
	ctx := context.Background()
	e, err := c.Discover(ctx, p.Issuer)
	if err != nil {
		t.Fatal(err)
	}
	fl := flow()
	code := login(t, f, AuthURL(e, p, "https://coruja/auth/oidc/callback", fl))
	return c.Exchange(ctx, p, "https://coruja/auth/oidc/callback", code, fl)
}

func TestLoginCompleto(t *testing.T) {
	f := newIdP(t)
	c := NewClient()
	p := provider(f)
	if p.Scopes[0] != "openid" || len(p.Scopes) != 3 || p.UsernameClaim != "preferred_username" || p.Issuer != f.Issuer() {
		t.Fatalf("normalização: %+v", p)
	}
	f.Claims = map[string]any{"groups": []any{"/TI", "/Backup"}, "email": "Maria@Empresa.com", "email_verified": true}
	id, err := run(t, f, c, p)
	if err != nil {
		t.Fatal(err)
	}
	if id.Subject != "u-123" || id.Username != "maria" || id.Email != "maria@empresa.com" || !id.EmailVerified || len(id.Groups) != 2 || id.FirstName != "Maria" {
		t.Fatalf("identidade: %+v", id)
	}
	// grupos ausentes no token: vêm do userinfo (mesmo sub)
	f.Claims = nil
	f.UserInfo = map[string]any{"sub": "u-123", "groups": []any{"/Ops"}, "email": "m@empresa.com"}
	if id, err = run(t, f, c, p); err != nil || len(id.Groups) != 1 || id.Groups[0] != "/Ops" {
		t.Fatalf("userinfo: %+v %v", id, err)
	}
	// userinfo de outro sub é ignorado
	f.UserInfo = map[string]any{"sub": "outro", "groups": []any{"/Admins"}}
	if id, err = run(t, f, c, p); err != nil || len(id.Groups) != 0 {
		t.Fatalf("userinfo de outro sub: %+v %v", id, err)
	}
	// AD FS manda um grupo só como texto
	f.Claims = map[string]any{"group": "Domain Admins"}
	pa := p
	pa.Kind, pa.GroupsClaim = KindADFS, "group"
	if id, err = run(t, f, c, pa); err != nil || len(id.Groups) != 1 || id.Groups[0] != "Domain Admins" || !id.EmailVerified {
		t.Fatalf("AD FS: %+v %v", id, err)
	}
	// PS256 e ES256 também valem
	for _, alg := range []string{"PS256", "ES256"} {
		f.Alg, f.Claims = alg, nil
		if _, err := run(t, f, c, p); err != nil {
			t.Fatalf("%s: %v", alg, err)
		}
	}
}

func TestTokenRecusado(t *testing.T) {
	f := newIdP(t)
	c := NewClient()
	p := provider(f)
	cases := []struct {
		name   string
		alg    string
		claims map[string]any
		want   string
	}{
		{"alg none", "none", nil, "algoritmo"},
		{"HMAC com chave publicada", "HS256", nil, "algoritmo"},
		{"outro público", "RS256", map[string]any{"aud": "outro-cliente"}, "outro cliente"},
		{"vários públicos com azp de outro", "RS256", map[string]any{"aud": []any{"coruja", "x"}, "azp": "x"}, "azp"},
		{"outro emissor", "RS256", map[string]any{"iss": "https://mal.example"}, "outro emissor"},
		{"expirado", "RS256", map[string]any{"exp": time.Now().Add(-10 * time.Minute).Unix()}, "expirou"},
		{"futuro", "RS256", map[string]any{"iat": time.Now().Add(time.Hour).Unix()}, "futuro"},
		{"nonce trocado", "RS256", map[string]any{"nonce": "outro"}, "nonce"},
	}
	for _, tc := range cases {
		f.Alg, f.Claims = tc.alg, tc.claims
		_, err := run(t, f, c, p)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: esperado erro com %q, veio %v", tc.name, tc.want, err)
		}
	}
	// assinatura de outra chave com o mesmo kid
	f.Alg, f.Claims = "RS256", nil
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	good := f.RSA
	f.RSA = other // assina com outra, mas o JWKS no cache ainda é a antiga
	_, err := run(t, f, c, p)
	f.RSA = good
	if err == nil || !strings.Contains(err.Error(), "assinatura") {
		t.Fatalf("assinatura forjada: %v", err)
	}
	// segredo errado
	p2 := p
	p2.ClientSecret = "errado"
	if _, err := run(t, f, c, p2); err == nil || !strings.Contains(err.Error(), "segredo") {
		t.Fatalf("segredo errado: %v", err)
	}
	// código usado duas vezes / PKCE trocado
	ctx := context.Background()
	e, _ := c.Discover(ctx, p.Issuer)
	fl := flow()
	code := login(t, f, AuthURL(e, p, "https://coruja/cb", fl))
	fl2 := fl
	fl2.Verifier = strings.Repeat("x", 50)
	if _, err := c.Exchange(ctx, p, "https://coruja/cb", code, fl2); err == nil || !strings.Contains(err.Error(), "expirou ou já foi usado") {
		t.Fatalf("PKCE trocado: %v", err)
	}
}

func TestRotacaoDeChave(t *testing.T) {
	f := newIdP(t)
	c := NewClient()
	p := provider(f)
	if _, err := run(t, f, c, p); err != nil {
		t.Fatal(err)
	}
	// o provedor troca a chave (kid novo): o Coruja relê as chaves e aceita
	f.Mu.Lock()
	f.RSA, _ = rsa.GenerateKey(rand.Reader, 2048)
	f.Kid = "k2"
	f.Mu.Unlock()
	if _, err := run(t, f, c, p); err != nil {
		t.Fatalf("depois da rotação: %v", err)
	}
}

func TestTesteDeConexao(t *testing.T) {
	f := newIdP(t)
	c := NewClient()
	p := provider(f)
	steps, ok := c.Test(context.Background(), p, "https://coruja/cb")
	if !ok || len(steps) != 3 || !strings.Contains(steps[2].Detail, "aceitas") {
		t.Fatalf("teste ok: %+v", steps)
	}
	p.ClientSecret = "errado"
	steps, ok = c.Test(context.Background(), p, "https://coruja/cb")
	if ok || !strings.Contains(steps[len(steps)-1].Detail, "segredo") {
		t.Fatalf("segredo errado: %+v", steps)
	}
	// só client_secret_basic: o Coruja tenta o outro jeito sozinho
	p.ClientSecret, f.Basic = "segredo", true
	if steps, ok = c.Test(context.Background(), p, "https://coruja/cb"); !ok {
		t.Fatalf("basic: %+v", steps)
	}
	f.Basic = false
	p.Issuer = f.Srv.URL + "/realms/nao-existe"
	steps, ok = c.Test(context.Background(), p, "https://coruja/cb")
	if ok || !strings.Contains(steps[0].Detail, "HTTP 404") {
		t.Fatalf("emissor errado: %+v", steps)
	}
	p.Issuer = "http://127.0.0.1:1"
	if steps, ok = c.Test(context.Background(), p, "https://coruja/cb"); ok || !strings.Contains(steps[0].Detail, "recusou") {
		t.Fatalf("porta fechada: %+v", steps)
	}
}

func TestNormalize(t *testing.T) {
	bad := []Provider{
		{Name: "", Kind: KindGeneric, Issuer: "https://x.com", ClientID: "a"},
		{Name: "x", Kind: "saml", Issuer: "https://x.com", ClientID: "a"},
		{Name: "x", Kind: KindGeneric, Issuer: "x.com", ClientID: "a"},
		{Name: "x", Kind: KindGeneric, Issuer: "https://x.com", ClientID: ""},
		{Name: "x", Kind: KindGoogle, Issuer: "https://accounts.google.com", ClientID: "a", Domains: []string{"semponto"}},
	}
	for i, p := range bad {
		if _, err := Normalize(p); err == nil {
			t.Errorf("caso %d deveria falhar", i)
		}
	}
	p, err := Normalize(Provider{Name: "G", Kind: KindGoogle, Issuer: "https://accounts.google.com", ClientID: "a", Domains: []string{"@Empresa.com.br, outra.com", "empresa.com.br"}})
	if err != nil || len(p.Domains) != 2 || p.Domains[0] != "empresa.com.br" {
		t.Fatalf("%+v %v", p, err)
	}
	e := &Endpoints{Authorization: "https://accounts.google.com/o/oauth2/v2/auth"}
	p.Domains = p.Domains[:1]
	if u := AuthURL(e, p, "https://c/cb", flow()); !strings.Contains(u, "hd=empresa.com.br") || !strings.Contains(u, "prompt=select_account") {
		t.Fatalf("google: %s", u)
	}
}

func TestModoSenha(t *testing.T) {
	base := Provider{Name: "x", Issuer: "https://adfs.empresa.com/adfs", ClientID: "c"}
	for _, tc := range []struct {
		kind, login, want string
		pw                bool
	}{{KindADFS, "", LoginPassword, true}, {KindKeycloak, "redirect", LoginRedirect, false}, {KindGoogle, "password", LoginRedirect, false}} {
		p := base
		p.Kind, p.Login = tc.kind, tc.login
		n, err := Normalize(p)
		if err != nil || n.Login != tc.want || n.PasswordMode() != tc.pw {
			t.Errorf("%s/%s: %v %q %v", tc.kind, tc.login, err, n.Login, n.PasswordMode())
		}
	}
	p := base
	p.Kind, p.LoginDomain = KindADFS, " @Empresa.COM "
	n, _ := Normalize(p)
	if n.LoginDomain != "empresa.com" || LoginName(n, "maria") != "maria@empresa.com" || LoginName(n, `EMP\maria`) != `EMP\maria` || LoginName(n, "a@b.c") != "a@b.c" {
		t.Fatalf("domínio do login: %q", n.LoginDomain)
	}
	p.LoginDomain = "sem-ponto"
	if _, err := Normalize(p); err == nil {
		t.Fatal("domínio inválido deveria falhar")
	}
	p.LoginDomain, p.Login = "", "outro"
	if _, err := Normalize(p); err == nil {
		t.Fatal("modo inválido deveria falhar")
	}
	cases := map[string]error{"Invalid user credentials": ErrBadCredentials, "AADSTS50126: Error validating credentials": ErrBadCredentials, "AADSTS50076: MFA": ErrMFARequired}
	for d, want := range cases {
		if err := passwordErr(&tokenResp{Error: "invalid_grant", Desc: d}); err != want {
			t.Errorf("%s: %v", d, err)
		}
	}
	var e *Error
	if err := passwordErr(&tokenResp{Error: "unauthorized_client"}); !errors.As(err, &e) || e.Step != "config" {
		t.Errorf("sem password grant: %v", err)
	}
	if err := passwordErr(&tokenResp{Error: "unauthorized_client", Desc: "Invalid client or Invalid client credentials"}); !errors.As(err, &e) || !strings.Contains(e.Msg, "segredo") {
		t.Errorf("segredo errado (Keycloak): %v", err)
	}
	if err := passwordErr(&tokenResp{Error: "invalid_grant", Desc: "AADSTS50053: account is locked"}); !errors.As(err, &e) || e.Step != "senha" {
		t.Errorf("bloqueada: %v", err)
	}
}
