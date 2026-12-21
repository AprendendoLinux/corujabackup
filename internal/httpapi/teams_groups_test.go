package httpapi

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AprendendoLinux/corujabackup/internal/federation"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Equipes pelos grupos (0.0.88): cada permissão do AD diz, além do perfil, que equipes a pessoa vê; a cada login, as
// equipes passam a ser a soma das permissões que casaram, como o perfil.
func TestEquipesPeloActiveDirectory(t *testing.T) {
	e := newEnv(t)
	fd := newFakeDir()
	e.api.Dir = fd
	adm := setupAdmin(e)
	azul := int64(adm.mustOK("POST", "/api/teams", map[string]any{"name": "Azul", "agent_ids": []int64{}, "cloud_ids": []int64{}, "member_ids": []int64{}})["id"].(float64))
	verde := int64(adm.mustOK("POST", "/api/teams", map[string]any{"name": "Verde", "agent_ids": []int64{}, "cloud_ids": []int64{}, "member_ids": []int64{}})["id"].(float64))
	adm.mustOK("PUT", "/api/ad/config", adCfg)

	if code, _ := adm.do("POST", "/api/ad/mappings", map[string]any{"guid": gTI, "role": "operator", "all_teams": false, "team_ids": []int64{999}}); code != 400 {
		t.Fatalf("equipe inexistente na permissão: %d", code)
	}
	gti := int64(adm.mustOK("POST", "/api/ad/mappings", map[string]any{"guid": gTI, "role": "operator", "all_teams": false, "team_ids": []int64{azul}})["id"].(float64))
	login := func() *client {
		c := e.client()
		c.mustOK("POST", "/api/login", map[string]string{"username": "ana", "password": "senha-ana"})
		return c
	}
	teams := func(c *client) (bool, string) {
		m := c.mustOK("GET", "/api/me", nil)
		var names []string
		for _, n := range m["teams"].([]any) {
			names = append(names, n.(string))
		}
		return m["all_scope"].(bool), strings.Join(names, ",")
	}
	if all, ts := teams(login()); all || ts != "Azul" {
		t.Fatalf("pela permissão do grupo, só a Azul: %v %q", all, ts)
	}
	// a lista de permissões mostra as equipes
	ms := adm.mustOK("GET", "/api/ad/mappings", nil)["mappings"].([]any)
	if m := ms[0].(map[string]any); m["all_teams"] != false || len(m["team_ids"].([]any)) != 1 {
		t.Fatalf("permissão com equipes: %v", m)
	}
	// mudar só as equipes da permissão (sem o perfil) vale no próximo login
	adm.mustOK("PATCH", "/api/ad/mappings/"+itoa(int(gti)), map[string]any{"all_teams": false, "team_ids": []int64{verde}})
	if all, ts := teams(login()); all || ts != "Verde" {
		t.Fatalf("depois de mudar a permissão: %v %q", all, ts)
	}
	// duas permissões que casam: as equipes somam (o perfil continua o maior)
	adm.mustOK("POST", "/api/ad/mappings", map[string]any{"guid": uAna, "role": "viewer", "all_teams": false, "team_ids": []int64{azul}})
	c := login()
	if all, ts := teams(c); all || ts != "Azul,Verde" {
		t.Fatalf("soma das permissões: %v %q", all, ts)
	}
	if me := c.mustOK("GET", "/api/me", nil)["user"].(map[string]any); me["role"] != "operator" {
		t.Fatalf("o maior perfil vale: %v", me)
	}
	// as equipes de um usuário do AD não mudam à mão: vêm das permissões
	ana, _ := e.api.Store.UserByUsername(context.Background(), "ana")
	if code, _ := adm.do("PUT", "/api/users/"+itoa(int(ana.ID))+"/teams", map[string]any{"all_teams": true}); code != 409 {
		t.Fatalf("mudar à mão as equipes de um usuário do AD: %d", code)
	}
	// salvar a equipe pela tela (sem ela entre as pessoas) não a tira da equipe
	adm.mustOK("PUT", "/api/teams/"+itoa(int(azul)), map[string]any{"name": "Azul", "agent_ids": []int64{}, "cloud_ids": []int64{}, "member_ids": []int64{}})
	if all, ts := teams(c); all || ts != "Azul,Verde" {
		t.Fatalf("a equipe salva pela tela não mexe em quem vem do AD: %v %q", all, ts)
	}
	// uma permissão com "todas as equipes" basta para ver tudo (o padrão de quem já existia)
	adm.mustOK("PATCH", "/api/ad/mappings/"+itoa(int(gti)), map[string]any{"all_teams": true})
	if all, _ := teams(login()); !all {
		t.Fatal("com uma permissão de todas as equipes, vê tudo")
	}
	if code, _ := adm.do("PATCH", "/api/ad/mappings/"+itoa(int(gti)), map[string]any{}); code != 400 {
		t.Fatalf("mudança vazia: %d", code)
	}
}

func TestEquipesPeloLoginFederado(t *testing.T) {
	e := newEnv(t)
	adm := setupAdmin(e)
	ctx := context.Background()
	azul := int64(adm.mustOK("POST", "/api/teams", map[string]any{"name": "Azul", "agent_ids": []int64{}, "cloud_ids": []int64{}, "member_ids": []int64{}})["id"].(float64))
	res, err := e.api.DB.Exec("INSERT INTO fed_providers (name, kind, config) VALUES ('Keycloak','generic','{}')")
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := res.LastInsertId()
	base := "/api/fed/providers/" + itoa(int(pid)) + "/mappings"
	mid := int64(adm.mustOK("POST", base, map[string]any{"kind": "group", "value": "backup-filial", "role": "operator", "all_teams": false, "team_ids": []int64{azul}})["id"].(float64))
	adm.mustOK("POST", base, map[string]any{"kind": "domain", "value": "empresa.com", "role": "viewer"}) // sem equipes: todas (padrão)

	admit := func(groups ...string) *store.User {
		id := &federation.Identity{Subject: "sub-1", Username: "joana", Email: "joana@empresa.com", EmailVerified: true, Groups: groups}
		u, code, msg := e.api.fedAdmit(httptest.NewRequest("GET", "/", nil), federation.Provider{ID: pid, Name: "Keycloak"}, id)
		if u == nil {
			t.Fatalf("login federado: %d %s", code, msg)
		}
		return u
	}
	// o domínio dá "todas as equipes": com ele, vê tudo
	if u := admit("backup-filial"); !u.AllTeams {
		t.Fatalf("a permissão do domínio (todas) soma com a do grupo: %+v", u)
	}
	adm.mustOK("PATCH", base+"/"+itoa(int(mid)), map[string]any{"role": "operator", "all_teams": false, "team_ids": []int64{azul}})
	ms, _ := e.api.Store.ListFedMappings(ctx, pid)
	for _, m := range ms {
		if m.Kind == "domain" {
			adm.mustOK("PATCH", base+"/"+itoa(int(m.ID)), map[string]any{"all_teams": false, "team_ids": []int64{}})
		}
	}
	u := admit("backup-filial")
	got, _ := e.api.Store.UserTeams(ctx, u.ID)
	if u.AllTeams || len(got) != 1 || got[0] != azul {
		t.Fatalf("só a equipe do grupo: %+v %v", u, got)
	}
	// sem o grupo, só o domínio (sem equipes): não vê nada
	u = admit()
	if got, _ := e.api.Store.UserTeams(ctx, u.ID); u.AllTeams || len(got) != 0 {
		t.Fatalf("sem o grupo, nenhuma equipe: %+v %v", u, got)
	}
}

// O operador cadastra storages (0.0.88): o storage nasce na equipe dele, e ele mexe só nos storages da equipe.
func TestEquipesOperadorCadastraStorage(t *testing.T) {
	f := newTeamsFixture(t)
	realClouds(f.e)
	nas := map[string]any{"name": "NAS da Azul", "config": map[string]any{"type": "smb", "host": "nas-azul.local"},
		"label": "backup", "access": map[string]any{"user": "ti", "password": "s3nha"}}
	if code, m := f.azul.do("POST", "/api/destinations", map[string]any{"name": "NAS X", "config": map[string]any{"type": "smb", "host": "x.local"}, "label": "backup", "access": map[string]any{"user": "a"}, "team_id": f.verdeTeam}); code != 400 {
		t.Fatalf("storage na equipe dos outros: %d %v", code, m)
	}
	id := int64(f.azul.mustOK("POST", "/api/destinations", nas)["id"].(float64))
	if b := getRaw(t, f.azul, "/api/clouds"); !strings.Contains(b, "NAS da Azul") {
		t.Fatalf("a Azul vê o storage que cadastrou: %s", b)
	}
	verdeOp, vid := loginAs(t, f.e, f.adm, "vera", "operator")
	f.adm.mustOK("PUT", "/api/users/"+itoa(int(vid))+"/teams", map[string]any{"all_teams": false, "team_ids": []int64{f.verdeTeam}})
	if b := getRaw(t, verdeOp, "/api/clouds"); strings.Contains(b, "NAS da Azul") {
		t.Fatalf("a Verde não vê o storage da Azul: %s", b)
	}
	// acessos: no storage da equipe sim; no de outra, 404
	f.azul.mustOK("POST", "/api/destinations/"+itoa(int(id))+"/accesses", map[string]any{"label": "financeiro", "access": map[string]any{"user": "fin", "password": "p"}})
	if code, _ := f.azul.do("POST", "/api/destinations/"+itoa(int(f.nasVerde))+"/accesses", map[string]any{"label": "intruso", "access": map[string]any{"user": "x"}}); code != 404 {
		t.Fatalf("acesso no storage da outra equipe: %d", code)
	}
	// teste de um storage salvo de outra equipe: 404, sem chegar ao agente
	if code, _ := f.azul.do("POST", "/api/destinations/test", map[string]any{"agent_id": f.agAzul.ID, "id": f.nasVerde}); code != 404 {
		t.Fatalf("testar o storage da outra equipe: %d", code)
	}
	// reautorizar uma nuvem de outra equipe: 404
	if code, _ := f.azul.do("POST", "/api/clouds/oauth/begin", map[string]any{"account_id": f.nasVerde, "origin": "https://x"}); code != 404 {
		t.Fatalf("reautorizar a nuvem da outra equipe: %d", code)
	}
	// leitor não cadastra
	if code, _ := f.nada.do("POST", "/api/destinations", nas); code != 403 {
		t.Fatalf("leitor cadastrando storage: %d", code)
	}
	// o administrador muda a equipe do storage; o operador não
	if code, _ := f.azul.do("PUT", "/api/clouds/"+itoa(int(id))+"/team", map[string]any{"team_id": f.verdeTeam}); code != 403 {
		t.Fatalf("operador mudando a equipe do storage: %d", code)
	}
	f.adm.mustOK("PUT", "/api/clouds/"+itoa(int(id))+"/team", map[string]any{"team_id": f.verdeTeam})
	if b := getRaw(t, f.azul, "/api/clouds"); strings.Contains(b, "NAS da Azul") {
		t.Fatalf("o storage foi para a Verde: %s", b)
	}
	// excluir: o da equipe sim; o de outra, 404
	f.adm.mustOK("PUT", "/api/clouds/"+itoa(int(id))+"/team", map[string]any{"team_id": f.azulTeam})
	if code, _ := f.azul.do("DELETE", "/api/clouds/"+itoa(int(f.nasVerde)), nil); code != 404 {
		t.Fatalf("excluir o storage da outra equipe: %d", code)
	}
	f.azul.mustOK("DELETE", "/api/clouds/"+itoa(int(id)), nil)
}

func TestTeamsOfMatched(t *testing.T) {
	if all, ids := store.TeamsOfMatched([]bool{false, false}, [][]int64{{1, 2}, {2, 3}}); all || len(ids) != 3 {
		t.Fatalf("união: %v %v", all, ids)
	}
	if all, _ := store.TeamsOfMatched([]bool{false, true}, [][]int64{{1}, nil}); !all {
		t.Fatal("uma permissão com todas basta")
	}
	if all, ids := store.TeamsOfMatched(nil, nil); all || len(ids) != 0 {
		t.Fatal("nenhuma permissão: nada")
	}
}

// O caso da MelloAIT (0.0.89): o usuário criado vê todas as equipes (o padrão); marcado nas pessoas de uma equipe, ele
// passa a ver só ela, sem precisar mudar nada na lista de Usuários.
func TestEquipesMarcarNaEquipeRestringe(t *testing.T) {
	e := newEnv(t)
	adm := setupAdmin(e)
	ag1, ag2 := newAgent(t, e, "da-equipe"), newAgent(t, e, "de-fora")
	op, uid := loginAs(t, e, adm, "umami", "operator")
	if b := getRaw(t, op, "/api/agents"); !strings.Contains(b, "de-fora") {
		t.Fatalf("antes de estar numa equipe, vê tudo: %s", b)
	}
	adm.mustOK("POST", "/api/teams", map[string]any{"name": "Umami", "agent_ids": []int64{ag1.ID}, "cloud_ids": []int64{}, "member_ids": []int64{uid}})
	b := getRaw(t, op, "/api/agents")
	if !strings.Contains(b, "da-equipe") || strings.Contains(b, "de-fora") {
		t.Fatalf("marcado na equipe, vê só ela: %s", b)
	}
	_ = ag2
	// e o administrador continua podendo devolver "todas as equipes" pela lista de Usuários
	adm.mustOK("PUT", "/api/users/"+itoa(int(uid))+"/teams", map[string]any{"all_teams": true})
	if b := getRaw(t, op, "/api/agents"); !strings.Contains(b, "de-fora") {
		t.Fatalf("de volta a todas: %s", b)
	}
}
