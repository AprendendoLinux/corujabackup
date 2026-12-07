// Package directory fala com o Active Directory (LDAP): testa a conexão em etapas, navega na árvore (OUs, contêineres,
// grupos e usuários), busca objetos e autentica usuários, lendo os grupos de que fazem parte (inclusive os aninhados).
//
// Segurança: a senha da conta de consulta e a dos usuários nunca entram em mensagens de erro nem em logs; uma senha vazia
// é recusada antes de qualquer bind (no LDAP, bind com senha vazia é "anônimo" e daria sucesso); valores vindos da tela
// são escapados antes de entrar em filtros LDAP.
package directory

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// Segurança da conexão.
const (
	SecLDAPS    = "ldaps"    // TLS desde o início (porta 636)
	SecStartTLS = "starttls" // LDAP que passa para TLS antes do login (porta 389)
	SecNone     = "none"     // sem criptografia: a senha trafega aberta (só para testes)
)

// Config é a conexão com o AD, como configurada na tela (a senha fica cifrada no banco).
type Config struct {
	Enabled      bool   `json:"enabled"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Security     string `json:"security"`
	Domain       string `json:"domain"`  // ex.: empresa.local
	BaseDN       string `json:"base_dn"` // vazio = calculado do domínio (DC=empresa,DC=local)
	BindUser     string `json:"bind_user"`
	BindPassword string `json:"bind_password,omitempty"`
	SkipVerify   bool   `json:"skip_verify"` // aceitar certificado não confiável (autoassinado)
}

// DefaultPort é a porta padrão de cada modo de segurança.
func DefaultPort(sec string) int {
	if sec == SecLDAPS {
		return 636
	}
	return 389
}

// DomainDN converte "empresa.local" em "DC=empresa,DC=local".
func DomainDN(domain string) string {
	var parts []string
	for _, p := range strings.Split(strings.Trim(strings.TrimSpace(domain), "."), ".") {
		if p != "" {
			parts = append(parts, "DC="+ldap.EscapeDN(p))
		}
	}
	return strings.Join(parts, ",")
}

// Normalize confere e completa a configuração (porta e base DN padrão). Não exige a senha: quem chama decide.
func (c Config) Normalize() (Config, error) {
	c.Host = strings.TrimSpace(c.Host)
	c.Domain = strings.ToLower(strings.Trim(strings.TrimSpace(c.Domain), "."))
	c.BaseDN = strings.TrimSpace(c.BaseDN)
	c.BindUser = strings.TrimSpace(c.BindUser)
	if c.Security == "" {
		c.Security = SecLDAPS
	}
	switch {
	case c.Host == "" || strings.ContainsAny(c.Host, " /\\") || len(c.Host) > 253:
		return c, errors.New("informe o endereço (IP ou nome) do servidor do AD")
	case c.Security != SecLDAPS && c.Security != SecStartTLS && c.Security != SecNone:
		return c, errors.New("segurança inválida")
	case c.Domain == "" || strings.ContainsAny(c.Domain, " ,=\\/") || !strings.Contains(c.Domain, "."):
		return c, errors.New("informe o domínio (ex.: empresa.local)")
	case c.BindUser == "" || len(c.BindUser) > 256:
		return c, errors.New("informe o usuário da conta de consulta")
	}
	if c.Port == 0 {
		c.Port = DefaultPort(c.Security)
	}
	if c.Port < 1 || c.Port > 65535 {
		return c, errors.New("porta inválida")
	}
	if c.BaseDN == "" {
		c.BaseDN = DomainDN(c.Domain)
	} else if _, err := ldap.ParseDN(c.BaseDN); err != nil {
		return c, errors.New("base DN inválida (ex.: DC=empresa,DC=local)")
	}
	return c, nil
}

// bindName devolve o nome de login no formato que o AD aceita: "usuario@dominio" quando vier só o usuário.
func (c Config) bindName(user string) string {
	if strings.ContainsAny(user, "@\\=") {
		return user
	}
	return user + "@" + c.Domain
}

// ------------------------------------------------------------------ erros

// Error é um erro com a etapa em que aconteceu e uma mensagem para a pessoa (sem segredos).
type Error struct {
	Step string // dns | tcp | tls | bind | base | search
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func stepErr(step, msg string) *Error { return &Error{Step: step, Msg: msg} }

// adReason traduz o código "data XXX" que o AD devolve no erro 49 (credenciais) em português.
func adReason(diag string) string {
	codes := map[string]string{
		"525": "usuário não encontrado",
		"52e": "usuário ou senha incorretos",
		"530": "login fora do horário permitido para esta conta",
		"531": "login não permitido a partir desta máquina",
		"532": "a senha expirou",
		"533": "a conta está desativada",
		"701": "a conta expirou",
		"773": "a senha precisa ser trocada no próximo login",
		"775": "a conta está bloqueada (muitas tentativas)",
	}
	low := strings.ToLower(diag)
	if i := strings.Index(low, "data "); i >= 0 {
		code := strings.TrimSpace(low[i+5:])
		if j := strings.IndexAny(code, ", "); j >= 0 {
			code = code[:j]
		}
		if m, ok := codes[code]; ok {
			return m
		}
	}
	return "usuário ou senha incorretos"
}

func netErr(host string, port int, err error) *Error {
	var dns *net.DNSError
	var op *net.OpError
	switch {
	case errors.As(err, &dns):
		return stepErr("dns", fmt.Sprintf("o nome %q não foi encontrado no DNS (confira o endereço do servidor)", host))
	case errors.Is(err, context.DeadlineExceeded) || isTimeout(err):
		return stepErr("tcp", fmt.Sprintf("o servidor %s não respondeu na porta %d (firewall bloqueando, porta errada ou servidor desligado)", host, port))
	case errors.As(err, &op) && strings.Contains(strings.ToLower(op.Err.Error()), "refused"):
		return stepErr("tcp", fmt.Sprintf("o servidor %s recusou a conexão na porta %d (o serviço LDAP não está nessa porta)", host, port))
	case errors.As(err, &op):
		return stepErr("tcp", fmt.Sprintf("não foi possível conectar em %s:%d (%s)", host, port, op.Err.Error()))
	}
	return stepErr("tcp", fmt.Sprintf("não foi possível conectar em %s:%d", host, port))
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func tlsErr(err error) *Error {
	m := strings.ToLower(err.Error())
	switch {
	case strings.Contains(m, "unknown authority") || strings.Contains(m, "not trusted"):
		return stepErr("tls", "o certificado do servidor não é de uma autoridade confiável (certificado da própria empresa ou autoassinado): marque \"Aceitar certificado não confiável\" se for o caso")
	case strings.Contains(m, "expired") || strings.Contains(m, "not yet valid"):
		return stepErr("tls", "o certificado do servidor está vencido (ou ainda não é válido)")
	case strings.Contains(m, "doesn't contain") || strings.Contains(m, "not valid for") || strings.Contains(m, "certificate is valid for"):
		return stepErr("tls", "o certificado do servidor não é válido para esse endereço (use o nome que está no certificado, não o IP)")
	case strings.Contains(m, "first record does not look like a tls handshake") || strings.Contains(m, "record header") ||
		errors.Is(err, io.EOF) || strings.Contains(m, "eof") || strings.Contains(m, "connection reset"):
		return stepErr("tls", "a porta não fala TLS: para LDAPS use a 636; na 389 use StartTLS")
	}
	return stepErr("tls", "não foi possível negociar a conexão segura (TLS) com o servidor")
}

// ------------------------------------------------------------------ conexão

const timeout = 8 * time.Second

// Conn é uma conexão autenticada com a conta de consulta.
type Conn struct {
	cfg Config
	l   *ldap.Conn
}

// Close encerra a conexão.
func (c *Conn) Close() {
	if c != nil && c.l != nil {
		c.l.Close()
	}
}

// Step é uma etapa do teste de conexão.
type Step struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// dial abre a conexão (TCP e, conforme a segurança, TLS), sem autenticar. steps recebe o andamento (pode ser nil).
func dial(ctx context.Context, cfg Config, steps *[]Step) (*ldap.Conn, error) {
	add := func(name, detail string) {
		if steps != nil {
			*steps = append(*steps, Step{Name: name, OK: true, Detail: detail})
		}
	}
	if net.ParseIP(cfg.Host) == nil {
		rctx, cancel := context.WithTimeout(ctx, timeout)
		addrs, err := net.DefaultResolver.LookupHost(rctx, cfg.Host)
		cancel()
		if err != nil {
			return nil, netErr(cfg.Host, cfg.Port, err)
		}
		add("Nome do servidor", fmt.Sprintf("%s → %s", cfg.Host, strings.Join(addrs, ", ")))
	}
	d := &net.Dialer{Timeout: timeout}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, netErr(cfg.Host, cfg.Port, err)
	}
	add("Conexão", fmt.Sprintf("porta %d aberta", cfg.Port))
	tc := &tls.Config{ServerName: cfg.Host, InsecureSkipVerify: cfg.SkipVerify, MinVersion: tls.VersionTLS12} //nolint:gosec // opção explícita da tela
	var l *ldap.Conn
	switch cfg.Security {
	case SecLDAPS:
		tconn := tls.Client(raw, tc)
		_ = tconn.SetDeadline(time.Now().Add(timeout))
		if err := tconn.HandshakeContext(ctx); err != nil {
			raw.Close()
			return nil, tlsErr(err)
		}
		_ = tconn.SetDeadline(time.Time{})
		l = ldap.NewConn(tconn, true)
		l.Start()
		add("Conexão segura", "LDAPS (TLS)"+skipNote(cfg))
	case SecStartTLS:
		l = ldap.NewConn(raw, false)
		l.Start()
		l.SetTimeout(timeout)
		if err := l.StartTLS(tc); err != nil {
			l.Close()
			if le := (*ldap.Error)(nil); errors.As(err, &le) && le.ResultCode != ldap.ErrorNetwork {
				return nil, stepErr("tls", "o servidor não aceitou o StartTLS (ele pode exigir LDAPS na 636, ou não ter certificado)")
			}
			return nil, tlsErr(err)
		}
		add("Conexão segura", "StartTLS"+skipNote(cfg))
	default:
		l = ldap.NewConn(raw, false)
		l.Start()
		add("Conexão segura", "sem criptografia: a senha trafega aberta na rede")
	}
	l.SetTimeout(timeout)
	return l, nil
}

func skipNote(cfg Config) string {
	if cfg.SkipVerify {
		return " (certificado aceito sem conferir)"
	}
	return ""
}

// bindErr traduz um erro de bind.
func bindErr(err error, who string) *Error {
	var le *ldap.Error
	if errors.As(err, &le) {
		switch le.ResultCode {
		case ldap.LDAPResultInvalidCredentials:
			return stepErr("bind", who+": "+adReason(le.Err.Error()))
		case ldap.LDAPResultStrongAuthRequired, ldap.LDAPResultConfidentialityRequired:
			return stepErr("bind", "o servidor exige conexão segura para login: use LDAPS ou StartTLS")
		case ldap.ErrorNetwork:
			return stepErr("bind", "a conexão caiu durante o login")
		}
	}
	return stepErr("bind", who+": o servidor recusou o login")
}

// Open conecta e autentica com a conta de consulta.
func Open(ctx context.Context, cfg Config) (*Conn, error) {
	return open(ctx, cfg, nil)
}

func open(ctx context.Context, cfg Config, steps *[]Step) (*Conn, error) {
	if cfg.BindPassword == "" {
		return nil, stepErr("bind", "informe a senha da conta de consulta")
	}
	l, err := dial(ctx, cfg, steps)
	if err != nil {
		return nil, err
	}
	if err := l.Bind(cfg.bindName(cfg.BindUser), cfg.BindPassword); err != nil {
		l.Close()
		return nil, bindErr(err, "conta de consulta")
	}
	if steps != nil {
		*steps = append(*steps, Step{Name: "Login da conta de consulta", OK: true, Detail: cfg.bindName(cfg.BindUser)})
	}
	return &Conn{cfg: cfg, l: l}, nil
}

// Test faz o teste completo, etapa a etapa, e devolve o andamento. err diz qual etapa falhou.
func Test(ctx context.Context, cfg Config) ([]Step, error) {
	var steps []Step
	c, err := open(ctx, cfg, &steps)
	if err != nil {
		return fail(steps, err), err
	}
	defer c.Close()
	res, err := c.l.Search(ldap.NewSearchRequest(cfg.BaseDN, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 1, 8, false,
		"(objectClass=*)", []string{"distinguishedName"}, nil))
	if err != nil || len(res.Entries) == 0 {
		e := stepErr("base", fmt.Sprintf("a base %q não foi encontrada no diretório (confira o nome do domínio)", cfg.BaseDN))
		return fail(steps, e), e
	}
	n, _ := c.countUsers()
	detail := cfg.BaseDN
	if n > 0 {
		detail += fmt.Sprintf(" · %d usuário(s) visíveis", n)
	}
	steps = append(steps, Step{Name: "Base do diretório", OK: true, Detail: detail})
	return steps, nil
}

func fail(steps []Step, err error) []Step {
	name := map[string]string{"dns": "Nome do servidor", "tcp": "Conexão", "tls": "Conexão segura", "bind": "Login da conta de consulta", "base": "Base do diretório"}
	step := "Conexão"
	var e *Error
	if errors.As(err, &e) && name[e.Step] != "" {
		step = name[e.Step]
	}
	return append(steps, Step{Name: step, OK: false, Detail: err.Error()})
}

// countUsers conta (até 1000) os usuários visíveis, só para mostrar no teste.
func (c *Conn) countUsers() (int, error) {
	res, err := c.l.Search(ldap.NewSearchRequest(c.cfg.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 1000, 8, false,
		"(&(objectCategory=person)(objectClass=user))", []string{"objectGUID"}, nil))
	if err != nil && !ldap.IsErrorWithCode(err, ldap.LDAPResultSizeLimitExceeded) {
		return 0, err
	}
	if res == nil {
		return 0, nil
	}
	return len(res.Entries), nil
}

// ------------------------------------------------------------------ objetos

// Tipos de objeto.
const (
	KindOU        = "ou"
	KindContainer = "container"
	KindGroup     = "group"
	KindUser      = "user"
)

// Entry é um objeto do diretório como a tela mostra.
type Entry struct {
	GUID     string `json:"guid"`
	DN       string `json:"dn"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Detail   string `json:"detail,omitempty"` // login (usuário) ou descrição
	Disabled bool   `json:"disabled,omitempty"`
}

var attrs = []string{"objectGUID", "objectClass", "name", "cn", "ou", "displayName", "sAMAccountName", "userPrincipalName", "description", "userAccountControl", "distinguishedName"}

func has(vals []string, v string) bool {
	for _, x := range vals {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

func toEntry(e *ldap.Entry) (Entry, bool) {
	cls := e.GetAttributeValues("objectClass")
	out := Entry{GUID: GUIDString(e.GetRawAttributeValue("objectGUID")), DN: e.DN}
	out.Name = firstOf(e.GetAttributeValue("displayName"), e.GetAttributeValue("name"), e.GetAttributeValue("cn"), e.GetAttributeValue("ou"))
	switch {
	case has(cls, "organizationalUnit"):
		out.Kind = KindOU
		out.Detail = e.GetAttributeValue("description")
	case has(cls, "group"):
		out.Kind = KindGroup
		out.Detail = e.GetAttributeValue("description")
	case has(cls, "user") && !has(cls, "computer"):
		out.Kind = KindUser
		out.Detail = firstOf(e.GetAttributeValue("sAMAccountName"), e.GetAttributeValue("userPrincipalName"))
		uac, _ := strconv.Atoi(e.GetAttributeValue("userAccountControl"))
		out.Disabled = uac&2 != 0
	case has(cls, "container") || has(cls, "builtinDomain") || has(cls, "domainDNS"):
		out.Kind = KindContainer
		out.Detail = e.GetAttributeValue("description")
	default:
		return out, false
	}
	if out.GUID == "" {
		return out, false
	}
	return out, true
}

func firstOf(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// GUIDString formata o objectGUID (16 bytes, os três primeiros campos em little-endian) como no AD.
func GUIDString(b []byte) string {
	if len(b) != 16 {
		return ""
	}
	return fmt.Sprintf("%08x-%04x-%04x-%s-%s", binary.LittleEndian.Uint32(b[0:4]), binary.LittleEndian.Uint16(b[4:6]),
		binary.LittleEndian.Uint16(b[6:8]), hex.EncodeToString(b[8:10]), hex.EncodeToString(b[10:16]))
}

// guidFilter devolve o valor escapado para buscar pelo objectGUID ("\xx\xx...").
func guidFilter(guid string) (string, error) {
	h := strings.ReplaceAll(guid, "-", "")
	raw, err := hex.DecodeString(h)
	if err != nil || len(raw) != 16 {
		return "", errors.New("identificador inválido")
	}
	// volta os três primeiros campos para little-endian
	b := make([]byte, 16)
	binary.LittleEndian.PutUint32(b[0:4], binary.BigEndian.Uint32(raw[0:4]))
	binary.LittleEndian.PutUint16(b[4:6], binary.BigEndian.Uint16(raw[4:6]))
	binary.LittleEndian.PutUint16(b[6:8], binary.BigEndian.Uint16(raw[6:8]))
	copy(b[8:], raw[8:])
	var sb strings.Builder
	for _, x := range b {
		fmt.Fprintf(&sb, "\\%02x", x)
	}
	return sb.String(), nil
}

const listFilter = "(|(objectClass=organizationalUnit)(objectClass=container)(objectClass=builtinDomain)(objectClass=group)(&(objectCategory=person)(objectClass=user)))"

// Children lista o que há diretamente dentro de dn (vazio = a base): OUs e contêineres primeiro, depois grupos e usuários.
func (c *Conn) Children(dn string) ([]Entry, bool, error) {
	if dn == "" {
		dn = c.cfg.BaseDN
	}
	if _, err := ldap.ParseDN(dn); err != nil {
		return nil, false, errors.New("caminho inválido")
	}
	const max = 1000
	res, err := c.l.SearchWithPaging(ldap.NewSearchRequest(dn, ldap.ScopeSingleLevel, ldap.NeverDerefAliases, max, 15, false,
		listFilter, attrs, nil), 500)
	truncated := false
	if err != nil {
		if !ldap.IsErrorWithCode(err, ldap.LDAPResultSizeLimitExceeded) || res == nil {
			return nil, false, searchErr(err)
		}
		truncated = true
	}
	out := make([]Entry, 0, len(res.Entries))
	for _, e := range res.Entries {
		if en, ok := toEntry(e); ok {
			out = append(out, en)
		}
	}
	sortEntries(out)
	return out, truncated, nil
}

// Search procura grupos e usuários pelo nome, login ou e-mail (até 50).
func (c *Conn) Search(q string) ([]Entry, error) {
	q = strings.TrimSpace(q)
	if len([]rune(q)) < 2 {
		return nil, errors.New("digite pelo menos 2 letras")
	}
	v := ldap.EscapeFilter(q)
	f := fmt.Sprintf("(&(|(objectClass=group)(&(objectCategory=person)(objectClass=user)))(|(cn=*%[1]s*)(displayName=*%[1]s*)(sAMAccountName=*%[1]s*)(userPrincipalName=*%[1]s*)(mail=*%[1]s*)))", v)
	res, err := c.l.Search(ldap.NewSearchRequest(c.cfg.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 50, 15, false, f, attrs, nil))
	if err != nil && (res == nil || !ldap.IsErrorWithCode(err, ldap.LDAPResultSizeLimitExceeded)) {
		return nil, searchErr(err)
	}
	out := []Entry{}
	for _, e := range res.Entries {
		if en, ok := toEntry(e); ok {
			out = append(out, en)
		}
	}
	sortEntries(out)
	return out, nil
}

// ByGUID busca um grupo ou usuário pelo objectGUID (o que a tela escolheu), para gravar a permissão com dados do servidor.
func (c *Conn) ByGUID(guid string) (*Entry, error) {
	g, err := guidFilter(guid)
	if err != nil {
		return nil, err
	}
	res, err := c.l.Search(ldap.NewSearchRequest(c.cfg.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 2, 15, false,
		"(objectGUID="+g+")", attrs, nil))
	if err != nil {
		return nil, searchErr(err)
	}
	for _, e := range res.Entries {
		if en, ok := toEntry(e); ok && (en.Kind == KindGroup || en.Kind == KindUser) {
			return &en, nil
		}
	}
	return nil, errors.New("grupo ou usuário não encontrado no diretório")
}

func searchErr(err error) error {
	var le *ldap.Error
	if errors.As(err, &le) {
		switch le.ResultCode {
		case ldap.LDAPResultNoSuchObject:
			return errors.New("esse caminho não existe mais no diretório")
		case ldap.LDAPResultInsufficientAccessRights:
			return errors.New("a conta de consulta não tem permissão para ler esse caminho")
		case ldap.LDAPResultTimeLimitExceeded, ldap.ErrorNetwork:
			return errors.New("o servidor do AD demorou demais para responder")
		}
	}
	return errors.New("não foi possível consultar o diretório")
}

func sortEntries(es []Entry) {
	rank := map[string]int{KindOU: 0, KindContainer: 1, KindGroup: 2, KindUser: 3}
	for i := 1; i < len(es); i++ {
		for j := i; j > 0; j-- {
			a, b := es[j-1], es[j]
			if rank[a.Kind] < rank[b.Kind] || (rank[a.Kind] == rank[b.Kind] && strings.ToLower(a.Name) <= strings.ToLower(b.Name)) {
				break
			}
			es[j-1], es[j] = b, a
		}
	}
}

// ------------------------------------------------------------------ login

// Identity é o usuário autenticado no AD, com os grupos de que faz parte (diretos e aninhados).
type Identity struct {
	GUID        string
	DN          string
	Login       string // sAMAccountName
	UPN         string
	DisplayName string
	FirstName   string
	LastName    string
	Mail        string
	GroupGUIDs  []string
}

// ErrNoUser: o login não existe no AD (o chamador trata como "usuário ou senha incorretos").
var ErrNoUser = errors.New("usuário não encontrado no AD")

// SplitLogin separa o que a pessoa digitou ("usuario", "DOMINIO\usuario" ou "usuario@dominio") e devolve o login e
// o domínio informado (vazio se não veio).
func SplitLogin(s string) (user, domain string) {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "\\"); i >= 0 {
		return s[i+1:], s[:i]
	}
	if i := strings.LastIndex(s, "@"); i >= 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

// userFilter monta a busca do usuário pelo que a pessoa digitou: o login (sAMAccountName, sem o domínio) ou, em
// "usuario@dominio", também o UPN completo. O domínio de "DOMINIO\usuario" não é conferido: há um domínio só, e o
// nome NetBIOS dele pode ser diferente do nome DNS.
func userFilter(cfg Config, login string) (string, bool) {
	user, dom := SplitLogin(login)
	if user == "" || len(user) > 256 || strings.ContainsAny(user, "\x00") {
		return "", false
	}
	u := ldap.EscapeFilter(user)
	upn := u + "@" + ldap.EscapeFilter(cfg.Domain)
	if dom != "" && strings.Contains(login, "@") {
		upn = ldap.EscapeFilter(strings.TrimSpace(login))
	}
	return fmt.Sprintf("(&(objectCategory=person)(objectClass=user)(|(sAMAccountName=%s)(userPrincipalName=%s)))", u, upn), true
}

// Profile busca no AD, com a conta de consulta, o nome e o e-mail de um usuário pelo login ou UPN (sem senha). Serve
// para completar o login federado (AD FS, Entra ID) quando o provedor não manda essas declarações.
func Profile(ctx context.Context, cfg Config, login string) (*Identity, error) {
	f, ok := userFilter(cfg, login)
	if !ok {
		return nil, ErrNoUser
	}
	c, err := Open(ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	res, err := c.l.Search(ldap.NewSearchRequest(cfg.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 2, 10, false, f,
		[]string{"sAMAccountName", "userPrincipalName", "displayName", "givenName", "sn", "mail"}, nil))
	if err != nil {
		return nil, searchErr(err)
	}
	if len(res.Entries) != 1 {
		return nil, ErrNoUser
	}
	e := res.Entries[0]
	return &Identity{DN: e.DN, Login: strings.ToLower(e.GetAttributeValue("sAMAccountName")), UPN: e.GetAttributeValue("userPrincipalName"),
		DisplayName: e.GetAttributeValue("displayName"), FirstName: e.GetAttributeValue("givenName"), LastName: e.GetAttributeValue("sn"),
		Mail: e.GetAttributeValue("mail")}, nil
}

// Authenticate confere login e senha no AD: acha o usuário com a conta de consulta, confere se está ativo, entra com a
// senha dele e lê os grupos (inclusive os aninhados, pela regra LDAP_MATCHING_RULE_IN_CHAIN).
func Authenticate(ctx context.Context, cfg Config, login, password string) (*Identity, error) {
	if password == "" {
		return nil, ErrNoUser // bind com senha vazia seria anônimo: nunca aceitar
	}
	f, ok := userFilter(cfg, login)
	if !ok {
		return nil, ErrNoUser
	}
	c, err := Open(ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	res, err := c.l.Search(ldap.NewSearchRequest(cfg.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 2, 15, false, f,
		[]string{"objectGUID", "sAMAccountName", "userPrincipalName", "displayName", "givenName", "sn", "mail", "userAccountControl"}, nil))
	if err != nil {
		return nil, searchErr(err)
	}
	if len(res.Entries) != 1 {
		return nil, ErrNoUser
	}
	e := res.Entries[0]
	uac, _ := strconv.Atoi(e.GetAttributeValue("userAccountControl"))
	if uac&2 != 0 {
		return nil, &Error{Step: "bind", Msg: "a conta está desativada no AD"}
	}
	id := &Identity{GUID: GUIDString(e.GetRawAttributeValue("objectGUID")), DN: e.DN, Login: strings.ToLower(e.GetAttributeValue("sAMAccountName")),
		UPN: e.GetAttributeValue("userPrincipalName"), DisplayName: e.GetAttributeValue("displayName"), FirstName: e.GetAttributeValue("givenName"),
		LastName: e.GetAttributeValue("sn"), Mail: e.GetAttributeValue("mail")}
	if id.GUID == "" || id.Login == "" {
		return nil, ErrNoUser
	}
	// confere a senha entrando com o próprio usuário (numa conexão separada: a de consulta segue com os privilégios dela)
	ul, err := dial(ctx, cfg, nil)
	if err != nil {
		return nil, err
	}
	err = ul.Bind(e.DN, password)
	ul.Close()
	if err != nil {
		return nil, bindErr(err, "login")
	}
	groups, err := c.groupsOf(e.DN)
	if err != nil {
		return nil, err
	}
	id.GroupGUIDs = groups
	return id, nil
}

// Membership lê os grupos (diretos e aninhados) de um usuário, sem senha: usado para conferir o acesso pela tela.
func (c *Conn) Membership(login string) (*Identity, error) {
	f, ok := userFilter(c.cfg, login)
	if !ok {
		return nil, ErrNoUser
	}
	res, err := c.l.Search(ldap.NewSearchRequest(c.cfg.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 2, 15, false, f,
		[]string{"objectGUID", "sAMAccountName", "displayName", "userAccountControl"}, nil))
	if err != nil {
		return nil, searchErr(err)
	}
	if len(res.Entries) != 1 {
		return nil, ErrNoUser
	}
	e := res.Entries[0]
	id := &Identity{GUID: GUIDString(e.GetRawAttributeValue("objectGUID")), DN: e.DN, Login: strings.ToLower(e.GetAttributeValue("sAMAccountName")), DisplayName: e.GetAttributeValue("displayName")}
	uac, _ := strconv.Atoi(e.GetAttributeValue("userAccountControl"))
	if uac&2 != 0 {
		return id, &Error{Step: "bind", Msg: "a conta está desativada no AD"}
	}
	g, err := c.groupsOf(e.DN)
	id.GroupGUIDs = g
	return id, err
}

// groupsOf devolve os objectGUID de todos os grupos de que o DN faz parte, inclusive por grupos aninhados.
func (c *Conn) groupsOf(dn string) ([]string, error) {
	f := "(&(objectClass=group)(member:1.2.840.113556.1.4.1941:=" + ldap.EscapeFilter(dn) + "))"
	res, err := c.l.SearchWithPaging(ldap.NewSearchRequest(c.cfg.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 15, false, f,
		[]string{"objectGUID"}, nil), 500)
	if err != nil {
		return nil, searchErr(err)
	}
	out := make([]string, 0, len(res.Entries))
	for _, e := range res.Entries {
		if g := GUIDString(e.GetRawAttributeValue("objectGUID")); g != "" {
			out = append(out, g)
		}
	}
	return out, nil
}
