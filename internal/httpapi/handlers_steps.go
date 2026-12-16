package httpapi

// Jobs com várias etapas (0.0.34): o job principal (kind "group") guarda nome, agente, agenda, storage e retenção; cada
// etapa (arquivos, banco de dados ou MikroTik) é um job filho que herda tudo isso, sem agenda própria, com o próprio
// arquivo de backup, cadeia, catálogo e restauração (o mesmo código dos jobs simples). Salvar o principal reconcilia as
// etapas: cria as novas, atualiza as existentes e apaga as que saíram (com o histórico delas).
//
// Storage por etapa (0.0.58): o storage do principal é o padrão; uma etapa pode ter o próprio (ou nenhum), e cada
// cópia em outro storage pode valer só para algumas etapas.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

const kindGroup = "group"

// groupAgent: jobs com várias etapas chegaram na 0.0.34 do agente.
var groupAgent = [3]int{0, 0, 34}

var stepLabelRE = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._-]{0,39}$`)

const maxSteps = 20

type stepIn struct {
	ID          *int64    `json:"id"`
	Label       string    `json:"label"`
	Kind        string    `json:"kind"` // files | database | mikrotik
	Paths       *[]string `json:"paths"`
	Excludes    *[]string `json:"excludes"`
	BackupMode  *string   `json:"backup_mode"`
	FullWeekday *int      `json:"full_weekday"`
	Format      *string   `json:"format"`
	DB          *dbIn     `json:"db"`
	Mikrotik    *mtIn     `json:"mikrotik"`
	// Storage: nil = mantém o que a etapa já tinha (o padrão do principal ou o próprio).
	Storage *stepStorage `json:"storage"`
}

// stepStorage é o storage de uma etapa: o padrão do job (Own false) ou o próprio (CloudAccountID 0 = nenhum, só a
// cópia local no agente).
type stepStorage struct {
	Own            bool   `json:"own"`
	CloudAccountID int64  `json:"cloud_account_id"`
	CloudFolder    string `json:"cloud_folder"`
	CloudKeep      int    `json:"cloud_keep"`
	CloudKeepDays  int    `json:"cloud_keep_days"`
	CloudDirect    bool   `json:"cloud_direct"`
	DestAccessID   *int64 `json:"dest_access_id"`
	DestShare      string `json:"dest_share"`
	DestBase       string `json:"dest_base"`
}

// saveGroup valida e grava um job com várias etapas (o principal e as etapas). Tudo é validado antes de gravar.
func (s *Server) saveGroup(ctx context.Context, parent *store.Job, in jobIn, isNew bool) (int64, int, string) {
	oldAgent := parent.AgentID
	if msg := s.applyJobIn(ctx, parent, in); msg != "" {
		return 0, 400, msg
	}
	var existing []store.Job
	if !isNew {
		var err error
		if existing, err = s.Store.JobSteps(ctx, parent.ID); err != nil {
			return 0, 500, "erro interno"
		}
	}
	if in.Steps == nil {
		if isNew {
			return 0, 400, "inclua pelo menos uma etapa (pastas e arquivos, banco de dados ou MikroTik)"
		}
		ins := make([]stepIn, 0, len(existing)) // sem "steps": só os campos do principal mudaram; as etapas seguem iguais
		for _, e := range existing {
			id := e.ID
			ins = append(ins, stepIn{ID: &id, Label: e.StepLabel, Kind: e.Kind})
		}
		in.Steps = &ins
	}
	steps := *in.Steps
	if len(steps) == 0 || len(steps) > maxSteps {
		return 0, 400, fmt.Sprintf("o job precisa de 1 a %d etapas", maxSteps)
	}
	byID := map[int64]store.Job{}
	for _, e := range existing {
		byID[e.ID] = e
	}
	seen, used := map[string]bool{}, map[int64]bool{}
	children := make([]*store.Job, 0, len(steps))
	incremental, fullDay := false, 0
	for i, st := range steps {
		st.Label = strings.TrimSpace(st.Label)
		if !stepLabelRE.MatchString(st.Label) {
			return 0, 400, fmt.Sprintf("etapa %d: dê um nome à etapa (até 40 caracteres: letras, números, espaço, ponto, hífen ou sublinhado)", i+1)
		}
		if seen[strings.ToLower(st.Label)] {
			return 0, 400, "há duas etapas com o nome \"" + st.Label + "\""
		}
		seen[strings.ToLower(st.Label)] = true
		child := &store.Job{Kind: st.Kind, Keep: parent.Keep}
		if st.ID != nil {
			old, ok := byID[*st.ID]
			if !ok || used[*st.ID] {
				return 0, 400, fmt.Sprintf("etapa %d: não pertence a este job", i+1)
			}
			used[*st.ID] = true
			child = &old
			if st.Kind != "" && st.Kind != child.Kind {
				return 0, 400, "etapa \"" + st.Label + "\": o tipo de uma etapa não pode mudar (remova-a e crie outra)"
			}
		}
		if child.Kind != "files" && child.Kind != "database" && child.Kind != "mikrotik" {
			return 0, 400, "etapa \"" + st.Label + "\": tipo inválido (files, database ou mikrotik)"
		}
		own := child.OwnStorage
		if st.Storage != nil {
			own = st.Storage.Own
		}
		noStore := (!own && parent.CloudAccountID == nil) || (own && (st.Storage != nil && st.Storage.CloudAccountID == 0 || st.Storage == nil && child.CloudAccountID == nil))
		if noStore && parent.Keep == 0 {
			return 0, 400, "etapa \"" + st.Label + "\": sem storage, o backup fica só no agente; em Cópia local, mantenha pelo menos 1 cópia"
		}
		ci := s.stepJobIn(parent, st, own, child.ID == 0)
		if msg := s.applyJobIn(ctx, child, ci); msg != "" {
			return 0, 400, "etapa \"" + st.Label + "\": " + msg
		}
		child.OwnStorage = own
		child.Enabled = false // quem tem agenda é o principal
		child.StepLabel, child.StepPos = st.Label, i
		if child.Kind == "files" && child.BackupMode == "incremental" && !incremental {
			incremental, fullDay = true, child.FullWeekday
		}
		children = append(children, child)
	}
	copies, copySteps, msg := s.buildCopies(ctx, parent, in.Copies, children)
	if msg != "" {
		return 0, 400, msg
	}
	parent.BackupMode, parent.FullWeekday = "full", 0
	if incremental { // o botão "Executar agora" oferece full/incremental quando alguma etapa de arquivos é incremental
		parent.BackupMode, parent.FullWeekday = "incremental", fullDay
		if msg := fullDayOutOfSchedule(parent.Cron, parent.Timezone, fullDay); msg != "" {
			return 0, 400, msg
		}
	}

	// grava: o principal, as etapas (novas e alteradas) e apaga as que saíram
	dup := func(err error) (int64, int, string) {
		if errors.Is(err, store.ErrDuplicate) {
			return 0, 409, "já existe um job com esse nome (ou com o nome de uma das etapas) neste agente"
		}
		return 0, 500, "erro interno"
	}
	if isNew {
		id, err := s.Store.CreateJob(ctx, parent)
		if err != nil {
			return dup(err)
		}
		parent.ID = id
	} else if err := s.Store.UpdateJob(ctx, parent); err != nil {
		return dup(err)
	}
	for _, c := range children {
		c.ParentID = &parent.ID
		var err error
		if c.ID == 0 {
			c.ID, err = s.Store.CreateJob(ctx, c) // o id vale para as etapas das cópias, logo abaixo
		} else {
			err = s.Store.UpdateJob(ctx, c)
		}
		if err != nil {
			if isNew {
				_ = s.Store.DeleteJob(ctx, parent.ID) // não deixa um job pela metade (as etapas saem junto)
			}
			return dup(err)
		}
	}
	for _, e := range existing {
		if !used[e.ID] {
			_ = s.Store.DeleteJob(ctx, e.ID)
		}
	}
	// as etapas de cada cópia, agora com os ids (as novas acabaram de ser criadas)
	ids := map[string]int64{}
	for _, c := range children {
		ids[strings.ToLower(c.StepLabel)] = c.ID
	}
	for i := range copies {
		copies[i].Steps = nil
		if i < len(copySteps) {
			for _, name := range copySteps[i] {
				copies[i].Steps = append(copies[i].Steps, ids[strings.ToLower(name)])
			}
		}
	}
	if err := s.Store.ReplaceJobCopies(ctx, parent.ID, copies); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return 0, 400, "uma das cópias não pertence a este job"
		}
		return 0, 500, "erro interno"
	}
	s.pushAgent(ctx, parent.AgentID)
	if oldAgent != 0 && oldAgent != parent.AgentID {
		s.pushAgent(ctx, oldAgent)
	}
	return parent.ID, 0, ""
}

// stepJobIn monta a definição de uma etapa: herda do principal nome, agente, agenda, pasta local e cópias; o storage é o
// do principal ou, com own, o da própria etapa (st.Storage; sem ele, fica o que a etapa já tinha).
func (s *Server) stepJobIn(parent *store.Job, st stepIn, own, isNew bool) jobIn {
	name := parent.Name + " - " + strings.TrimSpace(st.Label)
	enabled := false
	ci := jobIn{Name: &name, AgentID: &parent.AgentID, Enabled: &enabled, Cron: &parent.Cron, Timezone: &parent.Timezone,
		DestSubdir: &parent.DestSubdir, Keep: &parent.Keep,
		Paths: st.Paths, Excludes: st.Excludes, BackupMode: st.BackupMode, FullWeekday: st.FullWeekday, Format: st.Format, DB: st.DB, Mikrotik: st.Mikrotik}
	switch {
	case own && st.Storage != nil && st.Storage.CloudAccountID > 0:
		o := st.Storage
		id, acc := o.CloudAccountID, int64(0)
		if o.DestAccessID != nil {
			acc = *o.DestAccessID
		}
		folder := strings.TrimSpace(o.CloudFolder)
		if folder == "" { // pasta automática: a do job principal (os arquivos de cada etapa têm nomes próprios)
			folder = autoCloudFolder(s.agentName(parent.AgentID), parent.Name)
		}
		ci.CloudAccountID, ci.CloudFolder, ci.CloudKeep, ci.CloudKeepDays, ci.CloudDirect = &id, &folder, &o.CloudKeep, &o.CloudKeepDays, &o.CloudDirect
		ci.DestAccessID, ci.DestShare, ci.DestBase = &acc, &o.DestShare, &o.DestBase
	case own && st.Storage != nil, own && isNew:
		ci.ClearCloud = true // nenhum storage: só a cópia local no agente
	case own:
		// mantém o storage próprio que a etapa já tinha
	case parent.CloudAccountID != nil:
		ci.CloudAccountID = parent.CloudAccountID
		ci.CloudFolder, ci.CloudKeep, ci.CloudKeepDays, ci.CloudDirect = &parent.CloudFolder, &parent.CloudKeep, &parent.CloudKeepDays, &parent.CloudDirect
		acc := int64(0)
		if parent.DestAccessID != nil {
			acc = *parent.DestAccessID
		}
		ci.DestAccessID, ci.DestShare, ci.DestBase = &acc, &parent.DestShare, &parent.DestBase
	default:
		ci.ClearCloud = true
	}
	if st.Kind != "files" && st.Kind != "" {
		mode := "full"
		ci.BackupMode = &mode // bancos e roteadores são sempre completos
	}
	return ci
}

// agentName devolve o nome do agente (para a pasta automática), ou "agente".
func (s *Server) agentName(id int64) string {
	if a, err := s.Store.AgentByID(context.Background(), id); err == nil {
		return a.Name
	}
	return "agente"
}
