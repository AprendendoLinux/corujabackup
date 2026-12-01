package notify

import (
	"context"
	"sort"

	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// ConvertLegacyRules passa as regras avulsas (de antes da estratégia) para a estratégia, uma vez: os avisos de
// execução sem filtro de job viram o "a cada job" (eventos e listas somados), os com filtro viram o ajuste daqueles jobs;
// os relatórios diários viram o resumo (um horário por regra); os alertas de agente offline, o "agente offline". As
// regras avulsas são apagadas depois. Com a estratégia já criada, não faz nada.
func ConvertLegacyRules(ctx context.Context, st *store.Store) (int, error) {
	rules, err := st.ListRules(ctx)
	if err != nil {
		return 0, err
	}
	var legacy []store.Rule
	for _, r := range rules {
		if r.Managed != "" {
			return 0, nil // a estratégia já existe
		}
		legacy = append(legacy, r)
	}
	if len(legacy) == 0 {
		return 0, nil
	}
	ev := map[string]string{"run_failed": "failed", "run_warning": "warning", "run_ok": "ok"}
	job := &store.Rule{Name: "Estratégia: a cada job", Event: "run_any", Managed: "job", Params: store.RuleParams{Timezone: DefaultTZ}}
	sum := &store.Rule{Name: "Estratégia: resumo consolidado", Event: "daily_report", Managed: "summary", Params: store.RuleParams{Timezone: DefaultTZ, OnlyProblems: true}}
	off := &store.Rule{Name: "Estratégia: agente offline", Event: "agent_offline", Managed: "offline", Params: store.RuleParams{OfflineMin: defaultOfflineMin, Timezone: DefaultTZ}}
	perJob := map[int64]*store.JobNotify{}
	addCh := func(dst *[]int64, ids []int64) {
		for _, id := range ids {
			if !containsID(*dst, id) {
				*dst = append(*dst, id)
			}
		}
	}
	addEv := func(dst *[]string, e string) {
		if !hasStr(*dst, e) {
			*dst = append(*dst, e)
		}
	}
	sawSummary, sawOffline := false, false
	for _, r := range legacy {
		switch {
		case ev[r.Event] != "":
			if len(r.JobIDs) == 0 {
				job.Enabled = job.Enabled || r.Enabled
				addEv(&job.Params.Events, ev[r.Event])
				addCh(&job.ChannelIDs, r.ChannelIDs)
				continue
			}
			for _, jid := range r.JobIDs {
				n := perJob[jid]
				if n == nil {
					n = &store.JobNotify{Mode: "custom"}
					perJob[jid] = n
				}
				addEv(&n.Events, ev[r.Event])
				addCh(&n.ChannelIDs, r.ChannelIDs)
			}
		case r.Event == "daily_report":
			sum.Enabled = sum.Enabled || r.Enabled
			if r.Params.Time != "" && !hasStr(sum.Params.Times, r.Params.Time) {
				sum.Params.Times = append(sum.Params.Times, r.Params.Time)
			}
			if r.Params.Timezone != "" {
				sum.Params.Timezone = r.Params.Timezone
			}
			sum.Params.AttachPDF = sum.Params.AttachPDF || r.Params.AttachPDF
			sum.Params.OnlyProblems = sum.Params.OnlyProblems && r.Params.OnlyProblems // só se todas pediam
			addCh(&sum.ChannelIDs, r.ChannelIDs)
			sawSummary = true
		case r.Event == "agent_offline":
			off.Enabled = off.Enabled || r.Enabled
			if !sawOffline || (r.Params.OfflineMin > 0 && r.Params.OfflineMin < off.Params.OfflineMin) {
				if r.Params.OfflineMin > 0 {
					off.Params.OfflineMin = r.Params.OfflineMin
				}
			}
			addCh(&off.ChannelIDs, r.ChannelIDs)
			sawOffline = true
		}
	}
	if !sawSummary {
		sum.Params.OnlyProblems = false
		sum.Params.Times = []string{"07:00"}
	}
	sort.Strings(sum.Params.Times)
	job.Params.AttachPDF, job.Params.AttachLogs = true, true
	if sawSummary {
		sum.Params.AttachLogs = true
	}
	for _, r := range []*store.Rule{job, sum, off} {
		if r.ChannelIDs == nil {
			r.ChannelIDs = []int64{}
		}
		if _, err := st.CreateRule(ctx, r); err != nil {
			return 0, err
		}
	}
	for jid, n := range perJob {
		if err := st.SetJobNotify(ctx, jid, *n); err != nil {
			return 0, err
		}
	}
	for _, r := range legacy {
		if err := st.DeleteRule(ctx, r.ID); err != nil {
			return 0, err
		}
	}
	return len(legacy), nil
}

func containsID(ids []int64, id int64) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}
