package httpapi

// Storage de rede como equipamento + acessos (0.0.39), com o gerenciador de verdade (cifra no banco).

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/agentsrv"
	"github.com/AprendendoLinux/corujabackup/internal/cloudmgr"
	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

func realClouds(e *env) *cloudmgr.Manager {
	m := cloudmgr.New(e.api.Store, e.api.Box)
	e.api.Clouds = m
	return m
}

func TestStorageEquipamentoEAcessos(t *testing.T) {
	e := newEnv(t)
	m := realClouds(e)
	adm := setupAdmin(e)
	ag := newAgent(t, e, "srv-nas")
	ctx := context.Background()
	e.api.Store.DB.Exec("UPDATE agents SET agent_version='0.0.39' WHERE id=?", ag.ID)

	// cria o equipamento SMB com o primeiro acesso (sem compartilhamento)
	nas := int64(adm.mustOK("POST", "/api/destinations", map[string]any{
		"name": "NAS da matriz", "config": map[string]any{"type": "smb", "host": "nas.local"},
		"label": "backup-ti", "access": map[string]any{"user": "ti", "password": "s3nha", "domain": "EMPRESA"},
	})["id"].(float64))
	eq, _ := m.DestConfig(ctx, nas)
	if eq.User != "" || eq.Password != "" || eq.Share != "" || eq.Host != "nas.local" || eq.Port != 445 {
		t.Fatalf("o equipamento não guarda credenciais nem compartilhamento: %+v", eq)
	}
	// rótulo inválido e acesso repetido
	if code, _ := adm.do("POST", "/api/destinations/"+itoa(int(nas))+"/accesses", map[string]any{"label": "x", "access": map[string]any{"user": "a"}}); code != 400 {
		t.Fatalf("rótulo curto: %d", code)
	}
	fin := int64(adm.mustOK("POST", "/api/destinations/"+itoa(int(nas))+"/accesses", map[string]any{"label": "financeiro", "access": map[string]any{"user": "fin", "password": "p2"}})["id"].(float64))
	if code, _ := adm.do("POST", "/api/destinations/"+itoa(int(nas))+"/accesses", map[string]any{"label": "Financeiro", "access": map[string]any{"user": "x"}}); code != 409 {
		t.Fatalf("rótulo repetido: %d", code)
	}
	// a lista de storages traz os acessos, sem segredos
	_, list := adm.do("GET", "/api/clouds", nil)
	raw, _ := json.Marshal(list)
	if !strings.Contains(string(raw), `"label":"financeiro"`) || !strings.Contains(string(raw), `EMPRESA\\ti`) || strings.Contains(string(raw), "s3nha") || strings.Contains(string(raw), "p2\"") {
		t.Fatalf("lista: %s", raw)
	}

	// job: com dois acessos, é preciso escolher; e o compartilhamento é obrigatório
	base := map[string]any{"name": "fin", "agent_id": ag.ID, "paths": []string{"/srv"}, "keep": 3, "cloud_account_id": nas, "cloud_keep": 3}
	if code, m := adm.do("POST", "/api/jobs", base); code != 400 || !strings.Contains(m["error"].(string), "mais de um acesso") {
		t.Fatalf("sem acesso: %d %v", code, m)
	}
	base["dest_access_id"] = fin
	if code, m := adm.do("POST", "/api/jobs", base); code != 400 || !strings.Contains(m["error"].(string), "compartilhamento") {
		t.Fatalf("sem compartilhamento: %d %v", code, m)
	}
	base["dest_share"] = " Financeiro "
	base["dest_base"] = "/backups/"
	jid := int64(adm.mustOK("POST", "/api/jobs", base)["id"].(float64))
	j, _ := e.api.Store.GetJob(ctx, jid)
	if j.DestAccessID == nil || *j.DestAccessID != fin || j.DestShare != "Financeiro" || j.DestBase != "backups" {
		t.Fatalf("job: %+v", j)
	}
	full, err := m.JobDest(ctx, *j)
	if err != nil || full.User != "fin" || full.Password != "p2" || full.Share != "Financeiro" || full.BasePath != "backups" || full.Host != "nas.local" {
		t.Fatalf("configuração do agente: %+v %v", full, err)
	}
	// o acesso em uso não sai; um acesso de outro storage não serve
	if code, _ := adm.do("DELETE", "/api/destinations/"+itoa(int(nas))+"/accesses/"+itoa(int(fin)), nil); code != 409 {
		t.Fatalf("acesso em uso: %d", code)
	}
	outro := int64(adm.mustOK("POST", "/api/destinations", map[string]any{
		"name": "Outro NAS", "config": map[string]any{"type": "smb", "host": "outro.local"}, "label": "admin", "access": map[string]any{"user": "adm", "password": "x"},
	})["id"].(float64))
	outros, _ := e.api.Store.ListAccesses(ctx, outro)
	if code, _ := adm.do("PATCH", "/api/jobs/"+itoa(int(jid)), map[string]any{"dest_access_id": outros[0].ID}); code != 400 {
		t.Fatalf("acesso de outro storage: %d", code)
	}
	// editar o acesso: senha vazia mantém a atual; o rótulo muda
	adm.mustOK("PUT", "/api/destinations/"+itoa(int(nas))+"/accesses/"+itoa(int(fin)), map[string]any{"label": "fin-2", "access": map[string]any{"user": "fin"}})
	if full, _ := m.JobDest(ctx, *j); full.Password != "p2" {
		t.Fatalf("a senha devia continuar: %+v", full)
	}
	// trocar de storage zera acesso e local; com um acesso só, ele é escolhido sozinho
	adm.mustOK("PATCH", "/api/jobs/"+itoa(int(jid)), map[string]any{"cloud_account_id": outro, "dest_share": "dados"})
	j, _ = e.api.Store.GetJob(ctx, jid)
	if j.DestAccessID == nil || *j.DestAccessID != outros[0].ID || j.DestShare != "dados" || j.DestBase != "" {
		t.Fatalf("troca de storage: %+v", j)
	}
	// o acesso sem uso pode sair; o último, não
	adm.mustOK("DELETE", "/api/destinations/"+itoa(int(nas))+"/accesses/"+itoa(int(fin)), nil)
	rest, _ := e.api.Store.ListAccesses(ctx, nas)
	if code, _ := adm.do("DELETE", "/api/destinations/"+itoa(int(nas))+"/accesses/"+itoa(int(rest[0].ID)), nil); code != 409 {
		t.Fatalf("último acesso: %d", code)
	}

	// teste do acesso: chama a função nova do agente, sem exigir compartilhamento
	e.hub.callOut = []byte(`{"detail":"ok","shares":["a","b"]}`)
	adm.mustOK("POST", "/api/destinations/test", map[string]any{"agent_id": ag.ID, "id": nas})
	if c := e.hub.calls[len(e.hub.calls)-1]; !strings.HasPrefix(c, "dest_access_test:") || !strings.Contains(c, `"user":"ti"`) {
		t.Fatalf("chamada: %s", c)
	}
	adm.mustOK("GET", "/api/clouds/"+itoa(int(nas))+"/shares?agent_id="+itoa(int(ag.ID)), nil)
	// teste de gravação no local do job
	adm.mustOK("POST", "/api/destinations/test", map[string]any{"agent_id": ag.ID, "id": nas, "share": "Fin", "write": true})
	if c := e.hub.calls[len(e.hub.calls)-1]; !strings.HasPrefix(c, "dest_test:") || !strings.Contains(c, `"share":"Fin"`) {
		t.Fatalf("chamada: %s", c)
	}
	// agente antigo: a mensagem explica o que atualizar
	e.hub.callErr = errString("chamada desconhecida: dest_access_test")
	if code, m := adm.do("GET", "/api/clouds/"+itoa(int(nas))+"/shares?agent_id="+itoa(int(ag.ID)), nil); code != 422 || !strings.Contains(m["error"].(string), "0.0.39") {
		t.Fatalf("agente antigo: %d %v", code, m)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

// A conversão dos storages antigos junta os do mesmo equipamento e mantém o caminho final de cada job idêntico.
func TestConversaoStoragesAntigos(t *testing.T) {
	e := newEnv(t)
	m := realClouds(e)
	ctx := context.Background()
	ag := newAgent(t, e, "srv-conv")
	uid := 1000
	legacy := []struct {
		name string
		cfg  netdest.Config
	}{
		{"nas-ti", netdest.Config{Type: "smb", Host: "NAS.local", Port: 445, User: "ti", Password: "a", Share: "TI", BasePath: "bk", Verify: "full"}},
		{"nas-fin", netdest.Config{Type: "smb", Host: "nas.local", Port: 445, User: "fin", Password: "b", Share: "Financeiro", Verify: "full"}},
		{"nas-ti2", netdest.Config{Type: "smb", Host: "nas.local", Port: 445, User: "ti", Password: "a", Share: "Publico", Verify: "full"}},
		{"nfs-a", netdest.Config{Type: "nfs", Host: "10.0.0.9", Export: "/srv/a", UID: &uid, GID: &uid, Verify: "full"}},
		{"nfs-b", netdest.Config{Type: "nfs", Host: "10.0.0.9", Export: "/srv/b", Verify: "full"}},
		{"sftp", netdest.Config{Type: "sftp", Host: "bk.example", Port: 22, User: "u", Password: "p", HostKey: "SHA256:x", BasePath: "/data", Verify: "size"}},
		{"outra-porta", netdest.Config{Type: "smb", Host: "nas.local", Port: 4450, User: "ti", Password: "a", Share: "TI", Verify: "full"}},
	}
	want := map[int64]netdest.Config{}
	for i, l := range legacy {
		b, _ := json.Marshal(l.cfg)
		sealed, _ := e.api.Box.Seal(string(b))
		id, err := e.api.Store.CreateCloud(ctx, l.name, l.cfg.Type, sealed, "")
		if err != nil {
			t.Fatal(err)
		}
		e.api.Store.SetCloudTokens(ctx, id, "", l.cfg.Label())
		jid, err := e.api.Store.CreateJob(ctx, &store.Job{Name: "job" + itoa(i), AgentID: ag.ID, Kind: "files", Cron: "0 1 * * *", Timezone: "UTC", Keep: 1, CloudAccountID: &id, CloudFolder: "pasta", CloudKeep: 3})
		if err != nil {
			t.Fatal(err)
		}
		want[jid] = l.cfg
	}
	n, g, err := m.ConvertLegacyDestinations(ctx)
	if err != nil || n != 7 || g != 4 {
		t.Fatalf("conversão: %d storages, %d equipamentos, %v", n, g, err)
	}
	accs, _ := e.api.Store.ListClouds(ctx)
	if len(accs) != 4 {
		t.Fatalf("equipamentos: %+v", accs)
	}
	for jid, cfg := range want {
		j, _ := e.api.Store.GetJob(ctx, jid)
		got, err := m.JobDest(ctx, *j)
		if err != nil || got == nil {
			t.Fatalf("job %d: %v", jid, err)
		}
		cfg.Host, got.Host = strings.ToLower(cfg.Host), strings.ToLower(got.Host) // o equipamento é o mesmo, com qualquer caixa
		a, _ := json.Marshal(cfg)
		b, _ := json.Marshal(got)
		if string(a) != string(b) {
			t.Fatalf("o caminho do job mudou:\nantes  %s\ndepois %s", a, b)
		}
	}
	// o NAS SMB virou um equipamento com 2 acessos (ti e fin); o NFS, um com 2 (UID 1000 e 0)
	all, _ := e.api.Store.ListAccesses(ctx, 0)
	byAcc := map[int64][]string{}
	for _, x := range all {
		byAcc[x.AccountID] = append(byAcc[x.AccountID], x.Label)
	}
	if len(all) != 6 {
		t.Fatalf("acessos: %v", byAcc)
	}
	// rodar de novo não faz nada
	if n, _, err := m.ConvertLegacyDestinations(ctx); n != 0 || err != nil {
		t.Fatalf("segunda conversão: %d %v", n, err)
	}
}

// "Testar gravação" do job: grava na pasta final do job (compartilhamento + pasta base + pasta do job).
func TestTestarGravacaoDoJob(t *testing.T) {
	e := newEnv(t)
	realClouds(e)
	adm := setupAdmin(e)
	ag := newAgent(t, e, "srv-grava")
	nas := int64(adm.mustOK("POST", "/api/destinations", map[string]any{
		"name": "NAS", "config": map[string]any{"type": "smb", "host": "nas.local"}, "label": "ti", "access": map[string]any{"user": "ti", "password": "x"},
	})["id"].(float64))
	url := "/api/clouds/" + itoa(int(nas)) + "/write-test"
	if code, m := adm.do("POST", url, map[string]any{"agent_id": ag.ID, "job_name": "Site"}); code != 400 || !strings.Contains(m["error"].(string), "compartilhamento") {
		t.Fatalf("sem compartilhamento: %d %v", code, m)
	}
	if code, _ := adm.do("POST", url, map[string]any{"agent_id": ag.ID, "share": "TI"}); code != 400 {
		t.Fatalf("pasta automática sem o nome do job: %d", code)
	}
	if code, _ := adm.do("POST", url, map[string]any{"agent_id": 0, "share": "TI", "job_name": "Site"}); code != 400 {
		t.Fatalf("sem agente: %d", code)
	}
	e.hub.callOut = []byte(`{"detail":"ok"}`)
	adm.mustOK("POST", url, map[string]any{"agent_id": ag.ID, "share": "TI", "base": "bk", "job_name": "Meu Site"})
	c := e.hub.calls[len(e.hub.calls)-1]
	if !strings.HasPrefix(c, "dest_test:") || !strings.Contains(c, `"share":"TI"`) || !strings.Contains(c, `"base_path":"bk/Coruja Backup/srv-grava/meu-site"`) {
		t.Fatalf("pasta automática: %s", c)
	}
	adm.mustOK("POST", url, map[string]any{"agent_id": ag.ID, "share": "TI", "folder": "diarios/web"})
	if c := e.hub.calls[len(e.hub.calls)-1]; !strings.Contains(c, `"base_path":"diarios/web"`) {
		t.Fatalf("pasta escolhida: %s", c)
	}
	if code, _ := adm.do("POST", url, map[string]any{"agent_id": ag.ID, "share": "TI", "folder": "../fora"}); code != 400 {
		t.Fatalf("pasta inválida: %d", code)
	}
	// nuvem não tem teste de gravação aqui
	od := addCloud(t, e, "od", "connected")
	if code, _ := adm.do("POST", "/api/clouds/"+itoa(int(od))+"/write-test", map[string]any{"agent_id": ag.ID, "job_name": "x"}); code != 409 {
		t.Fatalf("nuvem: %d", code)
	}
}

// Histórico: cada execução guarda em que storage ficou (nome e compartilhamento), como era ao terminar.
func TestHistoricoGuardaStorage(t *testing.T) {
	e := newEnv(t)
	realClouds(e)
	adm := setupAdmin(e)
	ag := newAgent(t, e, "srv-hist")
	ctx := context.Background()
	nas := int64(adm.mustOK("POST", "/api/destinations", map[string]any{
		"name": "NAS", "config": map[string]any{"type": "smb", "host": "nas.local"}, "label": "ti", "access": map[string]any{"user": "ti", "password": "x"},
	})["id"].(float64))
	jid := int64(adm.mustOK("POST", "/api/jobs", map[string]any{"name": "site", "agent_id": ag.ID, "paths": []string{"/srv"}, "keep": 3,
		"cloud_account_id": nas, "cloud_keep": 3, "dest_share": "TI"})["id"].(float64))
	now := time.Now().UTC()
	report := func(uid, cloud, kind string) {
		t.Helper()
		if err := e.api.Store.ApplyReport(ctx, store.Report{UID: uid, JobID: jid, AgentID: ag.ID, Trigger: "manual", Final: true, Status: "ok",
			StartedAt: now, FinishedAt: now.Add(time.Second), CloudStatus: cloud, BackupKind: kind}); err != nil {
			t.Fatal(err)
		}
	}
	report("00000000-0000-0000-0000-000000000001", "ok", "incremental")
	report("00000000-0000-0000-0000-000000000002", "", "full") // não foi ao storage
	// trocar o storage do job depois não muda o histórico
	adm.mustOK("PATCH", "/api/jobs/"+itoa(int(jid)), map[string]any{"clear_cloud": true})
	got := map[string]map[string]any{}
	for _, r := range adm.mustOK("GET", "/api/runs", nil)["runs"].([]any) {
		m := r.(map[string]any)
		got[m["uid"].(string)] = m
	}
	if r := got["00000000-0000-0000-0000-000000000001"]; r["dest_name"] != "NAS › TI" || r["backup_kind"] != "incremental" {
		t.Fatalf("execução no storage: %v", r)
	}
	if r := got["00000000-0000-0000-0000-000000000002"]; r["dest_name"] != "" || r["backup_kind"] != "full" {
		t.Fatalf("execução só no agente: %v", r)
	}
}

// 0.0.55: no SFTP, cada acesso tem a sua pasta; a pasta dos storages da 0.0.54 (no equipamento) passa para os acessos.
func TestPastaPorAcessoSFTP(t *testing.T) {
	e := newEnv(t)
	m := realClouds(e)
	adm := setupAdmin(e)
	ctx := context.Background()
	id := int64(adm.mustOK("POST", "/api/destinations", map[string]any{
		"name": "storage5", "config": map[string]any{"type": "sftp", "host": "nas.local", "host_key": "SHA256:x"},
		"label": "snake", "access": map[string]any{"user": "root", "password": "p", "folder": "/mnt/dados/snake"},
	})["id"].(float64))
	outro := int64(adm.mustOK("POST", "/api/destinations/"+itoa(int(id))+"/accesses", map[string]any{"label": "teste", "access": map[string]any{"user": "root", "password": "p", "folder": "/mnt/dados/teste/"}})["id"].(float64))
	eq, _ := m.DestConfig(ctx, id)
	if eq.BasePath != "" {
		t.Fatalf("a pasta não fica no equipamento: %+v", eq)
	}
	accs, _ := e.api.Store.ListAccesses(ctx, id)
	if len(accs) != 2 || accs[0].Summary != "root › /mnt/dados/snake" || accs[1].Summary != "root › /mnt/dados/teste" {
		t.Fatalf("resumos: %+v", accs)
	}
	c, err := m.Compose(ctx, id, outro, netdest.Location{Base: "matriz"})
	if err != nil || c.BasePath != "/mnt/dados/teste/matriz" {
		t.Fatalf("job dentro da pasta do acesso: %v %+v", err, c)
	}
	// troca só a pasta (senha vazia mantém a atual)
	adm.mustOK("PUT", "/api/destinations/"+itoa(int(id))+"/accesses/"+itoa(int(outro)), map[string]any{"label": "teste", "access": map[string]any{"user": "root", "folder": "backups"}})
	if _, cred, _ := m.AccessCreds(ctx, outro); cred.Password != "p" || cred.Folder != "backups" {
		t.Fatalf("troca da pasta: %+v", cred)
	}

	// storage como a 0.0.54 gravava: pasta no equipamento, acessos sem pasta
	old := int64(adm.mustOK("POST", "/api/destinations", map[string]any{
		"name": "antigo", "config": map[string]any{"type": "sftp", "host": "velho.local", "host_key": "SHA256:y"},
		"label": "acesso-u", "access": map[string]any{"user": "u", "password": "p"},
	})["id"].(float64))
	adm.mustOK("POST", "/api/destinations/"+itoa(int(old))+"/accesses", map[string]any{"label": "acesso-v", "access": map[string]any{"user": "v", "password": "p", "folder": "/propria"}})
	eqOld, _ := m.DestConfig(ctx, old)
	eqOld.BasePath = "/mnt/dados/snake"
	b, _ := json.Marshal(eqOld)
	sealed, _ := e.api.Box.Seal(string(b))
	if err := e.api.Store.SetCloudConfig(ctx, old, sealed, "velho.local:22 › /mnt/dados/snake"); err != nil {
		t.Fatal(err)
	}
	m.Invalidate(old)
	if n, err := m.MoveSFTPFolders(ctx); err != nil || n != 1 {
		t.Fatalf("conversão: %d %v", n, err)
	}
	if n, _ := m.MoveSFTPFolders(ctx); n != 0 {
		t.Fatal("a conversão roda uma vez só")
	}
	eqOld, _ = m.DestConfig(ctx, old)
	accs, _ = e.api.Store.ListAccesses(ctx, old)
	acc, _ := e.api.Store.GetCloud(ctx, old)
	if eqOld.BasePath != "" || acc.AccountLabel != "velho.local:22" || accs[0].Summary != "u › /mnt/dados/snake" || accs[1].Summary != "v › /propria" {
		t.Fatalf("depois da conversão: %+v %q %+v", eqOld, acc.AccountLabel, accs)
	}
}

// Espaço do storage de rede (0.0.63): o Server pede a medição ao agente de um job que grava nele, pelo acesso e na pasta
// do job, e guarda o total e o usado para a barra de ocupação.
func TestEspacoDoStorageDeRede(t *testing.T) {
	e := newEnv(t)
	realClouds(e)
	adm := setupAdmin(e)
	ag := newAgent(t, e, "srv-nas")
	e.api.Store.DB.Exec("UPDATE agents SET agent_version='0.0.63' WHERE id=?", ag.ID)
	nas := int64(adm.mustOK("POST", "/api/destinations", map[string]any{
		"name": "NAS da matriz", "config": map[string]any{"type": "smb", "host": "nas.local"},
		"label": "backup-ti", "access": map[string]any{"user": "ti", "password": "s3nha", "domain": "EMPRESA"},
	})["id"].(float64))
	url := "/api/destinations/" + itoa(int(nas)) + "/space"

	// sem job gravando nele (ou sem agente conectado): explica
	if code, m := adm.do("POST", url, nil); code != 422 || !strings.Contains(m["error"].(string), "nenhum agente conectado") {
		t.Fatalf("sem job: %d %v", code, m)
	}
	adm.mustOK("POST", "/api/jobs", map[string]any{"name": "ti", "agent_id": ag.ID, "paths": []string{"/srv"}, "keep": 3, "cloud_account_id": nas, "cloud_keep": 3, "dest_share": "TI", "dest_base": "backups"})
	if code, _ := adm.do("POST", url, nil); code != 422 {
		t.Fatalf("agente desconectado: %d", code)
	}

	// agente conectado: mede pelo acesso e pela pasta do job e grava
	e.hub.online = map[int64]time.Time{ag.ID: time.Now()}
	e.hub.callOut = []byte(`{"total":4000000000000,"free":1000000000000}`)
	m := adm.mustOK("POST", url, nil)
	if m["quota_total"].(float64) != 4e12 || m["quota_used"].(float64) != 3e12 || m["quota_checked_at"] == nil {
		t.Fatalf("espaço: %v", m)
	}
	last := e.hub.calls[len(e.hub.calls)-1]
	if !strings.HasPrefix(last, "dest_space:") || !strings.Contains(last, `"share":"TI"`) || !strings.Contains(last, `"user":"ti"`) || !strings.Contains(last, "backups") {
		t.Fatalf("pedido ao agente: %s", last)
	}
	_, list := adm.do("GET", "/api/clouds", nil)
	raw, _ := json.Marshal(list)
	if !strings.Contains(string(raw), `"quota_total":4000000000000`) || !strings.Contains(string(raw), `"quota_used":3000000000000`) {
		t.Fatalf("a lista deveria trazer o espaço: %s", raw)
	}

	// a medição periódica faz o mesmo
	e.hub.callOut = []byte(`{"total":4000000000000,"free":2000000000000}`)
	e.api.refreshSpaces(context.Background())
	if a, _ := e.api.Store.GetCloud(context.Background(), nas); a.QuotaUsed != 2e12 {
		t.Fatalf("medição periódica: %+v", a)
	}

	// agente antigo: explica o que atualizar e não apaga a medição anterior
	e.hub.callErr = errors.New("chamada desconhecida: dest_space")
	if code, m := adm.do("POST", url, nil); code != 422 || !strings.Contains(m["error"].(string), "0.0.63") {
		t.Fatalf("agente antigo: %d %v", code, m)
	}
	if a, _ := e.api.Store.GetCloud(context.Background(), nas); a.QuotaTotal != 4e12 {
		t.Fatalf("a medição anterior deveria ficar: %+v", a)
	}

	// S3 não tem teto: não há o que medir
	s3 := int64(adm.mustOK("POST", "/api/destinations", map[string]any{
		"name": "Bucket", "config": map[string]any{"type": "s3", "host": "s3.amazonaws.com", "region": "us-east-1", "bucket": "b"},
		"label": "chave", "access": map[string]any{"user": "AKIAEXEMPLO", "password": "segredo"},
	})["id"].(float64))
	if code, _ := adm.do("POST", "/api/destinations/"+itoa(int(s3))+"/space", nil); code != 409 {
		t.Fatalf("S3: %d", code)
	}
}

// 0.0.81: o storage sem job é medido pelo agente escolhido na tela. No NFS, o agente lista as exportações: com uma só,
// mede nela; com várias, devolve a lista para a tela perguntar, e mede na escolhida.
func TestEspacoDoStorageSemJobPeloAgenteEscolhido(t *testing.T) {
	e := newEnv(t)
	realClouds(e)
	adm := setupAdmin(e)
	ag := newAgent(t, e, "srv-ecrj")
	e.api.Store.DB.Exec("UPDATE agents SET agent_version='0.0.80' WHERE id=?", ag.ID)
	m := adm.mustOK("POST", "/api/destinations", map[string]any{
		"name": "nas-ecrj", "config": map[string]any{"type": "nfs", "host": "172.16.255.100"},
		"label": "storage1", "access": map[string]any{"uid": 0, "gid": 0},
	})
	nas := int64(m["id"].(float64))
	var acc int64
	if v, ok := m["access_id"].(float64); ok {
		acc = int64(v)
	} else {
		e.api.Store.DB.QueryRow("SELECT id FROM dest_accesses WHERE cloud_account_id=?", nas).Scan(&acc)
	}
	url := "/api/destinations/" + itoa(int(nas)) + "/space"

	// sem acesso escolhido: pede
	if code, r := adm.do("POST", url, map[string]any{"agent_id": ag.ID}); code != 400 || !strings.Contains(r["error"].(string), "acesso") {
		t.Fatalf("sem acesso: %d %v", code, r)
	}
	// agente desconectado: explica
	e.hub.callErr = agentsrv.ErrOffline
	if code, r := adm.do("POST", url, map[string]any{"agent_id": ag.ID, "access_id": acc}); code != 422 || !strings.Contains(r["error"].(string), "não está conectado") {
		t.Fatalf("offline: %d %v", code, r)
	}
	e.hub.callErr = nil

	// duas exportações: devolve a lista, sem medir
	e.hub.callBy = map[string][]byte{"dest_access_test": []byte(`{"detail":"ok","shares":["/storage1","/storage2"]}`), "dest_space": []byte(`{"total":8000000000000,"free":6000000000000}`)}
	r := adm.mustOK("POST", url, map[string]any{"agent_id": ag.ID, "access_id": acc})
	if sh, _ := r["shares"].([]any); len(sh) != 2 || r["quota_total"] != nil {
		t.Fatalf("lista de exportações: %v", r)
	}
	// na escolhida: mede e grava
	r = adm.mustOK("POST", url, map[string]any{"agent_id": ag.ID, "access_id": acc, "share": "/storage2"})
	if r["quota_total"].(float64) != 8e12 || r["quota_used"].(float64) != 2e12 {
		t.Fatalf("medição: %v", r)
	}
	if last := e.hub.calls[len(e.hub.calls)-1]; !strings.HasPrefix(last, "dest_space:") || !strings.Contains(last, "storage2") {
		t.Fatalf("pedido ao agente: %s", last)
	}
	// uma exportação só: mede direto nela
	e.hub.callBy["dest_access_test"] = []byte(`{"detail":"ok","shares":["/storage1"]}`)
	e.hub.callBy["dest_space"] = []byte(`{"total":8000000000000,"free":4000000000000}`)
	r = adm.mustOK("POST", url, map[string]any{"agent_id": ag.ID, "access_id": acc})
	if r["quota_used"].(float64) != 4e12 || r["share"] != "storage1" && r["share"] != "/storage1" {
		t.Fatalf("exportação única: %v", r)
	}
	if a, _ := e.api.Store.GetCloud(context.Background(), nas); a.QuotaTotal != 8e12 || a.QuotaUsed != 4e12 {
		t.Fatalf("gravado: %+v", a)
	}
}
