package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/agentcore"
	"github.com/AprendendoLinux/corujabackup/internal/agentsrv"
	"github.com/AprendendoLinux/corujabackup/internal/auth"
	"github.com/AprendendoLinux/corujabackup/internal/dbdump"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/store"
	"google.golang.org/protobuf/proto"
)

// Restauração inteligente (0.0.23): navegar no catálogo de um backup, ver as versões de um arquivo e restaurar só o que
// for escolhido. Quem guarda os catálogos e extrai é o agente do job.

var restoreAgent = [3]int{0, 0, 23}

func (s *Server) restoreAgentOK(w http.ResponseWriter, r *http.Request, agentID int64) bool {
	if a, err := s.Store.AgentByID(r.Context(), agentID); err == nil && a.AgentVersion != "" && !versionAtLeast(a.AgentVersion, restoreAgent) {
		writeErr(w, 422, "o agente "+a.Name+" (versão "+a.AgentVersion+") não tem a restauração por seleção: atualize-o para a versão 0.0.23 ou mais nova")
		return false
	}
	return true
}

// otherServerAgent: a restauração em outro servidor e os destinos novos de banco chegaram na 0.0.65 do agente.
var otherServerAgent = [3]int{0, 0, 65}

// target é o agente que executa a restauração: o do job ou, na restauração em outro servidor (0.0.65), o escolhido.
type target struct {
	agent  int64
	name   string
	source *pb.JobSpec // nil = o próprio agente do job
	subdir string      // pasta de trabalho no agente (onde o backup trazido do storage fica durante o uso)
}

// pickTarget lê ?agent= e confere se a restauração pode rodar nele. Num agente que não é o do job, só administradores,
// só jobs com storage (o backup vem de lá) e só agentes 0.0.65 ou mais novos.
func (s *Server) pickTarget(w http.ResponseWriter, r *http.Request, cu *ctxUser, job *store.Job, run *store.Run) (target, bool) {
	t := target{agent: run.AgentID, subdir: job.DestSubdir}
	raw := r.URL.Query().Get("agent")
	if raw == "" || raw == "0" {
		return t, true
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "agente inválido")
		return t, false
	}
	if id == run.AgentID {
		return t, true
	}
	if cu == nil || cu.User.Role != "admin" {
		writeErr(w, 403, "só administradores restauram em outro servidor")
		return t, false
	}
	if job.CloudAccountID == nil {
		writeErr(w, 409, "este job guarda os backups só no próprio servidor (sem storage): outro servidor não tem de onde lê-los")
		return t, false
	}
	a, err := s.Store.AgentByID(r.Context(), id)
	if err != nil || a.RevokedAt != nil {
		writeErr(w, 404, "agente não encontrado")
		return t, false
	}
	if a.AgentVersion != "" && !versionAtLeast(a.AgentVersion, otherServerAgent) {
		writeErr(w, 422, "o agente "+a.Name+" (versão "+a.AgentVersion+") não restaura backups de outro servidor: atualize-o para a versão 0.0.65 ou mais nova")
		return t, false
	}
	t.agent, t.name = id, a.Name
	t.source = s.Agents.SourceSpec(r.Context(), *job, id, run.UID)
	t.subdir = fmt.Sprintf("restaurar-de-outros/job-%d", job.ID)
	return t, true
}

// where descreve, para a auditoria, em que servidor a restauração rodou.
func (t target) where() string {
	if t.source == nil {
		return ""
	}
	return " [no servidor " + t.name + "]"
}

func filesRun(w http.ResponseWriter, job *store.Job) bool {
	if job.Kind != "files" {
		writeErr(w, 409, "a navegação e a restauração por seleção são para jobs de pastas e arquivos; use \"Extrair no agente\"")
		return false
	}
	return true
}

// browseRun lista uma pasta do backup (?dir=/srv).
func (s *Server) browseRun(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	run, job, ok := s.runForAction(w, r)
	if !ok || !filesRun(w, job) {
		return
	}
	t, ok := s.pickTarget(w, r, cu, job, run)
	if !ok || !s.restoreAgentOK(w, r, t.agent) {
		return
	}
	dir := r.URL.Query().Get("dir")
	if len(dir) > 4096 || strings.ContainsRune(dir, 0) {
		writeErr(w, 400, "pasta inválida")
		return
	}
	payload, _ := json.Marshal(map[string]any{"job_id": job.ID, "archive": run.OutputName, "dir": dir})
	s.agentCall(w, r, t.agent, "catalog_dir", payload, 60*time.Second)
}

// indexRun pede ao agente que monte o catálogo de um backup antigo a partir do próprio arquivo.
func (s *Server) indexRun(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	run, job, ok := s.runForAction(w, r)
	if !ok || !filesRun(w, job) {
		return
	}
	t, ok := s.pickTarget(w, r, cu, job, run)
	if !ok || !s.restoreAgentOK(w, r, t.agent) {
		return
	}
	// a cadeia (0.0.65): num incremental, o agente monta a lista completa lendo o full e cada incremental até este
	chain, shas, _ := s.chainFor(r, job, run)
	err := s.Agents.Action(t.agent, &pb.AgentAction{Kind: "index", RunUid: run.UID, JobId: job.ID, FileName: run.OutputName, Subdir: t.subdir, Sha256: run.SHA256, SourceJob: t.source, Chain: chain, ChainSha256: shas})
	if s.actionErr(w, err) {
		return
	}
	agentsrv.IndexStarted(t.agent, run.UID)
	writeJSON(w, 202, map[string]bool{"ok": true})
}

// indexStatus diz como está a leitura do backup pedida em indexRun (0.0.69): fase, percentual, quanto já foi lido,
// velocidade e tempo que falta; ou o motivo, se falhou. {"state":""} = nada pedido recentemente neste servidor.
func (s *Server) indexStatus(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	run, job, ok := s.runForAction(w, r)
	if !ok || !filesRun(w, job) {
		return
	}
	t, ok := s.pickTarget(w, r, cu, job, run)
	if !ok {
		return
	}
	st, found := agentsrv.IndexStatus(t.agent, run.UID)
	if !found {
		writeJSON(w, 200, map[string]string{"state": ""})
		return
	}
	writeJSON(w, 200, st)
}

// jobVersions lista as versões de um arquivo nos backups do job (?path=/srv/a.txt).
func (s *Server) jobVersions(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	job, err := s.Store.GetJob(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "job não encontrado")
		return
	}
	if !filesRun(w, job) {
		return
	}
	agentID := job.AgentID
	if raw := r.URL.Query().Get("agent"); raw != "" && raw != "0" { // versões no catálogo montado por outro servidor (0.0.65)
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			writeErr(w, 400, "agente inválido")
			return
		}
		if id != job.AgentID && cu.User.Role != "admin" {
			writeErr(w, 403, "só administradores restauram em outro servidor")
			return
		}
		agentID = id
	}
	if !s.restoreAgentOK(w, r, agentID) {
		return
	}
	p := r.URL.Query().Get("path")
	if !strings.HasPrefix(p, "/") || len(p) > 4096 || strings.ContainsRune(p, 0) {
		writeErr(w, 400, "caminho inválido")
		return
	}
	payload, _ := json.Marshal(map[string]any{"job_id": job.ID, "path": p})
	s.agentCall(w, r, agentID, "catalog_versions", payload, 90*time.Second)
}

// restoreRun restaura os caminhos escolhidos de um backup: numa pasta de restauração (padrão) ou, só para
// administradores, no local original, sobrescrevendo.
func (s *Server) restoreRun(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	run, job, ok := s.runForAction(w, r)
	if !ok || !filesRun(w, job) {
		return
	}
	t, ok := s.pickTarget(w, r, cu, job, run)
	if !ok || !s.restoreAgentOK(w, r, t.agent) {
		return
	}
	var in struct {
		Paths    []string `json:"paths"`
		Original bool     `json:"original"`
		Target   string   `json:"target"`
		Dest     string   `json:"dest"`       // pasta do servidor escolhida na navegação (absoluta)
		Open     bool     `json:"open_perms"` // tudo o que for restaurado sai com permissão 777
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.Paths) == 0 || len(in.Paths) > 5000 {
		writeErr(w, 400, "escolha o que restaurar (até 5000 itens)")
		return
	}
	for _, p := range in.Paths {
		if !strings.HasPrefix(p, "/") || len(p) > 4096 || strings.ContainsRune(p, 0) {
			writeErr(w, 400, "caminho inválido: "+p)
			return
		}
	}
	if in.Original && cu.User.Role != "admin" {
		writeErr(w, 403, "só administradores restauram no local original (sobrescreve arquivos do servidor)")
		return
	}
	if in.Original && t.agent != job.AgentID { // outro servidor (0.0.65): o local original só existe no mesmo sistema
		src, err1 := s.Store.AgentByID(r.Context(), job.AgentID)
		dst, err2 := s.Store.AgentByID(r.Context(), t.agent)
		if err1 == nil && err2 == nil && (src.OS == "windows") != (dst.OS == "windows") {
			writeErr(w, 400, "o backup é de um "+osName(src.OS)+" e o agente de destino é "+osName(dst.OS)+": restaure numa pasta escolhida (o local original só vale entre máquinas do mesmo sistema)")
			return
		}
	}
	in.Target, in.Dest = strings.TrimSpace(in.Target), strings.TrimSpace(in.Dest)
	if in.Dest != "" {
		if in.Original {
			writeErr(w, 400, "escolha um destino só: a pasta do servidor ou o local original")
			return
		}
		if cu.User.Role != "admin" {
			writeErr(w, 403, "só administradores restauram numa pasta do servidor (pode substituir arquivos que já estejam lá)")
			return
		}
		clean, err := agentcore.CheckLocalDir(in.Dest)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		in.Dest = clean
		if a, err := s.Store.AgentByID(r.Context(), t.agent); err == nil && a.AgentVersion != "" && !versionAtLeast(a.AgentVersion, restoreDestAgent) {
			writeErr(w, 422, "o agente "+a.Name+" (versão "+a.AgentVersion+") não restaura numa pasta escolhida: atualize-o para a versão 0.0.27 ou mais nova")
			return
		}
		in.Target = ""
	} else if !in.Original {
		if in.Target == "" {
			in.Target = fmt.Sprintf("run-%d-%s", run.ID, time.Now().UTC().Format("20060102-150405"))
		}
		if !extractTargetRE.MatchString(in.Target) || strings.Contains(in.Target, "..") {
			writeErr(w, 400, "nome de pasta inválido: use letras, números, ponto, hífen e sublinhado")
			return
		}
	} else {
		in.Target = ""
	}
	if in.Open && !s.openPermsAgentOK(w, r, t.agent) {
		return
	}
	chain, shas, msg := s.chainFor(r, job, run)
	if msg != "" {
		writeErr(w, 409, msg)
		return
	}
	act := &pb.AgentAction{Kind: "restore_files", RunUid: run.UID, JobId: job.ID, FileName: run.OutputName, Subdir: t.subdir, Sha256: run.SHA256,
		Chain: chain, ChainSha256: shas, Paths: in.Paths, Original: in.Original, Target: in.Target, DestDir: in.Dest, OpenPerms: in.Open, SourceJob: t.source}
	where := "pasta restores/" + in.Target
	switch {
	case in.Original:
		where = "LOCAL ORIGINAL"
	case in.Dest != "":
		where = "pasta do servidor " + in.Dest
	}
	if in.Open {
		where += " (permissões 777)"
	}
	sample := strings.Join(in.Paths[:min(len(in.Paths), 5)], ", ")
	if len(in.Paths) > 5 {
		sample += fmt.Sprintf(" e mais %d", len(in.Paths)-5)
	}
	x, ok := s.sendRestore(w, r, cu, store.RestoreFiles, run, job, t, fmt.Sprintf("%d item(ns): %s", len(in.Paths), sample), where, act)
	if !ok {
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "run.restore_files", fmt.Sprintf("%s / %s -> %s%s: %s", run.JobName, run.OutputName, where, t.where(), sample), s.clientIP(r))
	writeJSON(w, 202, map[string]any{"target": in.Target, "original": in.Original, "dest": in.Dest, "restore_id": x.ID})
}

// ---------------------------------------------------------------- download para o navegador

var downloadAgent = [3]int{0, 0, 24}

// restoreDestAgent: a restauração numa pasta escolhida do servidor chegou na 0.0.27 do agente.
var restoreDestAgent = [3]int{0, 0, 27}

// openPermsAgent: primeira versão do agente que aplica as permissões 777 pedidas na restauração (as anteriores ignorariam
// o pedido em silêncio, e os arquivos sairiam com as permissões do backup).
var openPermsAgent = [3]int{0, 0, 41}

func (s *Server) openPermsAgentOK(w http.ResponseWriter, r *http.Request, agentID int64) bool {
	if a, err := s.Store.AgentByID(r.Context(), agentID); err == nil && a.AgentVersion != "" && !versionAtLeast(a.AgentVersion, openPermsAgent) {
		writeErr(w, 422, "o agente "+a.Name+" (versão "+a.AgentVersion+") não libera as permissões (777) na restauração: atualize-o para a versão 0.0.41 ou mais nova, ou restaure sem liberar as permissões")
		return false
	}
	return true
}

type readyDownload struct {
	rc     io.ReadCloser
	name   string
	userID int64
	exp    time.Time
}

var (
	dlMu     sync.Mutex
	dlTokens = map[string]*readyDownload{}
)

// purgeDownloads fecha os downloads preparados e não buscados (o agente desiste do envio).
func purgeDownloads(now time.Time) {
	dlMu.Lock()
	defer dlMu.Unlock()
	for k, d := range dlTokens {
		if now.After(d.exp) {
			d.rc.Close()
			delete(dlTokens, k)
		}
	}
}

// prepareDownload pede ao agente os itens escolhidos (um arquivo como está ou um .zip) e espera o início do envio;
// devolve o endereço, de uso único, que o navegador abre para baixar.
func (s *Server) prepareDownload(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	run, job, ok := s.runForAction(w, r)
	if !ok {
		return
	}
	dumps := job.Kind == "database"   // dumps dos bancos (0.0.65)
	members := job.Kind == "mikrotik" // arquivos de dentro do backup do roteador (0.0.65)
	if !dumps && !members && !filesRun(w, job) {
		return
	}
	t, ok := s.pickTarget(w, r, cu, job, run)
	if !ok {
		return
	}
	need, why := downloadAgent, "0.0.24"
	if dumps || members {
		need, why = otherServerAgent, "0.0.65"
	}
	if a, err := s.Store.AgentByID(r.Context(), t.agent); err == nil && a.AgentVersion != "" && !versionAtLeast(a.AgentVersion, need) {
		writeErr(w, 422, "o agente "+a.Name+" (versão "+a.AgentVersion+") não envia este download ao navegador: atualize-o para a versão "+why+" ou mais nova")
		return
	}
	var in struct {
		Paths []string `json:"paths"`
		Zip   bool     `json:"zip"`
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.Paths) == 0 || len(in.Paths) > 5000 {
		writeErr(w, 400, "escolha o que baixar (até 5000 itens)")
		return
	}
	for _, p := range in.Paths {
		if dumps && !dbdump.ValidName(p) {
			writeErr(w, 400, "nome de banco inválido: "+p)
			return
		}
		if members && (p == "" || len(p) > 255 || strings.ContainsAny(p, "/\\\x00")) {
			writeErr(w, 400, "nome de arquivo inválido: "+p)
			return
		}
		if !dumps && !members && (!strings.HasPrefix(p, "/") || len(p) > 4096 || strings.ContainsRune(p, 0)) {
			writeErr(w, 400, "caminho inválido: "+p)
			return
		}
	}
	var chain, shas []string
	if !dumps && !members {
		var msg string
		if chain, shas, msg = s.chainFor(r, job, run); msg != "" {
			writeErr(w, 409, msg)
			return
		}
	}
	act := &pb.AgentAction{RunUid: run.UID, JobId: job.ID, FileName: run.OutputName, Subdir: t.subdir, Sha256: run.SHA256,
		Chain: chain, ChainSha256: shas, Paths: in.Paths, Zip: in.Zip, DbDumps: dumps, Members: members, SourceJob: t.source}
	sample := strings.Join(in.Paths[:min(len(in.Paths), 5)], ", ")
	if len(in.Paths) > 5 {
		sample += fmt.Sprintf(" e mais %d", len(in.Paths)-5)
	}
	what := fmt.Sprintf("%d item(ns): %s", len(in.Paths), sample)
	if dumps {
		what = "dumps: " + sample
	}
	x, err := s.newRestore(r.Context(), cu, store.RestoreDownload, run, job, t.agent, t.name, what, "navegador", act)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	// o pedido do navegador pode acabar antes do download: o fluxo vive no contexto do Server, até ser buscado ou expirar
	rc, name, err := s.Agents.FetchDownload(context.WithoutCancel(r.Context()), t.agent, act, 90*time.Second)
	if err != nil {
		_ = s.Store.DeleteRestore(r.Context(), x.ID)
		if errors.Is(err, agentsrv.ErrOffline) {
			writeErr(w, 409, "o agente está offline")
			return
		}
		writeErr(w, 422, err.Error())
		return
	}
	purgeDownloads(time.Now())
	tok := auth.NewUUID()
	dlMu.Lock()
	dlTokens[tok] = &readyDownload{rc: rc, name: name, userID: cu.User.ID, exp: time.Now().Add(2 * time.Minute)}
	dlMu.Unlock()
	kind := "run.download_files"
	if dumps {
		kind = "run.download_dumps"
	} else if members {
		kind = "run.download_mikrotik"
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, kind, fmt.Sprintf("%s / %s%s: %s", run.JobName, run.OutputName, t.where(), sample), s.clientIP(r))
	writeJSON(w, 200, map[string]any{"url": "/api/downloads/" + tok, "name": name, "restore_id": x.ID})
}

// serveDownload entrega o download preparado (uma vez, só a quem pediu).
func (s *Server) serveDownload(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	tok := r.PathValue("token")
	dlMu.Lock()
	d := dlTokens[tok]
	if d != nil && d.userID == cu.User.ID {
		delete(dlTokens, tok)
	} else {
		d = nil
	}
	dlMu.Unlock()
	if d == nil || time.Now().After(d.exp) {
		if d != nil {
			d.rc.Close()
		}
		writeErr(w, 404, "download expirado ou já baixado: peça de novo")
		return
	}
	defer d.rc.Close()
	h := w.Header()
	ct := "application/octet-stream"
	if strings.HasSuffix(d.name, ".zip") {
		ct = "application/zip"
	}
	h.Set("Content-Type", ct)
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.name}))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	_, _ = io.Copy(w, d.rc)
}

// ---------------------------------------------------------------- restauração de bancos (0.0.24)

func dbRun(w http.ResponseWriter, job *store.Job) bool {
	if job.Kind != "database" {
		writeErr(w, 409, "esta execução não é de um job de banco de dados")
		return false
	}
	return true
}

// runDatabases lista os bancos contidos num backup de banco.
func (s *Server) runDatabases(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	run, job, ok := s.runForAction(w, r)
	if !ok || !dbRun(w, job) {
		return
	}
	t, ok := s.pickTarget(w, r, cu, job, run)
	if !ok {
		return
	}
	if a, err := s.Store.AgentByID(r.Context(), t.agent); err == nil && a.AgentVersion != "" && !versionAtLeast(a.AgentVersion, downloadAgent) {
		writeErr(w, 422, "o agente "+a.Name+" (versão "+a.AgentVersion+") não restaura bancos pela interface: atualize-o para a versão 0.0.24 ou mais nova")
		return
	}
	req := map[string]any{"job_id": job.ID, "archive": run.OutputName, "subdir": t.subdir, "sha256": run.SHA256}
	if t.source != nil {
		b, _ := proto.Marshal(t.source)
		req["source_job"] = b
	}
	payload, _ := json.Marshal(req)
	s.agentCall(w, r, t.agent, "db_contents", payload, 5*time.Minute)
}

// restoreDatabases restaura bancos de um backup: no servidor de banco do job (como antes) ou, desde a 0.0.65, em outro
// servidor de banco, num contêiner novo criado no servidor, ou só os arquivos do dump numa pasta. ?agent= escolhe em
// que servidor a restauração roda. Sobrescrever, criar contêiner e gravar em pasta do servidor: só administradores.
func (s *Server) restoreDatabases(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	run, job, ok := s.runForAction(w, r)
	if !ok || !dbRun(w, job) {
		return
	}
	t, ok := s.pickTarget(w, r, cu, job, run)
	if !ok {
		return
	}
	var in struct {
		Databases []struct {
			Source string `json:"source"`
			Target string `json:"target"`
		} `json:"databases"`
		Overwrite bool `json:"overwrite"`
		Dest      *struct {
			Mode     string `json:"mode"`     // existing | new_container | dump_dir
			DB       dbIn   `json:"db"`       // existing
			Name     string `json:"name"`     // new_container
			Port     int    `json:"port"`     // new_container (0 = não publica)
			Password string `json:"password"` // new_container
			Image    string `json:"image"`    // new_container (vazio = a versão do backup)
			Dir      string `json:"dir"`      // dump_dir: pasta do servidor (absoluta)
			Folder   string `json:"folder"`   // dump_dir: nome da pasta em restores/
		} `json:"dest"`
	}
	if !decode(w, r, &in) {
		return
	}
	mode := ""
	if in.Dest != nil {
		mode = in.Dest.Mode
	}
	need, why := downloadAgent, "0.0.24"
	if mode != "" {
		need, why = otherServerAgent, "0.0.65"
	}
	if a, err := s.Store.AgentByID(r.Context(), t.agent); err == nil && a.AgentVersion != "" && !versionAtLeast(a.AgentVersion, need) {
		writeErr(w, 422, "o agente "+a.Name+" (versão "+a.AgentVersion+") não faz esta restauração de banco: atualize-o para a versão "+why+" ou mais nova")
		return
	}
	if t.source != nil && mode == "" {
		writeErr(w, 400, "em outro servidor, escolha onde restaurar: um banco existente, um contêiner novo ou os arquivos do dump")
		return
	}
	if len(in.Databases) == 0 || len(in.Databases) > 200 {
		writeErr(w, 400, "escolha os bancos a restaurar")
		return
	}
	if in.Overwrite && cu.User.Role != "admin" {
		writeErr(w, 403, "só administradores sobrescrevem bancos existentes")
		return
	}
	act := &pb.AgentAction{Kind: "restore_db", RunUid: run.UID, JobId: job.ID, FileName: run.OutputName, Subdir: t.subdir, Sha256: run.SHA256, Original: in.Overwrite, SourceJob: t.source}
	var dest string // para a auditoria (nunca com senha)
	switch mode {
	case "":
		dest = "servidor de banco do job"
	case "existing":
		src, err := job.OpenDB(s.Box)
		if err != nil || src == nil {
			writeErr(w, 500, "não foi possível ler a configuração do banco do job")
			return
		}
		in.Dest.DB.Engine = src.Engine // o motor é o do backup
		cfg, msg := buildDB(&in.Dest.DB, nil)
		if msg != "" {
			writeErr(w, 400, msg)
			return
		}
		if a, err := s.Store.AgentByID(r.Context(), t.agent); err == nil {
			if msg := dbOnAgent(a, cfg); msg != "" {
				writeErr(w, 400, msg)
				return
			}
		}
		act.DbTarget = &pb.DbTarget{Mode: mode, Db: &pb.DbSpec{Engine: cfg.Engine, Mode: cfg.Mode, Container: cfg.Container, Host: cfg.Host, Port: int32(cfg.Port),
			User: cfg.User, Password: cfg.Password, AuthDb: cfg.AuthDB, SslSkipVerify: cfg.SSLSkipVerify}}
		dest = "banco em " + cfg.Container + cfg.Host
		if cfg.Mode == "local" {
			inst := cfg.Host
			if inst == "" {
				inst = "padrão"
			}
			dest = "instância " + inst + " do SQL Server"
		}
	case "new_container":
		if cu.User.Role != "admin" {
			writeErr(w, 403, "só administradores criam um servidor de banco novo")
			return
		}
		if a, err := s.Store.AgentByID(r.Context(), t.agent); err == nil && a.OS == "windows" {
			writeErr(w, 400, "o agente "+a.Name+" é Windows e não usa Docker: restaure num servidor de banco existente ou grave os arquivos do dump")
			return
		}
		d := in.Dest
		d.Name, d.Image = strings.TrimSpace(d.Name), strings.TrimSpace(d.Image)
		if !dbdump.ValidContainerName(d.Name) {
			writeErr(w, 400, "nome do contêiner inválido: use letras, números, ponto, hífen e sublinhado (2 a 63)")
			return
		}
		if d.Port < 0 || d.Port > 65535 {
			writeErr(w, 400, "porta inválida")
			return
		}
		if len(d.Password) < 12 || len(d.Password) > 128 {
			writeErr(w, 400, "a senha do administrador do banco precisa ter de 12 a 128 caracteres")
			return
		}
		if d.Image != "" && !imageRE.MatchString(d.Image) {
			writeErr(w, 400, "imagem inválida (ex.: mysql:8.0)")
			return
		}
		if in.Overwrite {
			writeErr(w, 400, "num servidor novo não há o que sobrescrever")
			return
		}
		act.DbTarget = &pb.DbTarget{Mode: mode, ContainerName: d.Name, Port: int32(d.Port), Password: d.Password, Image: d.Image}
		dest = fmt.Sprintf("contêiner novo %s (porta %d)", d.Name, d.Port)
	case "dump_dir":
		act.DbTarget = &pb.DbTarget{Mode: mode}
		d := in.Dest
		d.Dir, d.Folder = strings.TrimSpace(d.Dir), strings.TrimSpace(d.Folder)
		if d.Dir != "" {
			if cu.User.Role != "admin" {
				writeErr(w, 403, "só administradores gravam numa pasta do servidor")
				return
			}
			clean, err := agentcore.CheckLocalDir(d.Dir)
			if err != nil {
				writeErr(w, 400, err.Error())
				return
			}
			act.DestDir, dest = clean, "arquivos do dump em "+clean
		} else {
			if d.Folder == "" {
				d.Folder = fmt.Sprintf("dumps-%d-%s", run.ID, time.Now().UTC().Format("20060102-150405"))
			}
			if !extractTargetRE.MatchString(d.Folder) || strings.Contains(d.Folder, "..") {
				writeErr(w, 400, "nome de pasta inválido: use letras, números, ponto, hífen e sublinhado")
				return
			}
			act.Target, dest = d.Folder, "arquivos do dump em restores/"+d.Folder
		}
	default:
		writeErr(w, 400, "destino desconhecido")
		return
	}
	seen := map[string]bool{}
	var desc []string
	for _, d := range in.Databases {
		d.Source, d.Target = strings.TrimSpace(d.Source), strings.TrimSpace(d.Target)
		if mode == "dump_dir" {
			d.Target = d.Source
		}
		if !dbdump.ValidName(d.Source) || !dbdump.ValidName(d.Target) {
			writeErr(w, 400, "nome de banco inválido: use letras, números, ponto, hífen e sublinhado")
			return
		}
		// no próprio servidor do job, o mesmo nome é o banco original; em outro destino, o mesmo nome é o natural
		if d.Source == d.Target && !in.Overwrite && mode == "" {
			writeErr(w, 400, "restaurar com o mesmo nome do original sobrescreve o banco: escolha outro nome ou marque sobrescrever")
			return
		}
		if seen[d.Target] {
			writeErr(w, 400, "dois bancos com o mesmo destino: "+d.Target)
			return
		}
		seen[d.Target] = true
		act.Paths = append(act.Paths, d.Source)
		if mode != "dump_dir" {
			act.Targets = append(act.Targets, d.Target)
			desc = append(desc, d.Source+" -> "+d.Target)
		} else {
			desc = append(desc, d.Source)
		}
	}
	how := "banco novo"
	if in.Overwrite {
		how = "SOBRESCREVENDO"
	}
	what := strings.Join(desc, ", ")
	if mode == "dump_dir" {
		what = "dumps: " + what
	}
	rdest := dest
	if in.Overwrite {
		rdest += " (sobrescrevendo)"
	}
	x, ok := s.sendRestore(w, r, cu, store.RestoreDatabase, run, job, t, what, rdest, act)
	if !ok {
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "run.restore_db", fmt.Sprintf("%s / %s (%s, %s)%s: %s", run.JobName, run.OutputName, how, dest, t.where(), strings.Join(desc, ", ")), s.clientIP(r))
	writeJSON(w, 202, map[string]any{"ok": true, "folder": act.Target, "dir": act.DestDir, "restore_id": x.ID})
}

// osName é o sistema do agente como as pessoas conhecem.
func osName(os string) string {
	if os == "windows" {
		return "Windows"
	}
	return "Linux"
}
