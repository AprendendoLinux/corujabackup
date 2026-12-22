package httpapi

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/AprendendoLinux/corujabackup/internal/auth"
	"github.com/AprendendoLinux/corujabackup/internal/enroll"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Equipes (0.0.87): duas equipes, "Azul" e "Verde", cada uma com um agente, um job, uma execução, uma restauração e
// um storage, e um storage compartilhado. Um operador da Azul não pode ver nem tocar nada da Verde por nenhuma rota.

type teamsFixture struct {
	e                         *env
	adm, azul, nada, todos    *client
	azulTeam, verdeTeam       int64
	agAzul, agVerde           *store.Agent
	jobAzul, jobVerde         int64
	runAzul, runVerde         int64
	resAzul, resVerde         int64
	nasAzul, nasVerde, nasAll int64
	tokVerde                  int64
	chVerde, sndVerde         int64 // destinatário e remetente da Verde (0.0.90)
}

func loginAs(t *testing.T, e *env, adm *client, user, role string) (*client, int64) {
	t.Helper()
	m := adm.mustOK("POST", "/api/users", map[string]string{"username": user, "password": pw, "role": role})
	id := int64(m["id"].(float64))
	c := e.client()
	c.mustOK("POST", "/api/login", map[string]string{"username": user, "password": pw})
	return c, id
}

func newTeamsFixture(t *testing.T) *teamsFixture {
	t.Helper()
	e := newEnv(t)
	ctx := context.Background()
	f := &teamsFixture{e: e, adm: setupAdmin(e)}
	f.agAzul, f.agVerde = newAgent(t, e, "azul-srv"), newAgent(t, e, "verde-srv")
	f.nasAzul, f.nasVerde, f.nasAll = addCloud(t, e, "nas-azul", "ok"), addCloud(t, e, "nas-verde", "ok"), addCloud(t, e, "nas-compartilhado", "ok")
	mkJob := func(name string, agent, cloud int64) int64 {
		j := &store.Job{Name: name, AgentID: agent, Kind: "files", Enabled: true, Cron: "10 0 * * *", Timezone: "America/Sao_Paulo", Paths: []string{"/srv"}, Keep: 3, CloudAccountID: &cloud}
		id, err := e.api.Store.CreateJob(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	f.jobAzul, f.jobVerde = mkJob("job-azul", f.agAzul.ID, f.nasAzul), mkJob("job-verde", f.agVerde.ID, f.nasVerde)
	mkRun := func(job, agent int64, uid string) int64 {
		if err := e.api.Store.CreateQueuedRun(ctx, uid, job, agent); err != nil {
			t.Fatal(err)
		}
		r, err := e.api.Store.RunByUID(ctx, uid)
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	f.runAzul, f.runVerde = mkRun(f.jobAzul, f.agAzul.ID, "run-azul"), mkRun(f.jobVerde, f.agVerde.ID, "run-verde")
	mkRestore := func(run, job int64, a *store.Agent, uid, jobName string) int64 {
		x := &store.Restore{UID: uid, Kind: store.RestoreFiles, RunID: run, JobID: job, JobName: jobName, JobKind: "files", SourceAgentID: a.ID, SourceAgentName: a.Name, AgentID: a.ID, AgentName: a.Name, UserID: 1, Username: "admin", What: uid, Destination: "pasta", Status: "running"}
		if err := e.api.Store.CreateRestore(ctx, x); err != nil {
			t.Fatal(err)
		}
		return x.ID
	}
	f.resAzul, f.resVerde = mkRestore(f.runAzul, f.jobAzul, f.agAzul, "res-azul", "job-azul"), mkRestore(f.runVerde, f.jobVerde, f.agVerde, "res-verde", "job-verde")

	m := f.adm.mustOK("POST", "/api/teams", map[string]any{"name": "Azul", "agent_ids": []int64{f.agAzul.ID}, "cloud_ids": []int64{f.nasAzul, f.nasAll}, "member_ids": []int64{}})
	f.azulTeam = int64(m["id"].(float64))
	m = f.adm.mustOK("POST", "/api/teams", map[string]any{"name": "Verde", "agent_ids": []int64{f.agVerde.ID}, "cloud_ids": []int64{f.nasVerde}, "member_ids": []int64{}})
	f.verdeTeam = int64(m["id"].(float64))

	var azulID, nadaID int64
	f.azul, azulID = loginAs(t, e, f.adm, "ana", "operator")
	f.nada, nadaID = loginAs(t, e, f.adm, "zeca", "viewer")
	f.todos, _ = loginAs(t, e, f.adm, "rita", "viewer")
	f.adm.mustOK("PUT", "/api/users/"+itoa(int(azulID))+"/teams", map[string]any{"all_teams": false, "team_ids": []int64{f.azulTeam}})
	f.adm.mustOK("PUT", "/api/users/"+itoa(int(nadaID))+"/teams", map[string]any{"all_teams": false, "team_ids": []int64{}})

	// um token pendente da Verde (criado pelo administrador)
	f.adm.mustOK("POST", "/api/agents/tokens", map[string]any{"name": "verde-novo", "address": "10.0.0.9:23847", "team_id": f.verdeTeam})
	if err := e.api.DB.QueryRow("SELECT id FROM enrollment_tokens WHERE name='verde-novo'").Scan(&f.tokVerde); err != nil {
		t.Fatal(err)
	}
	// um destinatário e um remetente da Verde (0.0.90)
	f.chVerde = int64(f.adm.mustOK("POST", "/api/notifications/channels", map[string]any{"name": "TI da Verde", "emails": []string{"ti@verde.example"}, "team_id": f.verdeTeam})["id"].(float64))
	sealed, _ := e.api.Box.Seal(`{"token":"123456:verde"}`)
	var err error
	if f.sndVerde, err = e.api.Store.CreateSenderIn(context.Background(), f.verdeTeam, "telegram", "Bot da Verde", sealed); err != nil {
		t.Fatal(err)
	}
	return f
}

// routeRE lê as rotas registradas em httpapi.go: método, caminho, papel mínimo e o guarda (se houver).
var routeRE = regexp.MustCompile(`mux\.HandleFunc\("(GET|POST|PUT|PATCH|DELETE) ([^"]+)", s\.authed\((role\w+), (?:s\.guard\((res\w+), )?s\.\w+\)`)

// Rotas com item no caminho que não precisam do guarda: o item é do próprio usuário (ou só a foto de um usuário).
var noGuardOK = map[string]bool{"GET /api/users/{id}/avatar": true, "DELETE /api/me/sessions/{id}": true, "GET /api/downloads/{token}": true}

func TestEquipesNenhumaRotaVazaOutraEquipe(t *testing.T) {
	f := newTeamsFixture(t)
	src, err := os.ReadFile("httpapi.go")
	if err != nil {
		t.Fatal(err)
	}
	foreign := map[string]int64{"resAgent": f.agVerde.ID, "resJob": f.jobVerde, "resRun": f.runVerde, "resRestore": f.resVerde, "resCloud": f.nasVerde, "resToken": f.tokVerde,
		"resChannel": f.chVerde, "resSender": f.sndVerde}
	n := 0
	for _, m := range routeRE.FindAllStringSubmatch(string(src), -1) {
		method, path, role, guard := m[1], m[2], m[3], m[4]
		if role == "roleAdmin" || !strings.Contains(path, "{") {
			continue
		}
		key := method + " " + path
		if guard == "" {
			if !noGuardOK[key] {
				t.Errorf("rota de operador/leitor sem guarda de equipe: %s", key)
			}
			continue
		}
		id, ok := foreign[guard]
		if !ok {
			t.Fatalf("guarda desconhecido %s em %s", guard, key)
		}
		p := strings.Replace(path, "{id}", itoa(int(id)), 1)
		p = regexp.MustCompile(`\{\w+\}`).ReplaceAllString(p, "1")
		code, body := f.azul.do(method, p, map[string]any{})
		if code != 404 {
			t.Errorf("%s (item da outra equipe) => %d %v; esperado 404", key, code, body)
		}
		n++
	}
	if n < 30 {
		t.Fatalf("poucas rotas com guarda conferidas (%d): a leitura do httpapi.go mudou?", n)
	}
}

func getRaw(t *testing.T, c *client, path string) string {
	t.Helper()
	code, b, _ := c.raw("GET", path, nil, "")
	if code != 200 {
		t.Fatalf("GET %s => %d %s", path, code, b)
	}
	return string(b)
}

func TestEquipesListasMostramSoAEquipe(t *testing.T) {
	f := newTeamsFixture(t)
	lists := []string{"/api/agents", "/api/jobs", "/api/runs", "/api/runs?agent_id=" + itoa(int(f.agVerde.ID)), "/api/runs?job_id=" + itoa(int(f.jobVerde)),
		"/api/clouds", "/api/restores", "/api/restores?active=1", "/api/restores?agent=" + itoa(int(f.agVerde.ID)), "/api/stats", "/api/dashboard", "/api/teams", "/api/me"}
	for _, p := range lists {
		b := getRaw(t, f.azul, p)
		for _, bad := range []string{"verde-srv", "job-verde", "nas-verde", "res-verde", "Verde", "verde-novo"} {
			if strings.Contains(b, bad) {
				t.Errorf("GET %s mostra %q, da outra equipe: %s", p, bad, b)
			}
		}
	}
	for p, want := range map[string][]string{"/api/agents": {"azul-srv"}, "/api/jobs": {"job-azul"}, "/api/clouds": {"nas-azul", "nas-compartilhado"}, "/api/restores": {"res-azul"}, "/api/dashboard": {"job-azul"}, "/api/me": {`"teams":["Azul"]`}} {
		b := getRaw(t, f.azul, p)
		for _, w := range want {
			if !strings.Contains(b, w) {
				t.Errorf("GET %s deveria mostrar %q: %s", p, w, b)
			}
		}
	}
	// quem não é administrador não vê as equipes dos storages
	var cl struct {
		Accounts []struct {
			Name    string  `json:"name"`
			Jobs    int     `json:"jobs"`
			TeamIDs []int64 `json:"team_ids"`
		} `json:"accounts"`
	}
	_ = json.Unmarshal([]byte(getRaw(t, f.azul, "/api/clouds")), &cl)
	for _, a := range cl.Accounts {
		if len(a.TeamIDs) != 0 {
			t.Errorf("storage %s mostra as equipes a quem não é administrador: %v", a.Name, a.TeamIDs)
		}
	}
	// sem equipe nenhuma: nada
	for _, p := range []string{"/api/agents", "/api/jobs", "/api/runs", "/api/clouds", "/api/restores", "/api/dashboard"} {
		b := getRaw(t, f.nada, p)
		for _, bad := range []string{"azul-srv", "verde-srv", "job-azul", "job-verde", "nas-", "res-"} {
			if strings.Contains(b, bad) {
				t.Errorf("usuário sem equipe vê %q em %s", bad, p)
			}
		}
	}
	if code, _ := f.nada.do("GET", "/api/reports/daily.pdf", nil); code != 403 && code != 404 {
		t.Errorf("relatório para quem não tem equipe: %d", code)
	}
	// "todas as equipes" (o padrão) e o administrador veem tudo
	for _, c := range []*client{f.todos, f.adm} {
		b := getRaw(t, c, "/api/jobs")
		if !strings.Contains(b, "job-azul") || !strings.Contains(b, "job-verde") {
			t.Errorf("quem enxerga todas as equipes deveria ver os dois jobs: %s", b)
		}
	}
	// o administrador vê as equipes de cada storage
	if b := getRaw(t, f.adm, "/api/clouds"); !strings.Contains(b, `"team_ids":[`+itoa(int(f.azulTeam))) {
		t.Errorf("o administrador deveria ver as equipes dos storages: %s", b)
	}
}

func TestEquipesReferenciasNoCorpo(t *testing.T) {
	f := newTeamsFixture(t)
	job := func(agent, cloud int64) map[string]any {
		return map[string]any{"name": "novo", "agent_id": agent, "paths": []string{"/etc"}, "cron": "10 0 * * *", "keep": 3, "cloud_account_id": cloud, "cloud_folder": "x"}
	}
	if code, m := f.azul.do("POST", "/api/jobs", job(f.agVerde.ID, f.nasAzul)); code != 404 {
		t.Errorf("job num agente da outra equipe: %d %v", code, m)
	}
	if code, m := f.azul.do("POST", "/api/jobs", job(f.agAzul.ID, f.nasVerde)); code != 404 {
		t.Errorf("job num storage da outra equipe: %d %v", code, m)
	}
	if code, m := f.azul.do("PATCH", "/api/jobs/"+itoa(int(f.jobAzul)), map[string]any{"agent_id": f.agVerde.ID}); code != 404 {
		t.Errorf("passar o job para um agente da outra equipe: %d %v", code, m)
	}
	if code, m := f.azul.do("PATCH", "/api/jobs/"+itoa(int(f.jobAzul)), map[string]any{"copies": []any{map[string]any{"cloud_account_id": f.nasVerde, "cloud_folder": "c"}}}); code != 404 {
		t.Errorf("cópia num storage da outra equipe: %d %v", code, m)
	}
	// o storage que o job já usava continua valendo, mesmo fora das equipes (o administrador o pôs lá)
	ctx := context.Background()
	if _, err := f.e.api.DB.Exec("DELETE FROM team_storages WHERE cloud_account_id=?", f.nasAzul); err != nil {
		t.Fatal(err)
	}
	if code, m := f.azul.do("PATCH", "/api/jobs/"+itoa(int(f.jobAzul)), map[string]any{"cloud_account_id": f.nasAzul, "keep": 4}); code == 404 {
		t.Errorf("o storage que o job já usava deveria continuar: %d %v", code, m)
	}
	// novo agente: nasce na equipe de quem criou o token
	if code, m := f.azul.do("POST", "/api/agents/tokens", map[string]any{"name": "azul-2", "address": "10.0.0.8:23847", "team_id": f.verdeTeam}); code != 400 {
		t.Errorf("token na equipe dos outros: %d %v", code, m)
	}
	m := f.azul.mustOK("POST", "/api/agents/tokens", map[string]any{"name": "azul-2", "address": "10.0.0.8:23847"})
	parsed, err := enrollParse(m["token"].(string))
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.e.api.Store.Enroll(ctx, parsed, "h", "linux", "amd64", "0.0.87", "10.0.0.8", auth.SHA256Hex("x"))
	if err != nil {
		t.Fatal(err)
	}
	if a.TeamID != f.azulTeam {
		t.Errorf("o agente novo deveria nascer na equipe Azul: %d", a.TeamID)
	}
	if b := getRaw(t, f.azul, "/api/agents"); !strings.Contains(b, "azul-2") {
		t.Errorf("o operador deveria ver o agente que cadastrou: %s", b)
	}
	if code, _ := f.nada.do("POST", "/api/agents/tokens", map[string]any{"name": "x-1", "address": "10.0.0.7:23847"}); code != 403 {
		t.Errorf("leitor não cria token: %d", code)
	}
	// rotas de administrador continuam fechadas
	for _, r := range [][2]string{{"POST", "/api/teams"}, {"PUT", "/api/agents/" + itoa(int(f.agAzul.ID)) + "/team"}, {"PUT", "/api/users/1/teams"}} {
		if code, _ := f.azul.do(r[0], r[1], map[string]any{}); code != 403 {
			t.Errorf("%s %s para operador: %d", r[0], r[1], code)
		}
	}
	// a segunda proteção: o canal dos agentes recusa um agente fora do escopo do pedido
	sc, _ := f.e.api.Store.ScopeOf(ctx, &store.User{ID: 0, Role: "operator"})
	if sc.All || sc.Agent(f.agAzul.ID) {
		t.Errorf("usuário sem equipe não enxerga agente nenhum: %+v", sc)
	}
}

func TestEquipesCadastroEExclusao(t *testing.T) {
	f := newTeamsFixture(t)
	if code, _ := f.adm.do("POST", "/api/teams", map[string]any{"name": "Azul", "agent_ids": []int64{}, "cloud_ids": []int64{}, "member_ids": []int64{}}); code != 409 {
		t.Errorf("nome repetido: %d", code)
	}
	if code, _ := f.adm.do("POST", "/api/teams", map[string]any{"name": "X", "agent_ids": []int64{9999}, "cloud_ids": []int64{}, "member_ids": []int64{}}); code != 400 {
		t.Errorf("agente inexistente: %d", code)
	}
	// um storage fica em uma equipe só: pô-lo na Verde tira da Azul
	f.adm.mustOK("PUT", "/api/teams/"+itoa(int(f.verdeTeam)), map[string]any{"name": "Verde", "agent_ids": []int64{f.agVerde.ID}, "cloud_ids": []int64{f.nasVerde, f.nasAll}, "member_ids": []int64{}})
	if b := getRaw(t, f.azul, "/api/clouds"); strings.Contains(b, "nas-compartilhado") {
		t.Errorf("o storage que foi para a Verde não é mais visto pela Azul: %s", b)
	}
	var n0 int
	_ = f.e.api.DB.QueryRow("SELECT COUNT(*) FROM team_storages WHERE cloud_account_id=?", f.nasAll).Scan(&n0)
	if n0 != 1 {
		t.Errorf("o storage deveria estar em uma equipe só: %d", n0)
	}
	// mover o agente da Verde para a Azul: a Azul passa a vê-lo
	f.adm.mustOK("PUT", "/api/agents/"+itoa(int(f.agVerde.ID))+"/team", map[string]any{"team_id": f.azulTeam})
	if b := getRaw(t, f.azul, "/api/jobs"); !strings.Contains(b, "job-verde") {
		t.Errorf("depois de mover o agente, a Azul deveria ver o job dele: %s", b)
	}
	// apagar a equipe: os membros dela não passam a ver tudo
	f.adm.mustOK("DELETE", "/api/teams/"+itoa(int(f.azulTeam)), nil)
	if b := getRaw(t, f.azul, "/api/jobs"); strings.Contains(b, "job-") {
		t.Errorf("sem a equipe, o operador não vê nada: %s", b)
	}
	var team any
	_ = f.e.api.DB.QueryRow("SELECT team_id FROM agents WHERE id=?", f.agAzul.ID).Scan(&team)
	if team != nil {
		t.Errorf("o agente da equipe apagada fica sem equipe: %v", team)
	}
	var n int
	_ = f.e.api.DB.QueryRow("SELECT COUNT(*) FROM audit_log WHERE action LIKE 'team.%'").Scan(&n)
	if n < 3 {
		t.Errorf("as mudanças de equipe vão para a auditoria: %d", n)
	}
}

func enrollParse(tok string) (string, error) {
	p, err := enroll.Parse(tok)
	if err != nil {
		return "", err
	}
	return p.Hash(), nil
}

// Usuário criado no primeiro login (AD ou OIDC): sem equipes criadas, vê tudo, como antes; com equipes, começa sem
// nenhuma, e o administrador escolhe.
func TestEquipesPrimeiroLoginFederado(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	u, err := e.api.Store.UpsertADUser(ctx, "guid-1", "joao", "João", "", "", "operator")
	if err != nil || !u.AllTeams {
		t.Fatalf("sem equipes, o usuário novo do AD vê tudo: %+v %v", u, err)
	}
	if err := e.api.Store.SaveTeam(ctx, &store.Team{Name: "Azul"}); err != nil {
		t.Fatal(err)
	}
	u, err = e.api.Store.UpsertADUser(ctx, "guid-2", "maria", "Maria", "", "", "operator")
	if err != nil || u.AllTeams {
		t.Fatalf("com equipes, o usuário novo do AD começa sem nenhuma: %+v %v", u, err)
	}
	res, err := e.api.DB.Exec("INSERT INTO fed_providers (name, kind, config) VALUES ('x','generic','{}')")
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := res.LastInsertId()
	u, err = e.api.Store.UpsertFedUser(ctx, pid, "sub-1", "pedro", "Pedro", "", "", "viewer")
	if err != nil || u.AllTeams {
		t.Fatalf("com equipes, o usuário novo do login federado começa sem nenhuma: %+v %v", u, err)
	}
	// quem já existia não muda num novo login
	u, _ = e.api.Store.UpsertADUser(ctx, "guid-1", "joao", "João", "", "", "operator")
	if !u.AllTeams {
		t.Fatal("o próximo login não mexe nas equipes de quem já existia")
	}
}

// O operador desliga o aviso de offline e pausa/retoma os agentes da equipe dele (antes, só o administrador).
func TestEquipesOperadorAvisoOfflineEPausa(t *testing.T) {
	f := newTeamsFixture(t)
	id := itoa(int(f.agAzul.ID))
	f.azul.mustOK("PUT", "/api/agents/"+id+"/offline-alert", map[string]any{"enabled": false})
	if a, _ := f.e.api.Store.AgentByID(context.Background(), f.agAzul.ID); a.OfflineAlert {
		t.Fatal("o aviso de offline continuou ligado")
	}
	f.azul.mustOK("POST", "/api/agents/"+id+"/pause", nil)
	if a, _ := f.e.api.Store.AgentByID(context.Background(), f.agAzul.ID); a.PausedAt == nil {
		t.Fatal("o agente não foi pausado")
	}
	f.azul.mustOK("POST", "/api/agents/"+id+"/resume", nil)
	if code, _ := f.nada.do("PUT", "/api/agents/"+id+"/offline-alert", map[string]any{"enabled": true}); code != 403 && code != 404 {
		t.Fatalf("leitor mudou o aviso de offline: %d", code)
	}
}
