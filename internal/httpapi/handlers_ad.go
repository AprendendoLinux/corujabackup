package httpapi

// Active Directory: conexão (com a senha da conta de consulta cifrada), teste em etapas, navegação na árvore, busca,
// permissões (grupo ou usuário → perfil) e o login dos usuários do AD.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/auth"
	"github.com/AprendendoLinux/corujabackup/internal/directory"
	"github.com/AprendendoLinux/corujabackup/internal/notify"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

const keyAD = "ad.config"

// Directory é o acesso ao AD (o real fala LDAP; os testes usam um falso).
type Directory interface {
	Test(ctx context.Context, cfg directory.Config) ([]directory.Step, error)
	Authenticate(ctx context.Context, cfg directory.Config, login, password string) (*directory.Identity, error)
	Open(ctx context.Context, cfg directory.Config) (DirConn, error)
}

// DirConn é uma conexão aberta com a conta de consulta.
type DirConn interface {
	Children(dn string) ([]directory.Entry, bool, error)
	Search(q string) ([]directory.Entry, error)
	ByGUID(guid string) (*directory.Entry, error)
	Membership(login string) (*directory.Identity, error)
	Close()
}

type ldapDirectory struct{}

func (ldapDirectory) Test(ctx context.Context, cfg directory.Config) ([]directory.Step, error) {
	return directory.Test(ctx, cfg)
}
func (ldapDirectory) Authenticate(ctx context.Context, cfg directory.Config, login, password string) (*directory.Identity, error) {
	return directory.Authenticate(ctx, cfg, login, password)
}
func (ldapDirectory) Open(ctx context.Context, cfg directory.Config) (DirConn, error) {
	return directory.Open(ctx, cfg)
}

func (s *Server) dir() Directory {
	if s.Dir != nil {
		return s.Dir
	}
	return ldapDirectory{}
}

// adConfig lê a conexão gravada (com a senha aberta, só em memória). ok=false: nunca configurada.
func (s *Server) adConfig(ctx context.Context) (directory.Config, bool, error) {
	var cfg directory.Config
	m, err := s.Store.GetSettings(ctx, keyAD)
	if err != nil {
		return cfg, false, err
	}
	if m[keyAD] == "" {
		return cfg, false, nil
	}
	plain, err := s.Box.Open(m[keyAD])
	if err != nil {
		return cfg, false, errors.New("não foi possível ler a configuração do AD (chave de criptografia diferente?)")
	}
	if err := json.Unmarshal([]byte(plain), &cfg); err != nil {
		return cfg, false, err
	}
	return cfg, true, nil
}

type adConfigView struct {
	Enabled     bool   `json:"enabled"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Security    string `json:"security"`
	Domain      string `json:"domain"`
	BaseDN      string `json:"base_dn"`
	BindUser    string `json:"bind_user"`
	HasPassword bool   `json:"has_password"`
	SkipVerify  bool   `json:"skip_verify"`
	Configured  bool   `json:"configured"`
}

func (s *Server) getADConfig(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	cfg, ok, err := s.adConfig(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	v := adConfigView{Security: directory.SecLDAPS, Port: directory.DefaultPort(directory.SecLDAPS)}
	if ok {
		v = adConfigView{Enabled: cfg.Enabled, Host: cfg.Host, Port: cfg.Port, Security: cfg.Security, Domain: cfg.Domain, BaseDN: cfg.BaseDN,
			BindUser: cfg.BindUser, HasPassword: cfg.BindPassword != "", SkipVerify: cfg.SkipVerify, Configured: true}
	}
	writeJSON(w, 200, v)
}

// adInput lê a configuração da tela; senha vazia = manter a gravada.
func (s *Server) adInput(w http.ResponseWriter, r *http.Request) (directory.Config, directory.Config, bool) {
	var in directory.Config
	if !decode(w, r, &in) {
		return in, in, false
	}
	saved, _, err := s.adConfig(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return in, in, false
	}
	if in.BindPassword == "" {
		in.BindPassword = saved.BindPassword
	}
	cfg, err := in.Normalize()
	if err != nil {
		writeErr(w, 400, err.Error())
		return in, in, false
	}
	return cfg, saved, true
}

func (s *Server) saveADConfig(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	cfg, saved, ok := s.adInput(w, r)
	if !ok {
		return
	}
	if cfg.BindPassword == "" {
		writeErr(w, 400, "informe a senha da conta de consulta")
		return
	}
	raw, _ := json.Marshal(cfg)
	sealed, err := s.Box.Seal(string(raw))
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	if err := s.Store.SetSetting(r.Context(), keyAD, sealed); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	// desligar ou apontar para outro diretório encerra as sessões de quem entrou pelo AD
	if !cfg.Enabled || saved.Host != cfg.Host || saved.Domain != cfg.Domain || saved.BaseDN != cfg.BaseDN {
		s.adChanged(r.Context(), cu)
	}
	state := "desligado"
	if cfg.Enabled {
		state = "ligado"
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "ad.config", state+" · "+cfg.Security+"://"+cfg.Host+":"+strconv.Itoa(cfg.Port)+" · "+cfg.Domain, s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) testAD(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	cfg, _, ok := s.adInput(w, r)
	if !ok {
		return
	}
	steps, err := s.dir().Test(r.Context(), cfg)
	if steps == nil {
		steps = []directory.Step{}
	}
	writeJSON(w, 200, map[string]any{"ok": err == nil, "steps": steps})
}

// adConn abre a conexão com a configuração gravada (a navegação e as permissões usam a conexão salva).
func (s *Server) adConn(w http.ResponseWriter, r *http.Request) (DirConn, directory.Config, bool) {
	cfg, ok, err := s.adConfig(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return nil, cfg, false
	}
	if !ok {
		writeErr(w, 409, "configure e salve a conexão com o AD primeiro")
		return nil, cfg, false
	}
	c, err := s.dir().Open(r.Context(), cfg)
	if err != nil {
		writeErr(w, 502, "não foi possível conectar ao AD: "+err.Error())
		return nil, cfg, false
	}
	return c, cfg, true
}

func (s *Server) adTree(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	c, cfg, ok := s.adConn(w, r)
	if !ok {
		return
	}
	defer c.Close()
	dn := r.URL.Query().Get("dn")
	entries, truncated, err := c.Children(dn)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	if dn == "" {
		dn = cfg.BaseDN
	}
	writeJSON(w, 200, map[string]any{"dn": dn, "base": cfg.BaseDN, "entries": entries, "truncated": truncated})
}

func (s *Server) adSearch(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	c, _, ok := s.adConn(w, r)
	if !ok {
		return
	}
	defer c.Close()
	entries, err := c.Search(r.URL.Query().Get("q"))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"entries": entries})
}

func (s *Server) listADMappings(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	m, err := s.Store.ListADMappings(r.Context())
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	writeJSON(w, 200, map[string]any{"mappings": m})
}

// addADMapping dá acesso a um grupo ou usuário: os dados (nome, tipo, caminho) vêm do AD, não da tela.
func (s *Server) addADMapping(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in struct {
		GUID string `json:"guid"`
		Role string `json:"role"`
		mapTeamsIn
	}
	if !decode(w, r, &in) {
		return
	}
	if !validRole(in.Role) {
		writeErr(w, 400, "perfil inválido")
		return
	}
	if msg := s.checkMapTeams(r.Context(), &in.mapTeamsIn); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	c, _, ok := s.adConn(w, r)
	if !ok {
		return
	}
	defer c.Close()
	e, err := c.ByGUID(in.GUID)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	id, err := s.Store.UpsertADMapping(r.Context(), store.ADMapping{GUID: e.GUID, Kind: e.Kind, Name: e.Name, DN: e.DN, Role: in.Role})
	if err == nil && in.AllTeams != nil {
		err = s.Store.SetADMappingTeams(r.Context(), id, *in.AllTeams, in.TeamIDs)
	}
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	s.adChanged(r.Context(), cu) // o perfil de quem já entrou pode mudar: entra de novo
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "ad.mapping", e.Kind+" "+e.Name+" → "+in.Role+in.describe(), s.clientIP(r))
	writeJSON(w, 200, map[string]any{"id": id})
}

func (s *Server) updateADMapping(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	var in struct {
		Role string `json:"role"` // vazio = não muda (0.0.88: dá para mudar só as equipes)
		mapTeamsIn
	}
	if !decode(w, r, &in) {
		return
	}
	if (in.Role == "" && in.AllTeams == nil) || (in.Role != "" && !validRole(in.Role)) {
		writeErr(w, 400, "perfil inválido")
		return
	}
	if msg := s.checkMapTeams(r.Context(), &in.mapTeamsIn); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	err := error(nil)
	if in.Role != "" {
		err = s.Store.SetADMappingRole(r.Context(), id, in.Role)
	}
	if err == nil && in.AllTeams != nil {
		err = s.Store.SetADMappingTeams(r.Context(), id, *in.AllTeams, in.TeamIDs)
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, 404, "permissão não encontrada")
			return
		}
		writeErr(w, 500, "erro interno")
		return
	}
	s.adChanged(r.Context(), cu)
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "ad.mapping", "permissão "+itoa64(id)+" → "+in.Role+in.describe(), s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) deleteADMapping(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	if err := s.Store.DeleteADMapping(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, 404, "permissão não encontrada")
			return
		}
		writeErr(w, 500, "erro interno")
		return
	}
	s.adChanged(r.Context(), cu)
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "ad.mapping.removed", "permissão "+itoa64(id), s.clientIP(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

var roleRank = map[string]int{"viewer": 1, "operator": 2, "admin": 3}

// adRole devolve o maior perfil entre as permissões do usuário (direta ou pelos grupos), e quais valeram.
func adRole(mappings []store.ADMapping, id *directory.Identity) (string, []store.ADMapping) {
	groups := map[string]bool{}
	for _, g := range id.GroupGUIDs {
		groups[strings.ToLower(g)] = true
	}
	role := ""
	var matched []store.ADMapping
	for _, m := range mappings {
		g := strings.ToLower(m.GUID)
		if (m.Kind == directory.KindUser && g == strings.ToLower(id.GUID)) || (m.Kind == directory.KindGroup && groups[g]) {
			matched = append(matched, m)
			if roleRank[m.Role] > roleRank[role] {
				role = m.Role
			}
		}
	}
	return role, matched
}

// checkADUser mostra que perfil um login do AD receberia (sem senha), e por quais permissões.
func (s *Server) checkADUser(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	var in struct {
		Login string `json:"login"`
	}
	if !decode(w, r, &in) {
		return
	}
	c, _, ok := s.adConn(w, r)
	if !ok {
		return
	}
	defer c.Close()
	id, err := c.Membership(in.Login)
	if errors.Is(err, directory.ErrNoUser) {
		writeErr(w, 404, "usuário não encontrado no AD")
		return
	}
	disabled := false
	if err != nil {
		var de *directory.Error
		if !errors.As(err, &de) || id == nil {
			writeErr(w, 502, err.Error())
			return
		}
		disabled = true
	}
	mappings, _ := s.Store.ListADMappings(r.Context())
	role, matched := adRole(mappings, id)
	if matched == nil {
		matched = []store.ADMapping{}
	}
	writeJSON(w, 200, map[string]any{"login": id.Login, "name": id.DisplayName, "role": role, "matched": matched, "groups": len(id.GroupGUIDs), "disabled": disabled})
}

// ------------------------------------------------------------------ login

// adLogin autentica pelo AD e cria/atualiza o usuário no Coruja com o perfil das permissões.
// next (opcional) é chamado quando o AD não conhece o usuário: os provedores OIDC no modo senha tentam em seguida.
func (s *Server) adLogin(w http.ResponseWriter, r *http.Request, cfg directory.Config, login, password, key string, next func()) {
	ip := s.clientIP(r)
	failed := func(detail, msg string, code int) {
		s.LoginLimiter.Fail("ip:" + ip)
		s.LoginLimiter.Fail("u:" + key)
		s.Store.Audit(r.Context(), 0, key, "login.failed", "AD: "+detail, ip)
		writeErr(w, code, msg)
	}
	id, err := s.dir().Authenticate(r.Context(), cfg, login, password)
	if err != nil {
		var de *directory.Error
		switch {
		case errors.Is(err, directory.ErrNoUser) && next != nil:
			next()
		case errors.Is(err, directory.ErrNoUser):
			failed("usuário não encontrado", loginFailMsg, 401)
		case errors.As(err, &de) && de.Step == "bind":
			msg := loginFailMsg
			// conta bloqueada, desativada ou senha vencida: dizer o motivo ajuda e não revela a senha
			for _, k := range []string{"bloqueada", "desativada", "expirou", "trocada", "horário", "máquina"} {
				if strings.Contains(de.Msg, k) {
					msg = "Login recusado pelo AD: " + strings.TrimPrefix(de.Msg, "login: ")
				}
			}
			failed(de.Msg, msg, 401)
		default: // AD fora do ar, rede, certificado: não conta como tentativa errada
			s.Store.Audit(r.Context(), 0, key, "login.failed", "AD indisponível: "+err.Error(), ip)
			writeErr(w, 503, "não foi possível falar com o Active Directory agora; tente de novo ou entre com um usuário local")
		}
		return
	}
	mappings, err := s.Store.ListADMappings(r.Context())
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	role, matched := adRole(mappings, id)
	if role == "" {
		s.Store.Audit(r.Context(), 0, id.Login, "login.denied", "AD: sem permissão no Coruja", ip)
		writeErr(w, 403, "seu usuário do AD não tem acesso ao Coruja Backup; peça a um administrador")
		return
	}
	first, last := id.FirstName, id.LastName
	if first == "" && last == "" {
		first = id.DisplayName
	}
	u, err := s.Store.UpsertADUser(r.Context(), id.GUID, id.Login, clip(first, 60), clip(last, 60), adMail(id.Mail), role)
	if errors.Is(err, store.ErrDuplicate) {
		s.Store.Audit(r.Context(), 0, id.Login, "login.denied", "AD: já existe um usuário local com esse login", ip)
		writeErr(w, 409, "já existe um usuário local \""+id.Login+"\" no Coruja: entre com ele, ou peça a um administrador para removê-lo e liberar o login pelo AD")
		return
	}
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	if u.Disabled {
		failed("usuário desativado no Coruja", loginFailMsg, 401)
		return
	}
	// equipes (0.0.88): as das permissões que casaram, como o perfil
	all, teams := make([]bool, len(matched)), make([][]int64, len(matched))
	for i, m := range matched {
		all[i], teams[i] = m.AllTeams, m.TeamIDs
	}
	if err := s.applyLoginTeams(r.Context(), u, all, teams); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	if s.needSecondFactor(r, u) {
		s.begin2FA(w, r, u)
		return
	}
	s.finishLogin(w, r, u)
}

// checkUserPassword confere a senha do próprio usuário (local: o hash; AD: no próprio AD), para ações sensíveis.
func (s *Server) checkUserPassword(ctx context.Context, u *store.User, password string) bool {
	if u.Source != "ad" {
		return auth.CheckPassword(password, u.PasswordHash)
	}
	cfg, ok, err := s.adConfig(ctx)
	if err != nil || !ok || !cfg.Enabled {
		return false
	}
	id, err := s.dir().Authenticate(ctx, cfg, u.Username, password)
	return err == nil && strings.EqualFold(id.GUID, u.ADGUID)
}

// clip corta um texto vindo de fora no tamanho da coluna (sem partir caracteres).
func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// adMail aceita o e-mail do AD só se for um endereço válido (o 2FA por e-mail manda o código para ele).
func adMail(m string) string {
	if a, err := notify.CheckAddress(m); err == nil {
		return a
	}
	return ""
}

// adChanged é chamado quando as permissões ou a conexão do AD mudam: encerra as sessões dos outros usuários do AD (o
// novo perfil vale no próximo login) e confere na hora o de quem fez a mudança, se ele mesmo entrou pelo AD. Ele só sai
// se a mudança tirar o próprio acesso (ou desligar o AD); se o AD não responder, a sessão dele continua como está.
func (s *Server) adChanged(ctx context.Context, cu *ctxUser) {
	keep := ""
	if cu.User.Source == "ad" {
		keep = cu.Session.IDHash
	}
	_ = s.Store.DeleteADSessions(ctx, keep)
	if keep == "" {
		return
	}
	out := func() { _ = s.Store.DeleteSession(ctx, keep) }
	cfg, ok, err := s.adConfig(ctx)
	if err != nil || !ok || !cfg.Enabled {
		out()
		return
	}
	c, err := s.dir().Open(ctx, cfg)
	if err != nil {
		return
	}
	defer c.Close()
	id, err := c.Membership(cu.User.Username)
	switch {
	case errors.Is(err, directory.ErrNoUser), err != nil && id != nil: // sumiu do AD ou foi desativado lá
		out()
		return
	case err != nil:
		return
	case cu.User.ADGUID != "" && !strings.EqualFold(id.GUID, cu.User.ADGUID): // outro objeto com o mesmo login
		out()
		return
	}
	mappings, err := s.Store.ListADMappings(ctx)
	if err != nil {
		return
	}
	role, _ := adRole(mappings, id)
	switch {
	case role == "":
		out()
	case role != cu.User.Role:
		_ = s.Store.UpdateUser(ctx, cu.User.ID, cu.User.FirstName, cu.User.LastName, role, cu.User.Disabled)
	}
}

// adProfile busca no AD (LDAP) o nome e o e-mail de quem entrou por um provedor federado; nil se a conexão com o AD
// não estiver configurada ou se não achar (o login segue sem esses dados). Vale mesmo com o login pelo AD desligado na
// tela: a conexão configurada serve só para consultar.
func (s *Server) adProfile(ctx context.Context, login string) *directory.Identity {
	cfg, ok, err := s.adConfig(ctx)
	if err != nil || !ok || cfg.Host == "" || login == "" {
		return nil
	}
	if cfg, err = cfg.Normalize(); err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	pf, err := directory.Profile(ctx, cfg, login)
	if err != nil {
		return nil
	}
	return pf
}
