// Package federation faz o login federado por OpenID Connect (AD FS, Microsoft Entra ID, Google, Keycloak e qualquer
// provedor OIDC): descoberta, fluxo de código de autorização com PKCE, troca do código e conferência do ID token
// (assinatura pelas chaves públicas do provedor, emissor, público, validade e nonce). Só biblioteca padrão.
//
// Dois jeitos de entrar: pela própria tela de login do Coruja (o usuário e a senha digitados vão ao endpoint de token do
// provedor, o "password grant", e o provedor confere) ou pelo site do provedor (botão; permite MFA do provedor e é o
// único jeito com o Google).
package federation

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Tipos de provedor (modelos da interface). O comportamento é o mesmo; muda o que vem preenchido e as dicas.
const (
	KindADFS     = "adfs"
	KindEntra    = "entra"
	KindGoogle   = "google"
	KindKeycloak = "keycloak"
	KindGeneric  = "generic"
)

// Provider é a configuração de um provedor. ClientSecret fica cifrado no banco e nunca volta para a interface.
type Provider struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	Kind          string   `json:"kind"`
	Enabled       bool     `json:"enabled"`
	Issuer        string   `json:"issuer"`
	ClientID      string   `json:"client_id"`
	ClientSecret  string   `json:"client_secret,omitempty"`
	Scopes        []string `json:"scopes"`
	UsernameClaim string   `json:"username_claim"`
	GroupsClaim   string   `json:"groups_claim"`
	// Domains limita quem pode entrar aos e-mails desses domínios (vazio = qualquer um com permissão).
	Domains []string `json:"domains"`
	// Login: "password" = a tela de login do Coruja manda usuário e senha ao provedor; "redirect" = botão que leva ao
	// site do provedor. Vazio (configurações antigas) = "password", menos no Google (só "redirect").
	Login string `json:"login,omitempty"`
	// LoginDomain completa o login digitado sem domínio (henrique → henrique@empresa.com.br), como o AD FS espera.
	LoginDomain string `json:"login_domain,omitempty"`
}

const (
	LoginPassword = "password"
	LoginRedirect = "redirect"
)

// PasswordMode diz se o provedor confere usuário e senha digitados na tela de login do Coruja.
func (p Provider) PasswordMode() bool { return p.Kind != KindGoogle && p.Login != LoginRedirect }

// Endpoints vêm da descoberta (/.well-known/openid-configuration).
type Endpoints struct {
	Issuer        string   `json:"issuer"`
	Authorization string   `json:"authorization_endpoint"`
	Token         string   `json:"token_endpoint"`
	UserInfo      string   `json:"userinfo_endpoint"`
	JWKS          string   `json:"jwks_uri"`
	Algs          []string `json:"id_token_signing_alg_values_supported"`
	Methods       []string `json:"token_endpoint_auth_methods_supported"`
}

// Identity é quem entrou, já extraído das declarações (claims) do provedor.
type Identity struct {
	Subject       string
	Username      string
	Email         string
	EmailVerified bool
	FirstName     string
	LastName      string
	DisplayName   string
	Groups        []string
	// GroupsOverage: o Entra ID não mandou os grupos porque a pessoa está em grupos demais (> 200).
	GroupsOverage bool
	Claims        map[string]any
}

// Error explica em que etapa algo falhou, com uma mensagem para a pessoa.
type Error struct {
	Step string
	Msg  string
}

func (e *Error) Error() string { return e.Step + ": " + e.Msg }

func stepErr(step, format string, a ...any) error {
	return &Error{Step: step, Msg: fmt.Sprintf(format, a...)}
}

// Normalize limpa e confere a configuração. Devolve uma mensagem clara quando falta algo.
func Normalize(p Provider) (Provider, error) {
	p.Name = strings.TrimSpace(p.Name)
	p.Issuer = strings.TrimRight(strings.TrimSpace(p.Issuer), "/")
	p.ClientID = strings.TrimSpace(p.ClientID)
	p.UsernameClaim = strings.TrimSpace(p.UsernameClaim)
	p.GroupsClaim = strings.TrimSpace(p.GroupsClaim)
	switch p.Kind {
	case KindADFS, KindEntra, KindGoogle, KindKeycloak, KindGeneric:
	default:
		return p, errors.New("tipo de provedor inválido")
	}
	if p.Name == "" || len([]rune(p.Name)) > 60 {
		return p, errors.New("informe o nome do botão (até 60 caracteres)")
	}
	u, err := url.Parse(p.Issuer)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.RawQuery != "" || u.Fragment != "" {
		return p, errors.New("o endereço do provedor (emissor) deve ser uma URL, ex.: https://login.empresa.com/realms/empresa")
	}
	if p.ClientID == "" {
		return p, errors.New("informe o ID do cliente (client ID) cadastrado no provedor")
	}
	seen := map[string]bool{}
	var scopes []string
	for _, s := range append([]string{"openid"}, p.Scopes...) {
		for _, f := range strings.Fields(s) {
			if !seen[f] {
				seen[f] = true
				scopes = append(scopes, f)
			}
		}
	}
	p.Scopes = scopes
	if p.UsernameClaim == "" {
		p.UsernameClaim = "preferred_username"
	}
	var doms []string
	for _, d := range p.Domains {
		for _, f := range strings.FieldsFunc(d, func(r rune) bool { return r == ',' || r == ' ' || r == ';' || r == '\n' }) {
			f = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(f), "@"))
			if f != "" && !hasStr(doms, f) {
				if !strings.Contains(f, ".") {
					return p, fmt.Errorf("domínio inválido: %q", f)
				}
				doms = append(doms, f)
			}
		}
	}
	p.Domains = doms
	switch {
	case p.Kind == KindGoogle:
		p.Login = LoginRedirect // o Google não aceita senha fora do site dele
	case p.Login == "" || p.Login == LoginPassword:
		p.Login = LoginPassword
	case p.Login != LoginRedirect:
		return p, errors.New("modo de login inválido")
	}
	p.LoginDomain = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(p.LoginDomain), "@"))
	if p.LoginDomain != "" && (!strings.Contains(p.LoginDomain, ".") || strings.ContainsAny(p.LoginDomain, " @/\\")) {
		return p, fmt.Errorf("domínio do login inválido: %q (ex.: empresa.com.br)", p.LoginDomain)
	}
	return p, nil
}

func hasStr(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

// Client faz as chamadas HTTP aos provedores, com cache da descoberta e das chaves.
type Client struct {
	HTTP *http.Client
	Now  func() time.Time

	mu     sync.Mutex
	disco  map[string]cached[*Endpoints]
	keys   map[string]cached[map[string]jwk]
	forced map[string]time.Time
}

type cached[T any] struct {
	v  T
	at time.Time
}

const cacheTTL = time.Hour

func NewClient() *Client {
	return &Client{HTTP: &http.Client{Timeout: 15 * time.Second}}
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) httpc() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

// netMsg traduz falhas de rede para a pessoa.
func netMsg(err error) string {
	m := err.Error()
	var dns *net.DNSError
	switch {
	case errors.As(err, &dns):
		return "o nome do servidor não foi encontrado no DNS (confira o endereço)"
	case strings.Contains(m, "connection refused"):
		return "o servidor recusou a conexão (endereço ou porta errados, ou serviço parado)"
	case strings.Contains(m, "Client.Timeout") || strings.Contains(m, "deadline") || strings.Contains(m, "i/o timeout"):
		return "o servidor não respondeu a tempo (firewall ou endereço errado)"
	case strings.Contains(m, "x509") || strings.Contains(m, "certificate"):
		return "o certificado HTTPS do servidor não é confiável para o Coruja: " + m
	}
	return m
}

func (c *Client) getJSON(ctx context.Context, step, u string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return stepErr(step, "endereço inválido: %s", u)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpc().Do(req)
	if err != nil {
		return stepErr(step, "%s", netMsg(err))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return stepErr(step, "%s respondeu HTTP %d", u, resp.StatusCode)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return stepErr(step, "a resposta de %s não é JSON válido (o endereço aponta para outra coisa?)", u)
	}
	return nil
}

// Discover lê a configuração do provedor. O emissor publicado vale (no Entra ID com o nome do domínio, por exemplo,
// ele vem com o ID do locatário).
func (c *Client) Discover(ctx context.Context, issuer string) (*Endpoints, error) {
	c.mu.Lock()
	if v, ok := c.disco[issuer]; ok && c.now().Sub(v.at) < cacheTTL {
		c.mu.Unlock()
		return v.v, nil
	}
	c.mu.Unlock()
	var e Endpoints
	if err := c.getJSON(ctx, "descoberta", issuer+"/.well-known/openid-configuration", &e); err != nil {
		return nil, err
	}
	if e.Issuer == "" || e.Authorization == "" || e.Token == "" || e.JWKS == "" {
		return nil, stepErr("descoberta", "a configuração do provedor está incompleta (faltam emissor, autorização, token ou chaves)")
	}
	if strings.Contains(e.Issuer, "{tenantid}") {
		return nil, stepErr("descoberta", "use o ID ou o domínio do seu locatário (tenant) no endereço, não \"common\" nem \"organizations\"")
	}
	for _, u := range []string{e.Authorization, e.Token, e.JWKS} {
		if pu, err := url.Parse(u); err != nil || pu.Host == "" || (pu.Scheme != "https" && pu.Scheme != "http") {
			return nil, stepErr("descoberta", "endereço inválido na configuração do provedor: %q", u)
		}
	}
	c.mu.Lock()
	if c.disco == nil {
		c.disco = map[string]cached[*Endpoints]{}
	}
	c.disco[issuer] = cached[*Endpoints]{&e, c.now()}
	c.mu.Unlock()
	return &e, nil
}

// Forget descarta o cache de um emissor (configuração trocada).
func (c *Client) Forget(issuer string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.disco, issuer)
	for k := range c.keys {
		delete(c.keys, k)
	}
}

// Flow guarda o que precisa voltar na resposta do provedor: estado, nonce e o verificador do PKCE.
type Flow struct {
	State    string
	Nonce    string
	Verifier string
}

// AuthURL monta o endereço de login no provedor (fluxo de código com PKCE S256).
func AuthURL(e *Endpoints, p Provider, redirect string, f Flow) string {
	sum := sha256.Sum256([]byte(f.Verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {p.ClientID},
		"redirect_uri":          {redirect},
		"scope":                 {strings.Join(p.Scopes, " ")},
		"state":                 {f.State},
		"nonce":                 {f.Nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
	if p.Kind == KindGoogle && len(p.Domains) == 1 {
		q.Set("hd", p.Domains[0]) // o Google já mostra só as contas desse domínio
	}
	if p.Kind == KindGoogle || p.Kind == KindEntra {
		q.Set("prompt", "select_account")
	}
	sep := "?"
	if strings.Contains(e.Authorization, "?") {
		sep = "&"
	}
	return e.Authorization + sep + q.Encode()
}

type tokenResp struct {
	IDToken     string `json:"id_token"`
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	Error       string `json:"error"`
	Desc        string `json:"error_description"`
}

// postToken chama o endpoint de token com as credenciais do cliente (client_secret_post e, se recusado,
// client_secret_basic).
func (c *Client) postToken(ctx context.Context, e *Endpoints, p Provider, form url.Values) (*tokenResp, int, error) {
	basicOnly := len(e.Methods) > 0 && !hasStr(e.Methods, "client_secret_post") && hasStr(e.Methods, "client_secret_basic")
	do := func(basic bool) (*tokenResp, int, error) {
		f := url.Values{}
		for k, v := range form {
			f[k] = v
		}
		f.Set("client_id", p.ClientID)
		if p.ClientSecret != "" && !basic {
			f.Set("client_secret", p.ClientSecret)
		}
		req, err := http.NewRequestWithContext(ctx, "POST", e.Token, strings.NewReader(f.Encode()))
		if err != nil {
			return nil, 0, stepErr("token", "endereço de token inválido")
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		if basic && p.ClientSecret != "" {
			req.SetBasicAuth(url.QueryEscape(p.ClientID), url.QueryEscape(p.ClientSecret))
		}
		resp, err := c.httpc().Do(req)
		if err != nil {
			return nil, 0, stepErr("token", "%s", netMsg(err))
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		var t tokenResp
		if json.Unmarshal(body, &t) != nil {
			return nil, resp.StatusCode, stepErr("token", "o provedor respondeu HTTP %d sem JSON", resp.StatusCode)
		}
		return &t, resp.StatusCode, nil
	}
	t, code, err := do(basicOnly)
	if err == nil && !basicOnly && t.Error == "invalid_client" && p.ClientSecret != "" {
		if t2, code2, err2 := do(true); err2 == nil {
			return t2, code2, nil
		}
	}
	return t, code, err
}

func clientErrMsg(t *tokenResp) string {
	d := strings.TrimSpace(t.Desc)
	if i := strings.IndexAny(d, "\r\n"); i > 0 {
		d = d[:i]
	}
	if len(d) > 300 {
		d = d[:300] + "…"
	}
	switch t.Error {
	case "invalid_client", "unauthorized_client":
		return "o provedor recusou o ID do cliente ou o segredo (confira os dois no provedor)" + paren(d)
	case "invalid_grant":
		return "o código de login expirou ou já foi usado; tente entrar de novo" + paren(d)
	}
	return t.Error + paren(d)
}

func paren(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}

// Exchange troca o código pelo ID token, confere tudo e devolve quem entrou.
func (c *Client) Exchange(ctx context.Context, p Provider, redirect, code string, f Flow) (*Identity, error) {
	e, err := c.Discover(ctx, p.Issuer)
	if err != nil {
		return nil, err
	}
	t, status, err := c.postToken(ctx, e, p, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}, "code_verifier": {f.Verifier}})
	if err != nil {
		return nil, err
	}
	if t.Error != "" {
		return nil, stepErr("token", "%s", clientErrMsg(t))
	}
	return c.finish(ctx, e, p, t, status, f.Nonce)
}

// finish confere o ID token devolvido e completa as declarações pelo userinfo.
func (c *Client) finish(ctx context.Context, e *Endpoints, p Provider, t *tokenResp, status int, nonce string) (*Identity, error) {
	if status != 200 || t.IDToken == "" {
		return nil, stepErr("token", "o provedor não devolveu o ID token (HTTP %d; o escopo \"openid\" está liberado para o cliente?)", status)
	}
	claims, err := c.verify(ctx, e, p, t.IDToken, nonce, nonce != "")
	if err != nil {
		return nil, err
	}
	// grupos e e-mail que não vieram no ID token: tenta o userinfo (Keycloak, Google, Entra com poucos grupos)
	_, hasGroups := claims[p.GroupsClaim]
	if e.UserInfo != "" && t.AccessToken != "" && ((p.GroupsClaim != "" && !hasGroups) || claims["email"] == nil) {
		if ui, err := c.userInfo(ctx, e.UserInfo, t.AccessToken); err == nil && ui["sub"] == claims["sub"] {
			for k, v := range ui {
				if _, ok := claims[k]; !ok {
					claims[k] = v
				}
			}
		}
	}
	return identity(p, claims), nil
}

// Erros do login com senha que não são de configuração.
var (
	ErrBadCredentials = errors.New("usuário ou senha inválidos")
	ErrMFARequired    = errors.New("a conta exige a verificação em duas etapas do provedor")
)

// LoginName completa o login digitado com o domínio configurado (AD FS e Entra ID esperam o UPN).
func LoginName(p Provider, login string) string {
	login = strings.TrimSpace(login)
	if p.LoginDomain != "" && login != "" && !strings.ContainsAny(login, "@\\") {
		return login + "@" + p.LoginDomain
	}
	return login
}

// PasswordLogin confere usuário e senha no provedor (grant_type=password) e devolve quem entrou, pelo ID token.
// ErrBadCredentials: o provedor recusou a senha (ou não conhece o usuário). ErrMFARequired: a conta precisa do MFA do
// provedor (só pelo botão). *Error: configuração ou provedor fora do ar.
func (c *Client) PasswordLogin(ctx context.Context, p Provider, login, password string) (*Identity, error) {
	if login == "" || password == "" {
		return nil, ErrBadCredentials
	}
	e, err := c.Discover(ctx, p.Issuer)
	if err != nil {
		return nil, err
	}
	t, status, err := c.postToken(ctx, e, p, url.Values{"grant_type": {"password"}, "username": {LoginName(p, login)}, "password": {password},
		"scope": {strings.Join(p.Scopes, " ")}})
	if err != nil {
		return nil, err
	}
	if t.Error != "" {
		return nil, passwordErr(t)
	}
	return c.finish(ctx, e, p, t, status, "")
}

// passwordErr separa senha errada / MFA / provedor sem o login por senha liberado.
func passwordErr(t *tokenResp) error {
	d := t.Desc
	switch t.Error {
	case "invalid_grant":
		// Entra ID: AADSTS50076/50079 (MFA), 50158 (acesso condicional), 50072 (cadastrar MFA)
		for _, code := range []string{"AADSTS50076", "AADSTS50079", "AADSTS50158", "AADSTS50072", "AADSTS50074"} {
			if strings.Contains(d, code) {
				return ErrMFARequired
			}
		}
		for _, code := range []string{"AADSTS50055", "AADSTS50173"} { // senha vencida
			if strings.Contains(d, code) {
				return stepErr("senha", "a senha da conta expirou; troque-a no portal da empresa e tente de novo")
			}
		}
		if strings.Contains(d, "AADSTS50053") || strings.Contains(strings.ToLower(d), "locked") {
			return stepErr("senha", "a conta está bloqueada no provedor (tentativas demais); aguarde ou fale com o suporte")
		}
		if strings.Contains(d, "AADSTS50057") || strings.Contains(strings.ToLower(d), "disabled") {
			return stepErr("senha", "a conta está desativada no provedor")
		}
		if strings.Contains(d, "AADSTS7000218") || strings.Contains(d, "AADSTS700016") {
			return stepErr("config", "%s", clientErrMsg(t))
		}
		if strings.Contains(strings.ToLower(d), "account is not fully set up") || strings.Contains(strings.ToLower(d), "required action") {
			return stepErr("senha", "a conta tem uma pendência no provedor (trocar a senha, confirmar o e-mail…); entre uma vez no portal da empresa")
		}
		return ErrBadCredentials
	case "unauthorized_client", "unsupported_grant_type", "invalid_scope":
		if l := strings.ToLower(d); strings.Contains(l, "invalid client") || strings.Contains(l, "client credentials") { // Keycloak: segredo errado
			return stepErr("config", "%s", clientErrMsg(&tokenResp{Error: "invalid_client", Desc: d}))
		}
		return stepErr("config", "o provedor não liberou o login com senha para este cliente (%s); veja a ajuda da tela de configuração%s", t.Error, paren(clip1(d)))
	case "invalid_client":
		return stepErr("config", "%s", clientErrMsg(t))
	case "interaction_required":
		return ErrMFARequired
	}
	return stepErr("config", "%s", t.Error+paren(clip1(d)))
}

func clip1(d string) string {
	d = strings.TrimSpace(d)
	if i := strings.IndexAny(d, "\r\n"); i > 0 {
		d = d[:i]
	}
	if len(d) > 300 {
		d = d[:300] + "…"
	}
	return d
}

func (c *Client) userInfo(ctx context.Context, u, access string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpc().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("userinfo HTTP %d", resp.StatusCode)
	}
	var m map[string]any
	ct := resp.Header.Get("Content-Type")
	if strings.Contains(ct, "jwt") { // userinfo assinado: não usado (só JSON)
		return nil, errors.New("userinfo em JWT não suportado")
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&m)
	return m, err
}

// identity extrai o usuário das declarações.
func identity(p Provider, claims map[string]any) *Identity {
	id := &Identity{Claims: claims}
	id.Subject = str(claims["sub"])
	// o e-mail de verdade vem da declaração "email"; o UPN só serve quando é de um domínio que recebe e-mail (no AD é
	// comum o UPN ser de um domínio interno, como empresa.intra ou empresa.local)
	id.Email = strings.ToLower(firstStr(claims, "email", "emailaddress", "mail"))
	if !strings.Contains(id.Email, "@") {
		id.Email = ""
	}
	if id.Email == "" {
		if u := strings.ToLower(firstStr(claims, "upn", "unique_name")); strings.Contains(u, "@") && !InternalDomain(u) {
			id.Email = u
		}
	}
	switch v := claims["email_verified"].(type) {
	case bool:
		id.EmailVerified = v
	case string:
		id.EmailVerified = strings.EqualFold(v, "true")
	default:
		// sem a declaração: AD FS e Entra ID só mandam e-mails do próprio diretório; o Google sempre manda
		id.EmailVerified = p.Kind != KindGoogle && p.Kind != KindGeneric && p.Kind != KindKeycloak
	}
	id.Username = strings.TrimSpace(firstStr(claims, p.UsernameClaim, "preferred_username", "upn", "email", "unique_name", "sub"))
	if p.UsernameClaim == "email" || p.Kind == KindGoogle {
		id.Username = strings.ToLower(id.Username)
	}
	id.FirstName = firstStr(claims, "given_name", "givenname")
	id.LastName = firstStr(claims, "family_name", "surname")
	id.DisplayName = firstStr(claims, "name", "display_name", "displayname", "commonname")
	// AD FS: a regra "Display-Name → Name" chega como unique_name; só vale como nome se não for um login
	if un := firstStr(claims, "unique_name"); id.DisplayName == "" && strings.Contains(un, " ") && !strings.ContainsAny(un, "@\\") {
		id.DisplayName = un
	}
	if p.GroupsClaim != "" {
		id.Groups = strs(claims[p.GroupsClaim])
	}
	if names, ok := claims["_claim_names"].(map[string]any); ok && names["groups"] != nil && len(id.Groups) == 0 {
		id.GroupsOverage = true
	}
	return id
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return fmt.Sprintf("%.0f", x)
	}
	return ""
}

func firstStr(claims map[string]any, keys ...string) string {
	for _, k := range keys {
		if k == "" {
			continue
		}
		if s := strings.TrimSpace(str(claims[k])); s != "" {
			return s
		}
	}
	return ""
}

// strs aceita a declaração de grupos como lista ou como texto (AD FS manda texto quando há um grupo só).
func strs(v any) []string {
	var out []string
	switch x := v.(type) {
	case string:
		if s := strings.TrimSpace(x); s != "" {
			out = append(out, s)
		}
	case []any:
		for _, e := range x {
			if s := strings.TrimSpace(str(e)); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// TestResult é o resultado do teste de conexão, etapa por etapa.
type TestStep struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// Test confere a descoberta, as chaves e as credenciais do cliente (um código falso no endpoint de token: "código
// inválido" quer dizer que o cliente foi aceito; "cliente inválido", que o ID ou o segredo estão errados).
func (c *Client) Test(ctx context.Context, p Provider, redirect string) ([]TestStep, bool) {
	var steps []TestStep
	c.Forget(p.Issuer)
	e, err := c.Discover(ctx, p.Issuer)
	if err != nil {
		return append(steps, TestStep{"Configuração do provedor", false, msgOf(err)}), false
	}
	steps = append(steps, TestStep{"Configuração do provedor", true, "emissor " + e.Issuer})
	keys, err := c.jwks(ctx, e.JWKS, true)
	if err != nil {
		return append(steps, TestStep{"Chaves de assinatura", false, msgOf(err)}), false
	}
	steps = append(steps, TestStep{"Chaves de assinatura", true, fmt.Sprintf("%d chave(s) válida(s)", len(keys))})
	t, status, err := c.postToken(ctx, e, p, url.Values{"grant_type": {"authorization_code"}, "code": {"coruja-teste-codigo-invalido"}, "redirect_uri": {redirect}, "code_verifier": {strings.Repeat("a", 43)}})
	switch {
	case err != nil:
		return append(steps, TestStep{"Credenciais do cliente", false, msgOf(err)}), false
	case t.Error == "invalid_client" || t.Error == "unauthorized_client" || status == 401:
		return append(steps, TestStep{"Credenciais do cliente", false, clientErrMsg(&tokenResp{Error: "invalid_client", Desc: t.Desc})}), false
	case t.Error == "invalid_grant" || t.Error == "invalid_request":
		steps = append(steps, TestStep{"Credenciais do cliente", true, "aceitas pelo provedor"})
	default:
		steps = append(steps, TestStep{"Credenciais do cliente", true, "não deu para conferir sem um login de verdade (" + firstNonEmpty(t.Error, fmt.Sprintf("HTTP %d", status)) + "); use \"Testar login\""})
	}
	return steps, true
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func msgOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Msg
	}
	return err.Error()
}

// internalTLDs são terminações de domínios que não recebem e-mail da internet (comuns no AD).
var internalTLDs = map[string]bool{"intra": true, "local": true, "lan": true, "corp": true, "internal": true, "intranet": true, "home": true,
	"localdomain": true, "private": true, "ad": true, "test": true, "invalid": true, "localhost": true, "example": true}

// InternalDomain diz se o endereço é de um domínio interno (empresa.intra, empresa.local…), que não serve como e-mail.
func InternalDomain(addr string) bool {
	d := strings.ToLower(strings.TrimSpace(addr[strings.LastIndex(addr, "@")+1:]))
	return internalTLDs[d[strings.LastIndex(d, ".")+1:]]
}
