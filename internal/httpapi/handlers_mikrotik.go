package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/mikrotik"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/store"
	"google.golang.org/protobuf/proto"
)

// mtIn é o roteador informado no job. Senhas e chave vazias = manter as já salvas.
type mtIn struct {
	Host            string `json:"host"`
	Port            int    `json:"port"`
	User            string `json:"user"`
	Password        string `json:"password"`
	PrivateKey      string `json:"private_key"`
	HostKey         string `json:"host_key"`
	Export          bool   `json:"export"`
	ExportSensitive bool   `json:"export_sensitive"`
	Binary          bool   `json:"binary"`
	BackupPassword  string `json:"backup_password"`
}

func buildMikrotik(in *mtIn, old *mikrotik.Config) (mikrotik.Config, string) {
	c := mikrotik.Config{Host: in.Host, Port: in.Port, User: in.User, Password: in.Password, PrivateKey: strings.TrimSpace(in.PrivateKey), HostKey: strings.TrimSpace(in.HostKey),
		Export: in.Export, ExportSensitive: in.ExportSensitive, Binary: in.Binary, BackupPassword: in.BackupPassword}
	if old != nil && strings.EqualFold(strings.TrimSpace(old.Host), strings.TrimSpace(c.Host)) && old.User == strings.TrimSpace(c.User) {
		if c.Password == "" && c.PrivateKey == "" {
			c.Password, c.PrivateKey = old.Password, old.PrivateKey
		}
		if c.Binary && c.BackupPassword == "" {
			c.BackupPassword = old.BackupPassword
		}
	}
	if err := c.Normalize(); err != nil {
		return c, err.Error()
	}
	if c.HostKey != "" && !strings.HasPrefix(c.HostKey, "SHA256:") {
		return c, "impressão digital do roteador inválida"
	}
	return c, ""
}

func mikrotikView(c *mikrotik.Config) map[string]any {
	if c == nil {
		return nil
	}
	return map[string]any{"host": c.Host, "port": c.Port, "user": c.User, "password_set": c.Password != "", "key_set": c.PrivateKey != "",
		"host_key": c.HostKey, "export": c.Export, "export_sensitive": c.ExportSensitive, "binary": c.Binary, "backup_password_set": c.BackupPassword != ""}
}

// mikrotikTest pede ao agente que conecte no roteador e leia a identificação (devolve também a impressão digital
// vista, para o usuário confirmar no primeiro contato). Senhas vazias reaproveitam as do job informado.
func (s *Server) mikrotikTest(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	id, ok := pathID(r)
	var in struct {
		Mikrotik mtIn  `json:"mikrotik"`
		JobID    int64 `json:"job_id"`
	}
	if !ok || !decode(w, r, &in) {
		if !ok {
			writeErr(w, 400, "id inválido")
		}
		return
	}
	var old *mikrotik.Config
	if in.JobID > 0 && s.Box != nil {
		if j, err := s.Store.GetJob(r.Context(), in.JobID); err == nil && j.AgentID == id {
			old, _ = j.OpenMikrotik(s.Box)
		}
	}
	cfg, msg := buildMikrotik(&in.Mikrotik, old)
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if a, err := s.Store.AgentByID(r.Context(), id); err == nil && a.AgentVersion != "" && !versionAtLeast(a.AgentVersion, [3]int{0, 0, 22}) {
		writeErr(w, 422, "o agente "+a.Name+" (versão "+a.AgentVersion+") não faz backup de MikroTik: atualize-o para a versão 0.0.22 ou mais nova")
		return
	}
	payload, _ := json.Marshal(cfg)
	s.agentCall(w, r, id, "mikrotik_test", payload, 75*time.Second)
}

// applyMikrotik valida e cifra o roteador de um job de MikroTik.
func (s *Server) applyMikrotik(j *store.Job, in *mtIn, agentVersion, agentName string) string {
	var old *mikrotik.Config
	if j.DBSealed != "" && s.Box != nil {
		old, _ = j.OpenMikrotik(s.Box)
	}
	if in == nil && old == nil {
		return "informe o roteador MikroTik"
	}
	if agentVersion != "" && !versionAtLeast(agentVersion, [3]int{0, 0, 22}) {
		return "o agente " + agentName + " (versão " + agentVersion + ") não faz backup de MikroTik: atualize-o para a versão 0.0.22 ou mais nova"
	}
	if in != nil {
		if s.Box == nil {
			return "chave de criptografia indisponível"
		}
		cfg, msg := buildMikrotik(in, old)
		if msg != "" {
			return msg
		}
		if cfg.HostKey == "" {
			return "teste a conexão com o roteador e confirme a impressão digital dele antes de salvar"
		}
		sealed, err := store.SealMikrotik(s.Box, cfg)
		if err != nil {
			return "não foi possível proteger as credenciais"
		}
		j.DBSealed = sealed
	}
	j.Paths, j.Excludes, j.BackupMode = []string{}, []string{}, "full"
	return ""
}

// ---------------------------------------------------------------- restauração no equipamento (0.0.65)

func mikrotikRun(w http.ResponseWriter, job *store.Job) bool {
	if job.Kind != "mikrotik" {
		writeErr(w, 409, "esta execução não é de um job de MikroTik")
		return false
	}
	return true
}

// runMembers lista os arquivos de dentro de um backup (config.rsc, o .backup...), para baixar ou restaurar.
func (s *Server) runMembers(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	run, job, ok := s.runForAction(w, r)
	if !ok || !mikrotikRun(w, job) {
		return
	}
	t, ok := s.pickTarget(w, r, cu, job, run)
	if !ok {
		return
	}
	if a, err := s.Store.AgentByID(r.Context(), t.agent); err == nil && a.AgentVersion != "" && !versionAtLeast(a.AgentVersion, otherServerAgent) {
		writeErr(w, 422, "o agente "+a.Name+" (versão "+a.AgentVersion+") não abre o backup do MikroTik pela interface: atualize-o para a versão 0.0.65 ou mais nova")
		return
	}
	req := map[string]any{"job_id": job.ID, "archive": run.OutputName, "subdir": t.subdir, "sha256": run.SHA256}
	if t.source != nil {
		b, _ := proto.Marshal(t.source)
		req["source"] = b
	}
	payload, _ := json.Marshal(req)
	s.agentCall(w, r, t.agent, "archive_members", payload, 3*time.Minute)
}

// restoreMikrotik aplica um arquivo do backup num roteador: o do job ou outro. Só administradores, com confirmação.
func (s *Server) restoreMikrotik(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	run, job, ok := s.runForAction(w, r)
	if !ok || !mikrotikRun(w, job) {
		return
	}
	if cu.User.Role != "admin" {
		writeErr(w, 403, "só administradores restauram a configuração de um roteador")
		return
	}
	t, ok := s.pickTarget(w, r, cu, job, run)
	if !ok {
		return
	}
	if a, err := s.Store.AgentByID(r.Context(), t.agent); err == nil && a.AgentVersion != "" && !versionAtLeast(a.AgentVersion, otherServerAgent) {
		writeErr(w, 422, "o agente "+a.Name+" (versão "+a.AgentVersion+") não restaura no roteador: atualize-o para a versão 0.0.65 ou mais nova")
		return
	}
	var in struct {
		File           string `json:"file"`
		Mode           string `json:"mode"`
		BackupPassword string `json:"backup_password"`
		Router         *struct {
			Other      bool   `json:"other"` // outro roteador (senão, o do job)
			Host       string `json:"host"`
			Port       int    `json:"port"`
			User       string `json:"user"`     // vazio = o usuário do job
			Password   string `json:"password"` // com User: a senha desse usuário
			PrivateKey string `json:"private_key"`
			HostKey    string `json:"host_key"` // outro roteador: a impressão digital conferida no teste
		} `json:"router"`
		Confirm string `json:"confirm"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.File = strings.TrimSpace(in.File)
	if in.File == "" || len(in.File) > 255 || strings.ContainsAny(in.File, "/\\\x00") {
		writeErr(w, 400, "escolha o arquivo do backup")
		return
	}
	modes := map[string]string{mikrotik.ModeBackupLoad: "carregar o .backup", mikrotik.ModeResetApply: "zerar e aplicar o .rsc", mikrotik.ModeImport: "importar o .rsc"}
	if modes[in.Mode] == "" {
		writeErr(w, 400, "modo de restauração desconhecido")
		return
	}
	if strings.TrimSpace(in.Confirm) != "RESTAURAR" {
		writeErr(w, 400, "para confirmar, digite RESTAURAR")
		return
	}
	jc, err := job.OpenMikrotik(s.Box)
	if err != nil || jc == nil {
		writeErr(w, 500, "não foi possível ler a configuração do roteador do job")
		return
	}
	act := &pb.AgentAction{Kind: "restore_mikrotik", RunUid: run.UID, JobId: job.ID, FileName: run.OutputName, Subdir: t.subdir, Sha256: run.SHA256, SourceJob: t.source,
		Mikrotik: &pb.MikrotikRestore{File: in.File, Mode: in.Mode, BackupPassword: in.BackupPassword}}
	other := in.Router != nil && in.Router.Other
	where := "roteador do job (" + jc.Host + ")"
	if other {
		rt := in.Router
		c, msg := buildMikrotik(&mtIn{Host: rt.Host, Port: rt.Port, User: rt.User, Password: rt.Password, PrivateKey: rt.PrivateKey, HostKey: rt.HostKey, Export: true}, nil)
		if msg != "" {
			writeErr(w, 400, msg)
			return
		}
		if c.HostKey == "" {
			writeErr(w, 400, "teste a conexão com o outro roteador e confirme a impressão digital dele")
			return
		}
		act.Mikrotik.Router = &pb.MikrotikSpec{Host: c.Host, Port: int32(c.Port), User: c.User, Password: c.Password, PrivateKey: c.PrivateKey, HostKey: c.HostKey}
		where = "outro roteador: " + c.Host
		if c.Port != 0 && c.Port != 22 {
			where += fmt.Sprintf(":%d", c.Port)
		}
	} else if in.Router != nil && strings.TrimSpace(in.Router.User) != "" { // o roteador do job, com outro usuário (ex.: o admin, para zerar)
		u := strings.TrimSpace(in.Router.User)
		if in.Router.Password == "" && in.Router.PrivateKey == "" {
			writeErr(w, 400, "informe a senha do usuário "+u)
			return
		}
		act.Mikrotik.Router = &pb.MikrotikSpec{User: u, Password: in.Router.Password, PrivateKey: strings.TrimSpace(in.Router.PrivateKey)}
		where += ", com o usuário " + u
	}
	x, ok := s.sendRestore(w, r, cu, store.RestoreMikrotik, run, job, t, in.File+" ("+modes[in.Mode]+")", where, act)
	if !ok {
		return
	}
	if !other { // o roteador do job: se a chave SSH mudar, o job passa a confiar na nova (com registro)
		s.Agents.WatchMikrotikKey(x.UID, job.ID)
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "run.restore_mikrotik", fmt.Sprintf("%s / %s: %s (%s) -> %s%s", run.JobName, run.OutputName, in.File, modes[in.Mode], where, t.where()), s.clientIP(r))
	writeJSON(w, 202, map[string]any{"ok": true, "restore_id": x.ID})
}
