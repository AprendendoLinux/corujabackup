package httpapi

// Restaurações com registro próprio (0.0.65): cada pedido vira uma linha em restores (quem, quando, o quê, para onde,
// andamento, log e resultado), mostrada na aba "Restaurações" do Histórico. O agente informa pelo uid da ação.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/agentsrv"
	"github.com/AprendendoLinux/corujabackup/internal/auth"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// newRestore prepara o registro de uma restauração e marca a ação com o uid dele (e com o tamanho de cada arquivo da
// cadeia, para o andamento). agentID/agentName: quem executa (0 = o próprio Server).
func (s *Server) newRestore(ctx context.Context, cu *ctxUser, kind string, run *store.Run, job *store.Job, agentID int64, agentName, what, dest string, act *pb.AgentAction) (*store.Restore, error) {
	if agentName == "" && agentID != 0 {
		if agentID == run.AgentID {
			agentName = run.AgentName
		} else if a, err := s.Store.AgentByID(ctx, agentID); err == nil {
			agentName = a.Name
		}
	}
	x := &store.Restore{UID: auth.NewUUID(), Kind: kind, RunID: run.ID, JobID: job.ID, JobName: run.JobName, JobKind: job.Kind,
		BackupName: run.OutputName, BackupAt: run.StartedAt, SourceAgentID: run.AgentID, SourceAgentName: run.AgentName,
		AgentID: agentID, AgentName: agentName, What: what, Destination: dest}
	if cu != nil {
		x.UserID, x.Username = cu.User.ID, cu.User.Username
	}
	if act == nil {
		x.Status = "running"
	}
	if err := s.Store.CreateRestore(ctx, x); err != nil {
		return nil, err
	}
	if act != nil {
		act.ActionUid = x.UID
		names := append([]string{run.OutputName}, act.Chain...)
		sizes := s.Store.RunSizes(ctx, job.ID, names)
		act.Size = sizes[run.OutputName]
		if act.Size == 0 {
			act.Size = run.BytesOutput
		}
		act.ChainSize = nil
		for _, n := range act.Chain {
			act.ChainSize = append(act.ChainSize, sizes[n])
		}
	}
	line := fmt.Sprintf("pedido por %s: %s", x.Username, what)
	if dest != "" {
		line += " → " + dest
	}
	_ = s.Store.AddRestoreLog(ctx, x.ID, store.RunLog{At: time.Now().UTC(), Level: "info", Text: line})
	return x, nil
}

// sendRestore registra e envia a ação; se o agente não receber, o registro é desfeito e o erro vai ao navegador.
func (s *Server) sendRestore(w http.ResponseWriter, r *http.Request, cu *ctxUser, kind string, run *store.Run, job *store.Job, t target, what, dest string, act *pb.AgentAction) (*store.Restore, bool) {
	x, err := s.newRestore(r.Context(), cu, kind, run, job, t.agent, t.name, what, dest, act)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return nil, false
	}
	if s.actionErr(w, s.Agents.Action(t.agent, act)) {
		_ = s.Store.DeleteRestore(r.Context(), x.ID)
		return nil, false
	}
	return x, true
}

// ---------------------------------------------------------------- consulta

// listRestores: ?active=1 (só as em andamento) ou ?agent= (origem ou destino), ?job=1,2,3, ?run=, ?status=, ?from=, ?to= (AAAA-MM-DD), ?tz=, ?limit=.
func (s *Server) listRestores(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	q := r.URL.Query()
	if q.Get("active") == "1" { // as em andamento (Painel)
		all, err := s.Store.RunningRestores(r.Context())
		if err != nil {
			writeErr(w, 500, "erro interno")
			return
		}
		list := []store.Restore{}
		for _, x := range all {
			if cu.Scope.Agent(x.SourceAgentID) {
				list = append(list, x)
			}
		}
		writeJSON(w, 200, map[string]any{"restores": list})
		return
	}
	f := store.RestoreFilter{Status: q.Get("status"), Scope: &cu.Scope}
	f.AgentID, _ = strconv.ParseInt(q.Get("agent"), 10, 64)
	f.RunID, _ = strconv.ParseInt(q.Get("run"), 10, 64)
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	for _, p := range strings.Split(q.Get("job"), ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64); err == nil && id > 0 && len(f.JobIDs) < 200 {
			f.JobIDs = append(f.JobIDs, id)
		}
	}
	switch f.Status {
	case "", "queued", "running", "ok", "failed", "canceled":
	default:
		writeErr(w, 400, "estado inválido")
		return
	}
	from, to, perr := periodParams(q.Get("from"), q.Get("to"), q.Get("tz"))
	if perr != "" {
		writeErr(w, 400, perr)
		return
	}
	if !from.IsZero() {
		f.From, f.To = from, to.AddDate(0, 0, 1)
	}
	list, err := s.Store.ListRestores(r.Context(), f)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	writeJSON(w, 200, map[string]any{"restores": list})
}

// getRestore devolve uma restauração e o log (?after=seq para só o que é novo).
func (s *Server) getRestore(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	x, err := s.Store.RestoreByID(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "restauração não encontrada")
		return
	}
	after, _ := strconv.Atoi(r.URL.Query().Get("after"))
	logs, _ := s.Store.RestoreLogsAfter(r.Context(), id, after, 5000)
	writeJSON(w, 200, map[string]any{"restore": x, "logs": logs})
}

// cancelRestore pede ao agente que pare: o que já foi restaurado fica.
func (s *Server) cancelRestore(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "id inválido")
		return
	}
	x, err := s.Store.RestoreByID(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "restauração não encontrada")
		return
	}
	if x.UserID != cu.User.ID && cu.User.Role != "admin" {
		writeErr(w, 403, "só quem pediu a restauração (ou um administrador) pode cancelá-la")
		return
	}
	if x.Status != "queued" && x.Status != "running" {
		writeErr(w, 409, "esta restauração já terminou")
		return
	}
	if x.Kind == store.RestoreMikrotik && x.Phase == "rebooting" {
		writeErr(w, 409, "o roteador já está reiniciando com a configuração do backup: não há mais o que cancelar")
		return
	}
	_ = s.Store.RequestRestoreCancel(r.Context(), id)
	if x.AgentID == 0 { // download da nuvem, pelo próprio Server
		cancelServerRestore(x.UID)
	} else if err := s.Agents.CancelRun(x.AgentID, x.UID, false); err != nil && !errors.Is(err, agentsrv.ErrOffline) {
		writeErr(w, 422, err.Error())
		return
	}
	_ = s.Store.AddRestoreLog(r.Context(), id, store.RunLog{At: time.Now().UTC(), Level: "warn", Text: "cancelamento pedido por " + cu.User.Username})
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "restore.cancel", fmt.Sprintf("#%d %s / %s", x.ID, x.JobName, x.BackupName), s.clientIP(r))
	writeJSON(w, 202, map[string]bool{"ok": true})
}

// ---------------------------------------------------------------- download da nuvem, pelo Server

var serverRestores = struct {
	m map[string]context.CancelFunc
	c chan struct{}
}{m: map[string]context.CancelFunc{}, c: make(chan struct{}, 1)}

func cancelServerRestore(uid string) {
	serverRestores.c <- struct{}{}
	f := serverRestores.m[uid]
	<-serverRestores.c
	if f != nil {
		f()
	}
}

// trackedCopy copia body para w registrando o andamento na restauração x (a cada 2 s) e o resultado.
func (s *Server) trackedCopy(ctx context.Context, x *store.Restore, w io.Writer, body io.Reader, size int64) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	serverRestores.c <- struct{}{}
	serverRestores.m[x.UID] = cancel
	<-serverRestores.c
	defer func() {
		serverRestores.c <- struct{}{}
		delete(serverRestores.m, x.UID)
		<-serverRestores.c
	}()
	var n atomic.Int64
	start := time.Now()
	report := func() {
		done := n.Load()
		p := &store.Progress{Done: done, Total: size, Unit: "bytes"}
		pct := 0
		if size > 0 {
			pct = int(done * 100 / size)
		}
		if el := time.Since(start).Seconds(); el > 1 {
			p.Rate = int64(float64(done) / el)
			if size > done && p.Rate > 0 {
				p.ETA = (size - done) / p.Rate
			}
		}
		_ = s.Store.ApplyRestore(ctx, 0, x.UID, store.RestoreUpdate{State: "running", Phase: "sending", Pct: pct, Progress: p, Bytes: done})
	}
	stop := make(chan struct{})
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				report()
			}
		}
	}()
	_, err := io.Copy(w, &countReader{r: ctxReader{ctx, body}, n: &n})
	close(stop)
	u := store.RestoreUpdate{State: "ok", Bytes: n.Load(), Items: 1}
	switch {
	case ctx.Err() != nil:
		u.State, u.Message = "canceled", "cancelado pelo usuário"
	case err != nil:
		u.State, u.Message = "failed", "o envio ao navegador parou: "+err.Error()
	}
	line := fmt.Sprintf("enviado ao navegador: %s", humanBytes(n.Load()))
	if u.State != "ok" {
		line = u.Message
	}
	u.Lines = []store.RunLog{{At: time.Now().UTC(), Level: map[bool]string{true: "info", false: "warn"}[u.State == "ok"], Text: line}}
	_ = s.Store.ApplyRestore(context.WithoutCancel(ctx), 0, x.UID, u)
}

type countReader struct {
	r io.Reader
	n *atomic.Int64
}

func (c *countReader) Read(p []byte) (int, error) {
	k, err := c.r.Read(p)
	c.n.Add(int64(k))
	return k, err
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func humanBytes(n int64) string {
	const u = 1024
	if n < u {
		return fmt.Sprintf("%d B", n)
	}
	d, e := int64(u), 0
	for m := n / u; m >= u; m /= u {
		d *= u
		e++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(d), "KMGTPE"[e])
}
