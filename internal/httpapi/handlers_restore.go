package httpapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/agentsrv"
	"github.com/AprendendoLinux/corujabackup/internal/bkname"
	"github.com/AprendendoLinux/corujabackup/internal/cloud"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/slug"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

var extractTargetRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// downloadRun entrega ao navegador a cópia que está na nuvem (o Server só repassa o fluxo; nada fica no disco).
func (s *Server) downloadRun(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok || s.Clouds == nil {
		writeErr(w, 400, "id inválido")
		return
	}
	run, err := s.Store.GetRun(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "execução não encontrada")
		return
	}
	job, err := s.Store.GetJob(r.Context(), run.JobID)
	if err != nil || job.CloudAccountID == nil {
		writeErr(w, 409, "esta execução não tem cópia conferida na nuvem")
		return
	}
	// de onde baixar: o storage principal e, depois, as cópias na nuvem (0.0.47); ?copy=ID escolhe uma cópia
	type source struct {
		acc  int64
		path string
	}
	var srcs []source
	copyID, _ := strconv.ParseInt(r.URL.Query().Get("copy"), 10, 64)
	isCloud := func(acc int64) bool { d, err := s.Clouds.DestConfig(r.Context(), acc); return err == nil && d == nil }
	if copyID == 0 && run.CloudStatus == "ok" && run.CloudPath != "" && isCloud(*job.CloudAccountID) {
		srcs = append(srcs, source{*job.CloudAccountID, run.CloudPath})
	}
	if cs, err := s.Store.RunCopies(r.Context(), run.ID); err == nil {
		for _, c := range cs {
			if c.Status == "ok" && c.Path != "" && c.AccountID != 0 && (copyID == 0 || c.CopyID == copyID) && isCloud(c.AccountID) {
				srcs = append(srcs, source{c.AccountID, c.Path})
			}
		}
	}
	if len(srcs) == 0 {
		if run.CloudStatus == "ok" && copyID == 0 {
			writeErr(w, 409, "este backup está num destino de rede, que o Server não acessa: use \"Trazer do destino\" para o agente buscar o arquivo")
			return
		}
		writeErr(w, 409, "esta execução não tem cópia conferida na nuvem")
		return
	}
	var body io.ReadCloser
	var size int64
	var name string
	for _, src := range srcs {
		var folder string
		folder, name = path.Split(src.path)
		body, size, err = s.Clouds.Open(r.Context(), src.acc, strings.TrimSuffix(folder, "/"), name)
		if err == nil {
			break
		}
	}
	if errors.Is(err, cloud.ErrNotFound) {
		writeErr(w, 404, "o arquivo não existe mais na nuvem (a retenção pode tê-lo removido)")
		return
	}
	if err != nil {
		writeErr(w, 502, "não foi possível baixar da nuvem: "+err.Error())
		return
	}
	defer body.Close()
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "run.download", run.JobName+" / "+name, s.clientIP(r))
	x, xerr := s.newRestore(r.Context(), cu, store.RestoreDownload, run, job, 0, "", "o arquivo do backup ("+name+"), da nuvem", "navegador", nil)
	h := w.Header()
	h.Set("Content-Type", "application/gzip")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	h.Set("Cache-Control", "no-store")
	if size > 0 {
		h.Set("Content-Length", fmt.Sprint(size))
	}
	if xerr != nil {
		_, _ = io.Copy(w, body)
		return
	}
	s.trackedCopy(r.Context(), x, w, body, size)
}

func (s *Server) runForAction(w http.ResponseWriter, r *http.Request) (*store.Run, *store.Job, bool) {
	id, ok := pathID(r)
	if !ok || s.Agents == nil {
		writeErr(w, 400, "id inválido")
		return nil, nil, false
	}
	run, err := s.Store.GetRun(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "execução não encontrada")
		return nil, nil, false
	}
	job, err := s.Store.GetJob(r.Context(), run.JobID)
	if err != nil {
		writeErr(w, 404, "o job desta execução não existe mais")
		return nil, nil, false
	}
	if !store.IsFinal(run.Status) || run.OutputName == "" {
		writeErr(w, 409, "esta execução não gerou um arquivo de backup")
		return nil, nil, false
	}
	return run, job, true
}

// reuploadRun pede ao agente que envie de novo à nuvem o arquivo local de uma execução cujo envio falhou.
func (s *Server) reuploadRun(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	run, job, ok := s.runForAction(w, r)
	if !ok {
		return
	}
	if job.CloudAccountID == nil {
		writeErr(w, 409, "o job não tem destino de nuvem")
		return
	}
	if run.OutputName == "" || job.Format == "dir" {
		writeErr(w, 409, "esta execução não tem arquivo para reenviar")
		return
	}
	// ?copy=ID: reenvia a uma cópia em outro storage (a que falhou, ou uma cópia nova que ainda não tem este backup)
	copyID, _ := strconv.ParseInt(r.URL.Query().Get("copy"), 10, 64)
	copies, err := s.Store.RunCopies(r.Context(), run.ID)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	what := ""
	if copyID != 0 {
		c, err := s.Store.CopyOf(r.Context(), job, copyID)
		if err != nil {
			writeErr(w, 404, "esta cópia não existe mais no job")
			return
		}
		for _, x := range copies {
			if x.CopyID == c.ID && x.Status == "ok" {
				writeErr(w, 409, "esta cópia já tem o arquivo conferido")
				return
			}
		}
		what = " (cópia " + strconv.FormatInt(c.ID, 10) + ")"
	} else if run.CloudStatus == "ok" {
		writeErr(w, 409, "esta execução já está na nuvem")
		return
	}
	// o arquivo do agente sai (job sem cópia local) só quando, com este envio, o principal e todas as cópias o têm
	remove := job.Keep <= 0 && (copyID != 0 && run.CloudStatus == "ok" || copyID == 0)
	for _, x := range copies {
		if x.CopyID != copyID && x.Status != "ok" {
			remove = false
		}
	}
	err = s.Agents.Action(run.AgentID, &pb.AgentAction{Kind: "reupload", RunUid: run.UID, JobId: job.ID, FileName: run.OutputName, Subdir: job.DestSubdir, CopyId: copyID, RemoveLocal: remove})
	if s.actionErr(w, err) {
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "run.reupload", run.JobName+" / "+run.OutputName+what, s.clientIP(r))
	writeJSON(w, 202, map[string]bool{"ok": true})
}

// extractRun pede ao agente que extraia o backup (arquivo local) para <pasta de backups>/restores/<nome>.
func (s *Server) extractRun(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	run, job, ok := s.runForAction(w, r)
	if !ok {
		return
	}
	var in struct {
		Target string `json:"target"`
		Open   bool   `json:"open_perms"` // tudo o que for extraído sai com permissão 777
	}
	if r.ContentLength > 0 && !decode(w, r, &in) {
		return
	}
	if in.Open && !s.openPermsAgentOK(w, r, run.AgentID) {
		return
	}
	in.Target = strings.TrimSpace(in.Target)
	if in.Target == "" {
		in.Target = fmt.Sprintf("run-%d-%s", run.ID, time.Now().UTC().Format("20060102-150405"))
	}
	if !extractTargetRE.MatchString(in.Target) || strings.Contains(in.Target, "..") {
		writeErr(w, 400, "nome de pasta inválido: use letras, números, ponto, hífen e sublinhado")
		return
	}
	act := &pb.AgentAction{Kind: "extract", RunUid: run.UID, JobId: job.ID, FileName: run.OutputName, Subdir: job.DestSubdir, Target: in.Target, Sha256: run.SHA256, OpenPerms: in.Open}
	if _, inc, _ := bkname.Parse(run.OutputName, runPrefix(job, run.OutputName)); inc {
		// incremental: o agente precisa do full e de todos os incrementais anteriores da cadeia, em ordem
		chain, shas, msg := s.chainFor(r, job, run)
		if msg != "" {
			writeErr(w, 409, msg)
			return
		}
		act.Chain, act.ChainSha256 = chain, shas
	}
	dest := "pasta restores/" + in.Target
	if in.Open {
		dest += " (permissões 777)"
	}
	x, ok := s.sendRestore(w, r, cu, store.RestoreExtract, run, job, target{agent: run.AgentID, subdir: job.DestSubdir}, "o backup inteiro", dest, act)
	if !ok {
		return
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "run.extract", run.JobName+" / "+run.OutputName+" -> "+in.Target+map[bool]string{true: " (permissões 777)"}[in.Open], s.clientIP(r))
	writeJSON(w, 202, map[string]any{"target": in.Target, "restore_id": x.ID})
}

// runPrefix é o prefixo com que o backup foi gravado (o do próprio nome): a cadeia continua certa mesmo depois de o
// agente ou o job mudar de nome. O formato novo (<agente>_<job>) também aceita os nomes antigos do mesmo job.
func runPrefix(job *store.Job, name string) string {
	if p, ok := bkname.PrefixOf(name); ok {
		return p
	}
	return slug.Of(job.Name)
}

// chainFor monta a cadeia (full + incrementais até run) a partir das execuções bem-sucedidas do job.
func (s *Server) chainFor(r *http.Request, job *store.Job, run *store.Run) ([]string, []string, string) {
	runs, err := s.Store.ListRuns(r.Context(), job.ID, "", 5000)
	if err != nil {
		return nil, nil, "erro interno"
	}
	var files []bkname.File
	sha := map[string]string{}
	for _, x := range runs {
		if (x.Status == "ok" || x.Status == "warning") && x.OutputName != "" {
			files = append(files, bkname.File{Name: x.OutputName})
			sha[x.OutputName] = x.SHA256
		}
	}
	prefix := runPrefix(job, run.OutputName)
	chain := bkname.ChainUpTo(files, prefix, run.OutputName)
	if len(chain) == 0 {
		return nil, nil, "esta execução não terminou bem e não pode ser restaurada"
	}
	if _, inc, _ := bkname.Parse(chain[0], prefix); inc {
		return nil, nil, "a cadeia deste incremental está incompleta: o backup full dela não está mais no histórico"
	}
	shas := make([]string, len(chain))
	for i, n := range chain {
		shas[i] = sha[n]
	}
	return chain, shas, ""
}

func (s *Server) actionErr(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, agentsrv.ErrOffline):
		writeErr(w, 409, "o agente está offline")
	default:
		writeErr(w, 502, err.Error())
	}
	return true
}
