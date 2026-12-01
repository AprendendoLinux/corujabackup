package httpapi

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/AprendendoLinux/corujabackup/internal/directory"
)

// fakeDir é um AD falso: usuários (login → senha, guid, grupos) e objetos para a árvore.
type fakeDir struct {
	down    bool
	users   map[string]fakeADUser
	objects map[string]directory.Entry // por guid
	lastCfg directory.Config
}

type fakeADUser struct {
	pass, guid string
	groups     []string
	disabled   bool
}

func (f *fakeDir) Test(_ context.Context, cfg directory.Config) ([]directory.Step, error) {
	f.lastCfg = cfg
	if f.down {
		e := &directory.Error{Step: "tcp", Msg: "o servidor não respondeu"}
		return []directory.Step{{Name: "Conexão", OK: false, Detail: e.Msg}}, e
	}
	if cfg.BindPassword != "consulta-ok" {
		e := &directory.Error{Step: "bind", Msg: "conta de consulta: usuário ou senha incorretos"}
		return []directory.Step{{Name: "Conexão", OK: true}, {Name: "Login da conta de consulta", OK: false, Detail: e.Msg}}, e
	}
	return []directory.Step{{Name: "Conexão", OK: true}, {Name: "Login da conta de consulta", OK: true}, {Name: "Base do diretório", OK: true}}, nil
}

func (f *fakeDir) Authenticate(_ context.Context, _ directory.Config, login, password string) (*directory.Identity, error) {
	if f.down {
		return nil, &directory.Error{Step: "tcp", Msg: "o servidor não respondeu"}
	}
	user, _ := directory.SplitLogin(login)
	u, ok := f.users[strings.ToLower(user)]
	if !ok || password == "" {
		return nil, directory.ErrNoUser
	}
	if u.disabled {
		return nil, &directory.Error{Step: "bind", Msg: "a conta está desativada no AD"}
	}
	if u.pass != password {
		return nil, &directory.Error{Step: "bind", Msg: "login: usuário ou senha incorretos"}
	}
	return &directory.Identity{GUID: u.guid, Login: strings.ToLower(user), FirstName: "Nome", LastName: strings.ToUpper(user), GroupGUIDs: u.groups}, nil
}

func (f *fakeDir) Open(_ context.Context, cfg directory.Config) (DirConn, error) {
	if f.down {
		return nil, &directory.Error{Step: "tcp", Msg: "o servidor não respondeu"}
	}
	return fakeConn{f}, nil
}

type fakeConn struct{ f *fakeDir }

func (c fakeConn) Children(dn string) ([]directory.Entry, bool, error) {
	out := []directory.Entry{}
	for _, e := range c.f.objects {
		out = append(out, e)
	}
	return out, false, nil
}
func (c fakeConn) Search(q string) ([]directory.Entry, error) {
	out := []directory.Entry{}
	for _, e := range c.f.objects {
		if strings.Contains(strings.ToLower(e.Name), strings.ToLower(q)) {
			out = append(out, e)
		}
	}
	return out, nil
}
func (c fakeConn) ByGUID(guid string) (*directory.Entry, error) {
	if e, ok := c.f.objects[guid]; ok {
		return &e, nil
	}
	return nil, errors.New("grupo ou usuário não encontrado no diretório")
}
func (c fakeConn) Membership(login string) (*directory.Identity, error) {
	u, ok := c.f.users[strings.ToLower(login)]
	if !ok {
		return nil, directory.ErrNoUser
	}
	return &directory.Identity{GUID: u.guid, Login: login, GroupGUIDs: u.groups}, nil
}
func (c fakeConn) Close() {}

const (
	gTI     = "11111111-1111-1111-1111-111111111111"
	gAdmins = "22222222-2222-2222-2222-222222222222"
	uAna    = "33333333-3333-3333-3333-333333333333"
	uBeto   = "44444444-4444-4444-4444-444444444444"
	uDupe   = "55555555-5555-5555-5555-555555555555"
)

func newFakeDir() *fakeDir {
	return &fakeDir{
		users: map[string]fakeADUser{
			"ana":     {pass: "senha-ana", guid: uAna, groups: []string{gTI}},
			"beto":    {pass: "senha-beto", guid: uBeto},
			"dupe":    {pass: "senha-dupe", guid: uDupe, groups: []string{gTI}},
			"inativo": {pass: "x", guid: "66666666-6666-6666-6666-666666666666", disabled: true},
		},
		objects: map[string]directory.Entry{
			gTI:     {GUID: gTI, Kind: directory.KindGroup, Name: "TI", DN: "CN=TI,OU=Grupos,DC=empresa,DC=local"},
			gAdmins: {GUID: gAdmins, Kind: directory.KindGroup, Name: "Admins Backup", DN: "CN=Admins Backup,OU=Grupos,DC=empresa,DC=local"},
			uAna:    {GUID: uAna, Kind: directory.KindUser, Name: "Ana", DN: "CN=Ana,OU=Pessoas,DC=empresa,DC=local"},
		},
	}
}

var adCfg = map[string]any{"enabled": true, "host": "dc1.empresa.local", "security": "ldaps", "domain": "empresa.local", "bind_user": "svc-coruja", "bind_password": "consulta-ok"}

func TestActiveDirectoryConfiguracaoEPermissoes(t *testing.T) {
	e := newEnv(t)
	fd := newFakeDir()
	e.api.Dir = fd
	adm := setupAdmin(e)

	// ainda não configurado: padrão LDAPS 636; navegação pede para salvar antes
	if m := adm.mustOK("GET", "/api/ad/config", nil); m["configured"] != false || m["port"] != float64(636) || m["security"] != "ldaps" {
		t.Fatalf("padrão: %v", m)
	}
	if code, _ := adm.do("GET", "/api/ad/tree", nil); code != 409 {
		t.Fatalf("navegar sem configurar: %d", code)
	}
	// validação
	for _, bad := range []map[string]any{{"host": "", "domain": "empresa.local", "bind_user": "x"}, {"host": "dc1", "domain": "empresa", "bind_user": "x"}, {"host": "dc1", "domain": "empresa.local", "bind_user": ""}, {"host": "dc1", "domain": "empresa.local", "bind_user": "x", "security": "ssl3"}} {
		if code, _ := adm.do("PUT", "/api/ad/config", bad); code != 400 {
			t.Errorf("%v deveria ser recusado: %d", bad, code)
		}
	}
	// teste antes de salvar: senha errada e servidor fora do ar dizem qual etapa falhou
	bad := map[string]any{"host": "dc1.empresa.local", "domain": "empresa.local", "bind_user": "svc", "bind_password": "errada"}
	if m := adm.mustOK("POST", "/api/ad/test", bad); m["ok"] != false || !strings.Contains(stepsText(m), "senha incorretos") {
		t.Fatalf("teste com senha errada: %v", m)
	}
	m := adm.mustOK("POST", "/api/ad/test", adCfg)
	if m["ok"] != true || fd.lastCfg.Port != 636 || fd.lastCfg.BaseDN != "DC=empresa,DC=local" {
		t.Fatalf("teste: %v %+v", m, fd.lastCfg)
	}
	adm.mustOK("PUT", "/api/ad/config", adCfg)
	got := adm.mustOK("GET", "/api/ad/config", nil)
	if got["has_password"] != true || got["bind_password"] != nil || got["base_dn"] != "DC=empresa,DC=local" {
		t.Fatalf("a senha nunca volta para a tela: %v", got)
	}
	raw, _ := e.api.Store.GetSettings(context.Background(), keyAD)
	if strings.Contains(raw[keyAD], "consulta-ok") || strings.Contains(raw[keyAD], "svc-coruja") {
		t.Fatal("a configuração do AD fica cifrada no banco")
	}
	// salvar de novo com a senha vazia mantém a gravada (e o teste usa a gravada)
	keep := map[string]any{"enabled": true, "host": "dc1.empresa.local", "security": "starttls", "domain": "empresa.local", "bind_user": "svc-coruja"}
	if m := adm.mustOK("POST", "/api/ad/test", keep); m["ok"] != true || fd.lastCfg.Port != 389 {
		t.Fatalf("senha vazia usa a gravada: %v %+v", m, fd.lastCfg)
	}
	adm.mustOK("PUT", "/api/ad/config", keep)
	if cfg, _, _ := e.api.adConfig(context.Background()); cfg.BindPassword != "consulta-ok" || cfg.Security != "starttls" {
		t.Fatalf("senha mantida: %+v", cfg)
	}

	// árvore, busca e permissões (os dados do objeto vêm do AD, não da tela)
	if tr := adm.mustOK("GET", "/api/ad/tree", nil); len(tr["entries"].([]any)) != 3 || tr["base"] != "DC=empresa,DC=local" {
		t.Fatalf("árvore: %v", tr)
	}
	if s := adm.mustOK("GET", "/api/ad/search?q=admins", nil); len(s["entries"].([]any)) != 1 {
		t.Fatalf("busca: %v", s)
	}
	if code, _ := adm.do("POST", "/api/ad/mappings", map[string]any{"guid": gTI, "role": "dono"}); code != 400 {
		t.Fatalf("perfil inválido: %d", code)
	}
	if code, _ := adm.do("POST", "/api/ad/mappings", map[string]any{"guid": "99999999-9999-9999-9999-999999999999", "role": "viewer"}); code != 404 {
		t.Fatalf("objeto que não existe: %d", code)
	}
	ti := adm.mustOK("POST", "/api/ad/mappings", map[string]any{"guid": gTI, "role": "operator"})["id"].(float64)
	adm.mustOK("POST", "/api/ad/mappings", map[string]any{"guid": gAdmins, "role": "admin"})
	ms := adm.mustOK("GET", "/api/ad/mappings", nil)["mappings"].([]any)
	if len(ms) != 2 || ms[0].(map[string]any)["role"] != "admin" || ms[1].(map[string]any)["name"] != "TI" {
		t.Fatalf("permissões: %v", ms)
	}
	// conferir o acesso de um login sem a senha
	if c := adm.mustOK("POST", "/api/ad/check", map[string]any{"login": "ana"}); c["role"] != "operator" || len(c["matched"].([]any)) != 1 {
		t.Fatalf("conferir acesso: %v", c)
	}
	if c := adm.mustOK("POST", "/api/ad/check", map[string]any{"login": "beto"}); c["role"] != "" {
		t.Fatalf("sem permissão: %v", c)
	}
	adm.mustOK("PATCH", "/api/ad/mappings/"+itoa(int(ti)), map[string]any{"role": "viewer"})
	if c := adm.mustOK("POST", "/api/ad/check", map[string]any{"login": "ana"}); c["role"] != "viewer" {
		t.Fatalf("perfil trocado: %v", c)
	}

	// só administradores
	adm.mustOK("POST", "/api/users", map[string]string{"username": "oper-ad", "password": pw, "role": "operator"})
	op := e.client()
	op.mustOK("POST", "/api/login", map[string]string{"username": "oper-ad", "password": pw})
	for _, p := range []string{"/api/ad/config", "/api/ad/mappings", "/api/ad/tree"} {
		if code, _ := op.do("GET", p, nil); code != 403 {
			t.Errorf("operador em %s: %d", p, code)
		}
	}
}

func stepsText(m map[string]any) string {
	var sb strings.Builder
	for _, s := range m["steps"].([]any) {
		sb.WriteString(s.(map[string]any)["detail"].(string) + "\n")
	}
	return sb.String()
}

func TestLoginPeloActiveDirectory(t *testing.T) {
	e := newEnv(t)
	fd := newFakeDir()
	e.api.Dir = fd
	adm := setupAdmin(e)
	adm.mustOK("POST", "/api/users", map[string]string{"username": "dupe", "password": pw, "role": "viewer"}) // local com o mesmo login de um do AD
	cfg := map[string]any{}
	for k, v := range adCfg {
		cfg[k] = v
	}
	cfg["enabled"] = false
	adm.mustOK("PUT", "/api/ad/config", cfg)
	adm.mustOK("POST", "/api/ad/mappings", map[string]any{"guid": gTI, "role": "operator"})

	login := func(user, pass string) (int, map[string]any, *client) {
		c := e.client()
		code, m := c.do("POST", "/api/login", map[string]string{"username": user, "password": pass})
		return code, m, c
	}
	// AD desligado: usuário do AD não entra
	if code, _, _ := login("ana", "senha-ana"); code != 401 {
		t.Fatalf("AD desligado: %d", code)
	}
	cfg["enabled"] = true
	adm.mustOK("PUT", "/api/ad/config", cfg)

	// login pelo AD, nos três formatos: cria o usuário com o perfil da permissão do grupo
	for _, l := range []string{"ana", "EMPRESA\\ana", "ana@empresa.local"} {
		code, m, c := login(l, "senha-ana")
		if code != 200 || m["needs_2fa"] != false {
			t.Fatalf("login %q: %d %v", l, code, m)
		}
		me := c.mustOK("GET", "/api/me", nil)["user"].(map[string]any)
		if me["username"] != "ana" || me["role"] != "operator" || me["source"] != "ad" || me["last_name"] != "ANA" {
			t.Fatalf("usuário do AD: %v", me)
		}
	}
	// o maior perfil vale: ana também passa a ser administradora pelo usuário dela
	adm.mustOK("POST", "/api/ad/mappings", map[string]any{"guid": uAna, "role": "admin"})
	_, _, c := login("ana", "senha-ana")
	if me := c.mustOK("GET", "/api/me", nil)["user"].(map[string]any); me["role"] != "admin" {
		t.Fatalf("maior perfil: %v", me)
	}
	// mudar as permissões encerra as sessões de quem entrou pelo AD
	adm.mustOK("POST", "/api/ad/mappings", map[string]any{"guid": gAdmins, "role": "viewer"})
	if code, _ := c.do("GET", "/api/me", nil); code != 401 {
		t.Fatalf("sessão do AD encerrada ao mudar permissões: %d", code)
	}
	if code, _ := adm.do("GET", "/api/me", nil); code != 200 {
		t.Fatalf("a sessão do administrador local continua: %d", code)
	}

	// quem mexe nas permissões, tendo entrado pelo AD, não perde a própria sessão; o perfil dele é conferido na hora
	_, _, c = login("ana", "senha-ana") // administradora pelo usuário dela
	m := c.mustOK("POST", "/api/ad/mappings", map[string]any{"guid": gAdmins, "role": "operator"})
	if me := c.mustOK("GET", "/api/me", nil)["user"].(map[string]any); me["role"] != "admin" {
		t.Fatalf("administradora do AD depois de mudar uma permissão: %v", me)
	}
	c.mustOK("PATCH", "/api/ad/mappings/"+jsonNum(m["id"].(float64)), map[string]any{"role": "viewer"})
	ms := c.mustOK("GET", "/api/ad/mappings", nil)["mappings"].([]any)
	var ownID float64
	for _, x := range ms {
		if x.(map[string]any)["guid"] == uAna {
			ownID = x.(map[string]any)["id"].(float64)
		}
	}
	// tirar a própria permissão de administradora: o perfil cai na hora para o do grupo (operadora), sem desconectar
	c.mustOK("DELETE", "/api/ad/mappings/"+jsonNum(ownID), nil)
	if me := c.mustOK("GET", "/api/me", nil)["user"].(map[string]any); me["role"] != "operator" {
		t.Fatalf("perfil recalculado ao tirar a própria permissão: %v", me)
	}
	adm.mustOK("POST", "/api/ad/mappings", map[string]any{"guid": uAna, "role": "admin"})

	// senha errada, sem permissão, conta desativada, AD fora do ar
	if code, m, _ := login("ana", "errada"); code != 401 || m["error"] != loginFailMsg {
		t.Fatalf("senha errada: %d %v", code, m)
	}
	if code, m, _ := login("beto", "senha-beto"); code != 403 || !strings.Contains(m["error"].(string), "não tem acesso") {
		t.Fatalf("sem permissão: %d %v", code, m)
	}
	if code, m, _ := login("inativo", "x"); code != 401 || !strings.Contains(m["error"].(string), "desativada") {
		t.Fatalf("conta desativada no AD: %d %v", code, m)
	}
	if code, _, _ := login("ninguem", "x"); code != 401 {
		t.Fatalf("não existe: %d", code)
	}
	fd.down = true
	if code, m, _ := login("ana", "senha-ana"); code != 503 || !strings.Contains(m["error"].(string), "usuário local") {
		t.Fatalf("AD fora do ar: %d %v", code, m)
	}
	if code, _ := e.client().do("POST", "/api/login", map[string]string{"username": "admin", "password": pw}); code != 200 {
		t.Fatalf("o administrador local entra mesmo com o AD fora: %d", code)
	}
	fd.down = false

	// o usuário local tem prioridade; o do AD com o mesmo login é recusado com o motivo
	if code, _, _ := login("dupe", pw); code != 200 {
		t.Fatalf("local com o mesmo login: %d", code)
	}
	if code, m, _ := login("EMPRESA\\dupe", "senha-dupe"); code != 409 || !strings.Contains(m["error"].(string), "usuário local") {
		t.Fatalf("conflito com local: %d %v", code, m)
	}

	// o usuário do AD não troca senha nem nome aqui; o administrador não muda o perfil nem a senha dele
	_, _, c = login("ana", "senha-ana")
	if code, _ := c.do("POST", "/api/me/password", map[string]string{"current": "senha-ana", "new": "Outra-senha-forte-1"}); code != 409 {
		t.Fatalf("troca de senha do AD: %d", code)
	}
	var anaID float64
	for _, u := range adm.mustOK("GET", "/api/users", nil)["users"].([]any) {
		if u.(map[string]any)["username"] == "ana" {
			anaID = u.(map[string]any)["id"].(float64)
		}
	}
	for _, body := range []map[string]any{{"role": "viewer"}, {"new_password": "Outra-senha-forte-1"}, {"first_name": "Outro"}} {
		if code, _ := adm.do("PATCH", "/api/users/"+itoa(int(anaID)), body); code != 409 {
			t.Errorf("admin mudando %v de usuário do AD: %d", body, code)
		}
	}
	// bloquear no Coruja vale mesmo com o AD liberando
	adm.mustOK("PATCH", "/api/users/"+itoa(int(anaID)), map[string]any{"disabled": true})
	if code, _, _ := login("ana", "senha-ana"); code != 401 {
		t.Fatalf("bloqueado no Coruja: %d", code)
	}
	// um administrador do AD não substitui o último administrador local (porta de emergência)
	var admID float64
	for _, u := range adm.mustOK("GET", "/api/users", nil)["users"].([]any) {
		if u.(map[string]any)["username"] == "admin" {
			admID = u.(map[string]any)["id"].(float64)
		}
	}
	adm.mustOK("PATCH", "/api/users/"+itoa(int(anaID)), map[string]any{"disabled": false})
	if code, _ := adm.do("PATCH", "/api/users/"+itoa(int(admID)), map[string]any{"role": "operator"}); code != 409 {
		t.Fatalf("último administrador local: %d", code)
	}
}
