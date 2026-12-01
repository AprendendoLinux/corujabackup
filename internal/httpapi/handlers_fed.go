package httpapi

// Login federado por OpenID Connect (AD FS, Microsoft Entra ID, Google, Keycloak...): provedores (configuração com o
// segredo do cliente cifrado), teste em etapas, permissões (grupo, usuário ou domínio do e-mail → perfil), o login pelo
// navegador (/auth/oidc/{id}/start → provedor → /auth/oidc/callback) e o "testar login", que mostra ao administrador o
// que o provedor mandou (grupos inclusive) sem abrir sessão.

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/auth"
	"github.com/AprendendoLinux/corujabackup/internal/federation"
	"github.com/AprendendoLinux/corujabackup/internal/notify"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

const (
	fedCallbackPath = "/auth/oidc/callback"
	fedCookie       = "coruja_oidc"
	fedFlowTTL      = 10 * time.Minute
	fedResultTTL    = 10 * time.Minute
	fedMaxFlows     = 5000
)

// fedState guarda, em memória, os logins em andamento (state → dados) e os resultados do "testar login".
type fedState struct {
	mu      sync.Mutex
	client  *federation.Client
	flows   map[string]*fedFlow
	results map[string]*fedResult
}

type fedFlow struct {
	provider int64
	flow     federation.Flow
	bind     string // valor do cookie do navegador que começou o login (o retorno precisa vir do mesmo navegador)
	test     bool
	adminID  int64
	created  time.Time
}

type fedResult struct {
	adminID int64
	created time.Time
	data    map[string]any
}

func (s *Server) fedc() *federation.Client {
	s.fed.mu.Lock()
	defer s.fed.mu.Unlock()
	if s.FedClient != nil {
		return s.FedClient
	}
	if s.fed.client == nil {
		s.fed.client = federation.NewClient()
	}
	return s.fed.client
}

// ------------------------------------------------------------------ configuração

// fedProvider lê um provedor gravado (com o segredo aberto, só em memória).
func (s *Server) fedProvider(ctx context.Context, id int64) (federation.Provider, bool, error) {
	var p federation.Provider
	row, err := s.Store.FedProvider(ctx, id)
	if err != nil {
		return p, false, err
	}
	plain, err := s.Box.Open(row.Config)
	if err != nil {
		return p, false, errors.New("não foi possível ler a configuração do provedor (chave de criptografia diferente?)")
	}
	if err := json.Unmarshal([]byte(plain), &p); err != nil {
		return p, false, err
	}
	p.ID, p.Name, p.Kind, p.Enabled = row.ID, row.Name, row.Kind, row.Enabled
	return p, true, nil
}

// fedBase é o endereço público do sistema (página Sistema), de onde sai o endereço de retorno.
func (s *Server) fedBase(ctx context.Context) string {
	m, _ := s.Store.GetSettings(ctx, keyBaseURL)
	return strings.TrimRight(m[keyBaseURL], "/")
}

type fedView struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	Kind          string   `json:"kind"`
	Enabled       bool     `json:"enabled"`
	Issuer        string   `json:"issuer"`
	ClientID      string   `json:"client_id"`
	HasSecret     bool     `json:"has_secret"`
	Scopes        string   `json:"scopes"`
	UsernameClaim string   `json:"username_claim"`
	GroupsClaim   string   `json:"groups_claim"`
	Domains       []string `json:"domains"`
	Mappings      int      `json:"mappings"`
	Users         int      `json:"users"`
}

func viewOf(p federation.Provider) fedView {
	d := p.Domains
	if d == nil {
		d = []string{}
	}
	return fedView{ID: p.ID, Name: p.Name, Kind: p.Kind, Enabled: p.Enabled, Issuer: p.Issuer, ClientID: p.ClientID, HasSecret: p.ClientSecret != "",
		Scopes: strings.Join(p.Scopes, " "), UsernameClaim: p.UsernameClaim, GroupsClaim: p.GroupsClaim, Domains: d}
}

func (s *Server) getFed(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	rows, err := s.Store.ListFedProviders(r.Context())
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	users, _ := s.Store.ListUsers(r.Context())
	count := map[int64]int{}
	for _, u := range users {
		if u.Source == "oidc" {
			count[u.FedProviderID]++
		}
	}
	out := []fedView{}
	for _, row := range rows {
		p, ok, err := s.fedProvider(r.Context(), row.ID)
		if err != nil || !ok {
			out = append(out, fedView{ID: row.ID, Name: row.Name, Kind: row.Kind, Enabled: row.Enabled, Domains: []string{}})
			continue
		}
		v := viewOf(p)
		ms, _ := s.Store.ListFedMappings(r.Context(), row.ID)
		v.Mappings, v.Users = len(ms), count[row.ID]
		out = append(out, v)
	}
	base := s.fedBase(r.Context())
	cb := ""
	if base != "" {
		cb = base + fedCallbackPath
	}
	writeJSON(w, 200, map[string]any{"base_url": base, "callback": cb, "providers": out})
}

type fedInput struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	Kind          string   `json:"kind"`
	Enabled       bool     `json:"enabled"`
	Issuer        string   `json:"issuer"`
	ClientID      string   `json:"client_id"`
	ClientSecret  string   `json:"client_secret"`
	ClearSecret   bool     `json:"clear_secret"`
	Scopes        string   `json:"scopes"`
	UsernameClaim string   `json:"username_claim"`
	GroupsClaim   string   `json:"groups_claim"`
	Domains       []string `json:"domains"`
}

// fedFromInput monta e confere a configuração. Segredo vazio = mantém o gravado (a não ser com clear_secret).
func (s *Server) fedFromInput(ctx context.Context, in fedInput) (federation.Provider, *federation.Provider, error) {
	p := federation.Provider{ID: in.ID, Name: in.Name, Kind: in.Kind, Enabled: in.Enabled, Issuer: in.Issuer, ClientID: in.ClientID,
		ClientSecret: strings.TrimSpace(in.ClientSecret), Scopes: []string{in.Scopes}, UsernameClaim: in.UsernameClaim, GroupsClaim: in.GroupsClaim, Domains: in.Domains}
	var saved *federation.Provider
	if in.ID != 0 {
		sp, _, err := s.fedProvider(ctx, in.ID)
		if err != nil {
			return p, nil, err
		}
		saved = &sp
		if p.ClientSecret == "" && !in.ClearSecret {
			p.ClientSecret = sp.ClientSecret
		}
	}
	np, err := federation.Normalize(p)
	return np, saved, err
}

func (s *Server) saveFed(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in fedInput
	if !decode(w, r, &in) {
		return
	}
	if r.Method == http.MethodPut {
		id, ok := pathID(r)
		if !ok {
			writeErr(w, 400, "id inválido")
			return
		}
		in.ID = id
	} else {
		in.ID = 0
	}
	p, saved, err := s.fedFromInput(r.Context(), in)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "provedor não encontrado")
		return
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if p.Enabled && s.fedBase(r.Context()) == "" {
		writeErr(w, 409, "informe antes o endereço público do sistema (Administração › Sistema): dele sai o endereço de retorno que você cadastra no provedor")
		return
	}
	cfg := p
	cfg.ID, cfg.Enabled = 0, false // ficam nas colunas
	raw, _ := json.Marshal(cfg)
	sealed, err := s.Box.Seal(string(raw))
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	id, err := s.Store.SaveFedProvider(r.Context(), store.FedProvider{ID: p.ID, Name: p.Name, Kind: p.Kind, Enabled: p.Enabled, Config: string(sealed)})
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "provedor não encontrado")
		return
	}
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.fedc().Forget(p.Issuer)
	action := "fed.provider_created"
	if saved != nil {
		action = "fed.provider_updated"
		s.fedc().Forget(saved.Issuer)
		// trocou de provedor/cliente ou desligou: quem entrou por ele sai
		if saved.Issuer != p.Issuer || saved.ClientID != p.ClientID || (saved.Enabled && !p.Enabled) || saved.UsernameClaim != p.UsernameClaim {
			s.fedChanged(r.Context(), id, cu)
		}
	}
	detail := p.Name + " (" + p.Kind + ", " + p.Issuer + ")"
	if !p.Enabled {
		detail += " desligado"
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, action, detail, s.clientIP(r))
	p.ID = id
	writeJSON(w, 200, map[string]any{"ok": true, "provider": viewOf(p)})
}

func (s *Server) deleteFed(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	row, err := s.Store.FedProvider(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "provedor não encontrado")
		return
	}
	if err := s.Store.DeleteFedProvider(r.Context(), id); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "fed.provider_deleted", row.Name, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// testFed confere a configuração (sem gravar): descoberta, chaves e credenciais do cliente.
func (s *Server) testFed(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	var in fedInput
	if !decode(w, r, &in) {
		return
	}
	p, _, err := s.fedFromInput(r.Context(), in)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	base := s.fedBase(r.Context())
	steps, ok := s.fedc().Test(ctx, p, base+fedCallbackPath)
	if base == "" {
		steps = append(steps, federation.TestStep{Name: "Endereço de retorno", OK: false, Detail: "falta o endereço público do sistema (Administração › Sistema)"})
		ok = false
	}
	writeJSON(w, 200, map[string]any{"ok": ok, "steps": steps})
}

// ------------------------------------------------------------------ permissões

func normMapping(kind, value string) (string, string) {
	value = strings.TrimSpace(value)
	switch kind {
	case "group":
		if value == "" || len(value) > 255 {
			return "", "informe o grupo (nome, caminho ou ID, exatamente como o provedor manda)"
		}
	case "user":
		value = strings.ToLower(value)
		if value == "" || len(value) > 255 {
			return "", "informe o login ou o e-mail do usuário"
		}
	case "domain":
		value = strings.ToLower(strings.TrimPrefix(value, "@"))
		if !strings.Contains(value, ".") || strings.ContainsAny(value, " @/") || len(value) > 255 {
			return "", "informe o domínio do e-mail, ex.: empresa.com.br"
		}
	default:
		return "", "tipo de permissão inválido"
	}
	return value, ""
}

func (s *Server) listFedMappings(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	ms, err := s.Store.ListFedMappings(r.Context(), id)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	writeJSON(w, 200, map[string]any{"mappings": ms})
}

func (s *Server) addFedMapping(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	var in struct {
		Kind  string `json:"kind"`
		Value string `json:"value"`
		Role  string `json:"role"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !validRole(in.Role) {
		writeErr(w, 400, "perfil inválido")
		return
	}
	v, bad := normMapping(in.Kind, in.Value)
	if bad != "" {
		writeErr(w, 400, bad)
		return
	}
	mid, err := s.Store.UpsertFedMapping(r.Context(), store.FedMapping{ProviderID: id, Kind: in.Kind, Value: v, Role: in.Role})
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "provedor não encontrado")
		return
	}
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.fedChanged(r.Context(), id, cu)
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "fed.mapping_set", in.Kind+" "+v+" → "+in.Role, s.clientIP(r))
	writeJSON(w, 200, map[string]any{"ok": true, "id": mid})
}

func (s *Server) patchFedMapping(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok1 := pathID(r)
	mid, err := strconv.ParseInt(r.PathValue("mid"), 10, 64)
	if !ok1 || err != nil {
		writeErr(w, 400, "id inválido")
		return
	}
	var in struct {
		Role string `json:"role"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !validRole(in.Role) {
		writeErr(w, 400, "perfil inválido")
		return
	}
	if err := s.Store.SetFedMappingRole(r.Context(), id, mid, in.Role); errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "permissão não encontrada")
		return
	} else if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.fedChanged(r.Context(), id, cu)
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "fed.mapping_set", strconv.FormatInt(mid, 10)+" → "+in.Role, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) deleteFedMapping(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok1 := pathID(r)
	mid, err := strconv.ParseInt(r.PathValue("mid"), 10, 64)
	if !ok1 || err != nil {
		writeErr(w, 400, "id inválido")
		return
	}
	if err := s.Store.DeleteFedMapping(r.Context(), id, mid); errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "permissão não encontrada")
		return
	} else if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.fedChanged(r.Context(), id, cu)
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "fed.mapping_deleted", strconv.FormatInt(mid, 10), s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// fedRole calcula o perfil de quem entrou: vale o maior entre as permissões que batem. Login/e-mail e domínio só valem
// com o e-mail confirmado pelo provedor (senão qualquer conta com um e-mail "parecido" ganharia acesso).
func fedRole(ms []store.FedMapping, id *federation.Identity) (string, []store.FedMapping) {
	rank := map[string]int{"viewer": 1, "operator": 2, "admin": 3}
	best := ""
	var matched []store.FedMapping
	user := strings.ToLower(id.Username)
	email := ""
	if id.EmailVerified {
		email = strings.ToLower(id.Email)
	}
	domain := ""
	if i := strings.LastIndex(email, "@"); i > 0 {
		domain = email[i+1:]
	}
	for _, m := range ms {
		hit := false
		switch m.Kind {
		case "group":
			for _, g := range id.Groups {
				if strings.EqualFold(g, m.Value) {
					hit = true
					break
				}
			}
		case "user":
			hit = m.Value == user || (email != "" && m.Value == email)
		case "domain":
			hit = domain != "" && m.Value == domain
		}
		if hit {
			matched = append(matched, m)
			if rank[m.Role] > rank[best] {
				best = m.Role
			}
		}
	}
	return best, matched
}

// fedDomainOK aplica a restrição de domínios do provedor (vazia = qualquer um).
func fedDomainOK(p federation.Provider, id *federation.Identity) bool {
	if len(p.Domains) == 0 {
		return true
	}
	if !id.EmailVerified || id.Email == "" {
		return false
	}
	d := id.Email[strings.LastIndex(id.Email, "@")+1:]
	for _, x := range p.Domains {
		if d == x {
			return true
		}
	}
	return false
}

// ------------------------------------------------------------------ tela de login

// loginProviders lista os botões da tela de login (só provedores ligados, com o endereço público configurado).
func (s *Server) loginProviders(w http.ResponseWriter, r *http.Request) {
	out := []map[string]any{}
	if s.fedBase(r.Context()) != "" {
		rows, err := s.Store.ListFedProviders(r.Context())
		if err == nil {
			for _, p := range rows {
				if p.Enabled {
					out = append(out, map[string]any{"id": p.ID, "name": p.Name, "kind": p.Kind})
				}
			}
		}
	}
	writeJSON(w, 200, map[string]any{"providers": out})
}

func randState() string {
	t, err := auth.RandomToken(32)
	if err != nil {
		panic(err)
	}
	return t
}

// fedStart começa o login (ou o teste de login, com ?test=1, só para administradores) e manda o navegador ao provedor.
func (s *Server) fedStart(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.fedFail(w, r, "provedor inválido")
		return
	}
	test := r.URL.Query().Get("test") == "1"
	var admin int64
	if test {
		cu, err := s.currentUser(r, false)
		if err != nil || cu.User.Role != "admin" {
			http.Error(w, "só administradores podem testar o login", http.StatusForbidden)
			return
		}
		admin = cu.User.ID
	} else if !s.LoginLimiter.Allow("ip:" + s.clientIP(r)) {
		s.fedFail(w, r, "muitas tentativas; aguarde alguns minutos")
		return
	}
	p, ok, err := s.fedProvider(r.Context(), id)
	if err != nil || !ok || (!p.Enabled && !test) {
		s.fedFail(w, r, "este login não está disponível")
		return
	}
	base := s.fedBase(r.Context())
	if base == "" {
		s.fedFail(w, r, "o endereço público do sistema não está configurado (Administração › Sistema)")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	e, err := s.fedc().Discover(ctx, p.Issuer)
	if err != nil {
		s.fedAuditFail(r, p, "", "descoberta: "+err.Error())
		s.fedFail(w, r, "não foi possível falar com "+p.Name+" agora; tente de novo ou entre com usuário e senha")
		return
	}
	f := &fedFlow{provider: p.ID, flow: federation.Flow{State: randState(), Nonce: randState(), Verifier: randState() + randState()},
		bind: randState(), test: test, adminID: admin, created: s.clock()}
	s.fed.mu.Lock()
	now := s.clock()
	if s.fed.flows == nil {
		s.fed.flows = map[string]*fedFlow{}
	}
	for k, v := range s.fed.flows {
		if now.Sub(v.created) > fedFlowTTL {
			delete(s.fed.flows, k)
		}
	}
	if len(s.fed.flows) >= fedMaxFlows {
		s.fed.mu.Unlock()
		s.fedFail(w, r, "muitos logins em andamento; tente de novo em alguns minutos")
		return
	}
	s.fed.flows[f.flow.State] = f
	s.fed.mu.Unlock()
	// Lax: o cookie precisa voltar quando o provedor devolve o navegador (navegação vinda de outro site)
	http.SetCookie(w, &http.Cookie{Name: fedCookie, Value: f.bind, Path: "/auth/oidc", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: s.isHTTPS(r), MaxAge: int(fedFlowTTL.Seconds())})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, federation.AuthURL(e, p, base+fedCallbackPath, f.flow), http.StatusFound)
}

// fedFail volta para a tela de login com a mensagem.
func (s *Server) fedFail(w http.ResponseWriter, r *http.Request, msg string) {
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "/?sso_erro="+url.QueryEscape(msg), http.StatusFound)
}

func (s *Server) fedAuditFail(r *http.Request, p federation.Provider, who, detail string) {
	s.Store.Audit(r.Context(), 0, who, "login.failed", "OIDC "+p.Name+": "+detail, s.clientIP(r))
}

// fedCallback recebe o navegador de volta do provedor.
func (s *Server) fedCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	state := q.Get("state")
	s.fed.mu.Lock()
	f := s.fed.flows[state]
	delete(s.fed.flows, state) // uso único
	s.fed.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: fedCookie, Value: "", Path: "/auth/oidc", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.isHTTPS(r), MaxAge: -1})
	c, _ := r.Cookie(fedCookie)
	if f == nil || state == "" || c == nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(f.bind)) != 1 || s.clock().Sub(f.created) > fedFlowTTL {
		s.fedFail(w, r, "o login expirou ou foi aberto em outra janela; tente de novo")
		return
	}
	p, ok, err := s.fedProvider(r.Context(), f.provider)
	if err != nil || !ok || (!p.Enabled && !f.test) {
		s.fedFail(w, r, "este login não está disponível")
		return
	}
	if e := q.Get("error"); e != "" {
		msg := "o provedor recusou o login"
		if e == "access_denied" {
			msg = "o login foi cancelado ou negado no provedor"
		}
		if d := strings.TrimSpace(q.Get("error_description")); d != "" {
			msg += ": " + clip(d, 200)
		}
		s.fedAuditFail(r, p, "", e)
		s.fedDone(w, r, f, nil, msg)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	id, err := s.fedc().Exchange(ctx, p, s.fedBase(r.Context())+fedCallbackPath, q.Get("code"), f.flow)
	if err != nil {
		s.fedAuditFail(r, p, "", err.Error())
		s.fedDone(w, r, f, nil, "não foi possível concluir o login por "+p.Name+": "+federationMsg(err))
		return
	}
	if f.test {
		s.fedDone(w, r, f, s.fedTestData(r.Context(), p, id), "")
		return
	}
	s.fedLogin(w, r, p, id)
}

func federationMsg(err error) string {
	var e *federation.Error
	if errors.As(err, &e) {
		return e.Msg
	}
	return err.Error()
}

// fedDone encerra um teste de login (guarda o resultado para a tela) ou volta à tela de login com o erro.
func (s *Server) fedDone(w http.ResponseWriter, r *http.Request, f *fedFlow, data map[string]any, errMsg string) {
	if !f.test {
		s.fedFail(w, r, errMsg)
		return
	}
	if data == nil {
		data = map[string]any{"ok": false, "error": errMsg}
	}
	data["provider_id"] = f.provider
	tok := randState()
	s.fed.mu.Lock()
	if s.fed.results == nil {
		s.fed.results = map[string]*fedResult{}
	}
	for k, v := range s.fed.results {
		if s.clock().Sub(v.created) > fedResultTTL {
			delete(s.fed.results, k)
		}
	}
	s.fed.results[tok] = &fedResult{adminID: f.adminID, created: s.clock(), data: data}
	s.fed.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "/#/usuarios?aba=oidc&teste="+tok, http.StatusFound)
}

// fedTestData monta o que a tela mostra no teste: quem entrou, os grupos e o perfil que a pessoa receberia.
func (s *Server) fedTestData(ctx context.Context, p federation.Provider, id *federation.Identity) map[string]any {
	ms, _ := s.Store.ListFedMappings(ctx, p.ID)
	role, matched := fedRole(ms, id)
	if !fedDomainOK(p, id) {
		role = ""
	}
	claims := map[string]any{}
	keys := make([]string, 0, len(id.Claims))
	for k := range id.Claims {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch k { // valores de protocolo que não ajudam a configurar
		case "nonce", "at_hash", "c_hash", "sid", "session_state", "aio", "uti", "rh", "xms_tcdt":
			continue
		}
		claims[k] = id.Claims[k]
	}
	groups := id.Groups
	if groups == nil {
		groups = []string{}
	}
	if matched == nil {
		matched = []store.FedMapping{}
	}
	return map[string]any{"ok": true, "subject": id.Subject, "username": id.Username, "email": id.Email, "email_verified": id.EmailVerified,
		"name": strings.TrimSpace(firstNonEmpty(store.FullName(id.FirstName, id.LastName), id.DisplayName)), "groups": groups,
		"groups_claim": p.GroupsClaim, "groups_overage": id.GroupsOverage, "domain_ok": fedDomainOK(p, id), "role": role, "matched": matched, "claims": claims}
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func (s *Server) fedTestResult(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	tok := r.PathValue("token")
	s.fed.mu.Lock()
	res := s.fed.results[tok]
	if res != nil && res.adminID == cu.User.ID {
		delete(s.fed.results, tok)
	}
	s.fed.mu.Unlock()
	if res == nil || res.adminID != cu.User.ID || s.clock().Sub(res.created) > fedResultTTL {
		writeErr(w, 404, "resultado do teste não encontrado (expirou?); teste de novo")
		return
	}
	writeJSON(w, 200, res.data)
}

// fedLogin conclui o login: confere domínio e permissões, cria/atualiza o usuário e abre a sessão (ou pede o 2FA).
func (s *Server) fedLogin(w http.ResponseWriter, r *http.Request, p federation.Provider, id *federation.Identity) {
	who := firstNonEmpty(id.Username, id.Email, id.Subject)
	ip := s.clientIP(r)
	if !fedDomainOK(p, id) {
		s.Store.Audit(r.Context(), 0, who, "login.denied", "OIDC "+p.Name+": e-mail fora dos domínios permitidos", ip)
		s.fedFail(w, r, "sua conta ("+firstNonEmpty(id.Email, who)+") não é de um domínio liberado para entrar no Coruja")
		return
	}
	ms, err := s.Store.ListFedMappings(r.Context(), p.ID)
	if err != nil {
		s.fedFail(w, r, "erro interno; tente de novo")
		return
	}
	role, _ := fedRole(ms, id)
	if role == "" {
		s.Store.Audit(r.Context(), 0, who, "login.denied", "OIDC "+p.Name+": sem permissão no Coruja", ip)
		s.fedFail(w, r, "sua conta ("+who+") não tem acesso ao Coruja Backup; peça a um administrador")
		return
	}
	username := strings.ToLower(clip(id.Username, 64))
	if username == "" {
		username = strings.ToLower(clip(id.Email, 64))
	}
	first, last := id.FirstName, id.LastName
	if first == "" && last == "" {
		first = id.DisplayName
	}
	mail := ""
	if id.EmailVerified {
		if a, err := notify.CheckAddress(id.Email); err == nil {
			mail = a
		}
	}
	u, err := s.Store.UpsertFedUser(r.Context(), p.ID, clip(id.Subject, 255), username, clip(first, 60), clip(last, 60), mail, role)
	if errors.Is(err, store.ErrDuplicate) {
		s.Store.Audit(r.Context(), 0, username, "login.denied", "OIDC "+p.Name+": o login já é de outro usuário do Coruja", ip)
		s.fedFail(w, r, "já existe outro usuário \""+username+"\" no Coruja (local, do AD ou de outro provedor); peça a um administrador")
		return
	}
	if err != nil {
		s.fedFail(w, r, "erro interno; tente de novo")
		return
	}
	if u.Disabled {
		s.Store.Audit(r.Context(), u.ID, u.Username, "login.failed", "OIDC "+p.Name+": usuário desativado no Coruja", ip)
		s.fedFail(w, r, "seu usuário está desativado no Coruja Backup; fale com um administrador")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if u.TOTPEnabled { // o 2FA do Coruja continua valendo para quem o ativou
		out, err := s.pending2FA(w, r, u)
		if err != nil {
			s.fedFail(w, r, "erro interno; tente de novo")
			return
		}
		v := url.Values{"sso": {"2fa"}, "metodo": {out["method"].(string)}}
		if h, ok := out["email_hint"].(string); ok {
			v.Set("dica", h)
		}
		if e, ok := out["send_error"].(string); ok {
			v.Set("erro_envio", e)
		}
		http.Redirect(w, r, "/?"+v.Encode(), http.StatusFound)
		return
	}
	s.LoginLimiter.Reset("u:" + u.Username)
	_ = s.Store.TouchLogin(r.Context(), u.ID)
	s.Store.Audit(r.Context(), u.ID, u.Username, "login", "OIDC "+p.Name, ip)
	if err := s.startSession(r.Context(), w, r, u.ID, false); err != nil {
		s.fedFail(w, r, "erro interno; tente de novo")
		return
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

// fedChanged encerra as sessões de quem entrou pelo provedor (permissões ou configuração mudaram), menos a de quem fez a
// mudança: os grupos dele só chegam num login, então o perfil novo vale quando ele entrar de novo.
func (s *Server) fedChanged(ctx context.Context, providerID int64, cu *ctxUser) {
	keep := ""
	if cu.User.Source == "oidc" && cu.User.FedProviderID == providerID {
		keep = cu.Session.IDHash
	}
	_ = s.Store.DeleteFedSessions(ctx, providerID, keep)
}
