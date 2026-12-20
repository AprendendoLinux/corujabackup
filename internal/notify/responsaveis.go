package notify

// Responsáveis (0.0.85): o aviso de cada execução vem só dos destinatários do job; o aviso de offline (e o de que o
// agente voltou) vai para os responsáveis pelo agente; cada destinatário de um resumo recebe o próprio resumo, só com os
// agentes e os roteadores de que é responsável. As regras gerenciadas "job" e "offline" continuam existindo só como o
// suporte desses avisos na fila (a fila pede uma regra).

import (
	"context"
	"strconv"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

const keyConverted085 = "notify.v085_converted"

var carrierRules = map[string]store.Rule{
	"job":     {Name: "Estratégia: a cada job", Event: "run_any", Managed: "job", Enabled: true, Params: store.RuleParams{AttachPDF: true, AttachLogs: true, Timezone: DefaultTZ}},
	"offline": {Name: "Estratégia: agente offline", Event: "agent_offline", Managed: "offline", Enabled: true, Params: store.RuleParams{OfflineMin: defaultOfflineMin, Timezone: DefaultTZ}},
}

// EnsureCarrier devolve a regra gerenciada que leva os avisos de um tipo ("job" ou "offline") na fila, criando se
// ainda não existe.
func EnsureCarrier(ctx context.Context, st *store.Store, kind string) (*store.Rule, error) {
	r, err := st.ManagedRule(ctx, kind)
	if err != nil || r != nil {
		return r, err
	}
	nr := carrierRules[kind]
	nr.JobIDs, nr.ChannelIDs = []int64{}, []int64{}
	if _, err := st.CreateRule(ctx, &nr); err != nil {
		return nil, err
	}
	return st.ManagedRule(ctx, kind)
}

// ConvertResponsaveis passa a estratégia de até a 0.0.84 para o modelo de responsáveis, uma vez, sem ninguém perder
// aviso e sem aviso em dobro:
//
//   - cada job que seguia a estratégia ganha uma cópia explícita dela (destinatários e eventos); o personalizado fica
//     como estava; o "não avisar" continua sem ninguém;
//   - os destinatários de um agente com eventos de job (0.0.84, ou os que seguiam a estratégia) passam para os jobs dele;
//   - os destinatários do aviso de offline da estratégia viram responsáveis por todas as máquinas (agentes e roteadores);
//   - os destinatários de um resumo viram responsáveis pelo que ele cobria (o de todos os servidores: todos os agentes
//     e roteadores), para o resumo personalizado continuar trazendo o mesmo.
//
// Devolve quantos jobs e quantos vínculos de responsável foram criados.
func ConvertResponsaveis(ctx context.Context, st *store.Store, now time.Time) (jobs, owners int, err error) {
	set, err := st.GetSettings(ctx, keyConverted085)
	if err != nil {
		return 0, 0, err
	}
	if set[keyConverted085] == "1" {
		return 0, 0, nil
	}
	jobRule, err := st.ManagedRule(ctx, "job")
	if err != nil {
		return 0, 0, err
	}
	offRule, err := st.ManagedRule(ctx, "offline")
	if err != nil {
		return 0, 0, err
	}
	sums, err := st.ManagedRules(ctx, "summary")
	if err != nil {
		return 0, 0, err
	}
	allJobs, err := st.ListJobs(ctx)
	if err != nil {
		return 0, 0, err
	}
	links, err := st.AllAgentLinks(ctx)
	if err != nil {
		return 0, 0, err
	}
	existing, err := st.AllJobRecipients(ctx)
	if err != nil {
		return 0, 0, err
	}
	hasRec := map[int64]bool{}
	for _, r := range existing {
		hasRec[r.JobID] = true
	}

	// 1. o aviso de cada job
	for _, j := range store.TopLevel(allJobs) {
		if hasRec[j.ID] {
			continue
		}
		jn, err := st.GetJobNotify(ctx, j.ID)
		if err != nil {
			return jobs, owners, err
		}
		if jn.Mode == "off" {
			continue // "não avisar" valia para todos, inclusive os destinatários do agente
		}
		al := store.JobAlerts{AttachPDF: true, AttachLogs: true}
		var events []string
		var order []int64
		evOf := map[int64][]string{}
		add := func(cid int64, ev []string) {
			if _, ok := evOf[cid]; !ok {
				order = append(order, cid)
			}
			evOf[cid] = store.NormEvents(append(evOf[cid], ev...), store.JobEvents)
		}
		if jobRule != nil {
			al.AttachPDF, al.AttachLogs = jobRule.Params.AttachPDF, jobRule.Params.AttachLogs
		}
		if jn.Mode == "custom" {
			events = jn.Events
			for _, c := range jn.ChannelIDs {
				add(c, events)
			}
		} else if jobRule != nil {
			events = jobRule.Params.Events
			if jobRule.Enabled {
				for _, c := range jobRule.ChannelIDs {
					add(c, events)
				}
			}
		}
		for _, l := range links {
			if l.AgentID != j.AgentID {
				continue
			}
			var ev []string
			for _, e := range store.JobEvents {
				if l.Wants(e, events) {
					ev = append(ev, e)
				}
			}
			if len(ev) > 0 {
				add(l.ChannelID, ev)
			}
		}
		for _, c := range order {
			if len(evOf[c]) > 0 {
				al.Recipients = append(al.Recipients, store.JobRecipient{ChannelID: c, Events: evOf[c]})
			}
		}
		if len(al.Recipients) == 0 {
			continue
		}
		if err := st.SetJobAlerts(ctx, j.ID, al); err != nil {
			return jobs, owners, err
		}
		jobs++
	}

	// 2. os responsáveis
	agents, err := st.ListAgents(ctx)
	if err != nil {
		return jobs, owners, err
	}
	jobByID := map[int64]store.Job{}
	var routers []int64
	for _, j := range allJobs {
		jobByID[j.ID] = j
		if j.Kind == "mikrotik" && j.ParentID == nil {
			routers = append(routers, j.ID)
		}
	}
	addAgent := func(aid, cid int64) error {
		owners++
		return st.AddAgentOwner(ctx, aid, cid)
	}
	addRouter := func(jid, cid int64) error {
		owners++
		return st.AddRouterOwner(ctx, jid, cid)
	}
	// todas as máquinas: os agentes e os roteadores com backup individual
	allAgents := func(cid int64) error {
		for _, a := range agents {
			if a.RevokedAt == nil {
				if err := addAgent(a.ID, cid); err != nil {
					return err
				}
			}
		}
		for _, rj := range routers {
			if err := addRouter(rj, cid); err != nil {
				return err
			}
		}
		return nil
	}
	if offRule != nil && offRule.Enabled {
		for _, c := range offRule.ChannelIDs {
			if err := allAgents(c); err != nil {
				return jobs, owners, err
			}
		}
	}
	for _, sm := range sums {
		if !sm.Enabled {
			continue
		}
		for _, c := range sm.ChannelIDs {
			if !sm.Params.Scoped() {
				if err := allAgents(c); err != nil {
					return jobs, owners, err
				}
				continue
			}
			for _, aid := range sm.Params.AgentIDs {
				if err := addAgent(aid, c); err != nil {
					return jobs, owners, err
				}
			}
			for _, rj := range sm.Params.RouterJobIDs {
				j, ok := jobByID[rj]
				switch {
				case !ok:
				case j.ParentID == nil:
					err = addRouter(rj, c)
				default: // roteador numa etapa: segue o agente do job principal
					err = addAgent(j.AgentID, c)
				}
				if err != nil {
					return jobs, owners, err
				}
			}
		}
	}
	for _, k := range []string{"job", "offline"} {
		if _, err := EnsureCarrier(ctx, st, k); err != nil {
			return jobs, owners, err
		}
	}
	if err := st.SetSetting(ctx, keyBackSince, strconv.FormatInt(now.Unix(), 10)); err != nil {
		return jobs, owners, err
	}
	return jobs, owners, st.SetSetting(ctx, keyConverted085, "1")
}
