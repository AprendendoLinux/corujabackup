// Notificações › Estratégia: como o sistema avisa (a cada job, resumo consolidado, agente offline) e para quem.
import { FormEvent, useEffect, useState } from 'react'
import { Agent, Channel, Job, api, ApiError } from '../api'
import { Button, Card, ErrorBox, Input } from '../ui'
import { confirmar } from '../Dialogs'
import { LinksView, resolve } from './AgentLinks'

type PerJob = { enabled: boolean; events: string[]; channel_ids: number[]; attach_pdf: boolean; attach_logs: boolean }
/** Um resumo consolidado (0.0.68: vários, cada um com os seus servidores, roteadores e destinatários). */
type Summary = { id: number; name: string; agent_ids: number[]; router_job_ids: number[]; enabled: boolean; times: string[]; timezone: string; channel_ids: number[]; only_problems: boolean; attach_pdf: boolean; attach_logs: boolean; wait_minutes: number }
type Offline = { enabled: boolean; minutes: number; channel_ids: number[] }
export type StrategyView = { per_job: PerJob; summaries: Summary[]; offline: Offline }

const newSummary = (): Summary => ({ id: 0, name: '', agent_ids: [], router_job_ids: [], enabled: true, times: ['07:00'], timezone: 'America/Sao_Paulo', channel_ids: [], only_problems: false, attach_pdf: true, attach_logs: true, wait_minutes: 30 })

export const EVENTS: [string, string, string][] = [['failed', 'Falha', 'inclui backups perdidos (que não rodaram)'], ['warning', 'Com avisos', 'concluído, mas algo merece atenção'], ['ok', 'Sucesso', 'tudo certo']]

const sel = 'rounded-lg border border-border bg-surface px-3 py-2'

/** Escolha dos destinatários (cada um com e-mail e/ou Telegram). */
export function ListPicker({ channels, value, onChange }: { channels: Channel[]; value: number[]; onChange: (v: number[]) => void }) {
  if (channels.length === 0) return <p className="text-sm text-muted">Nenhum destinatário ainda: cadastre em <b>Notificações › Destinatários</b>.</p>
  const toggle = (id: number) => onChange(value.includes(id) ? value.filter((x) => x !== id) : [...value, id])
  return (
    <div className="grid gap-1 rounded-lg border border-border p-2 sm:grid-cols-2">
      {channels.map((c) => (
        <label key={c.id} className="flex min-w-0 items-center gap-2 rounded-md px-1 py-1 text-sm hover:bg-bg">
          <input type="checkbox" checked={value.includes(c.id)} onChange={() => toggle(c.id)} />
          <span className="min-w-0 truncate">{c.name}</span>
          <span className="shrink-0 text-xs" title={[c.emails.length ? `${c.emails.length} e-mail(s)` : '', c.telegram.length ? `${c.telegram.length} ID(s) do Telegram` : ''].filter(Boolean).join(' e ')}>{c.emails.length > 0 && '✉️'}{c.telegram.length > 0 && '✈️'}</span>
          {!c.enabled && <span className="text-xs text-muted">(desativado)</span>}
        </label>
      ))}
    </div>
  )
}

/** Escolha dos eventos (falha, aviso, sucesso). */
export function EventPicker({ value, onChange }: { value: string[]; onChange: (v: string[]) => void }) {
  return (
    <div className="flex flex-wrap gap-2">
      {EVENTS.map(([k, label, hint]) => (
        <label key={k} title={hint} className={`flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-1.5 text-sm ${value.includes(k) ? 'border-primary bg-primary/5' : 'border-border'}`}>
          <input type="checkbox" checked={value.includes(k)} onChange={() => onChange(value.includes(k) ? value.filter((x) => x !== k) : [...value, k])} /> {label}
        </label>
      ))}
    </div>
  )
}

function Toggle({ on, onChange, label }: { on: boolean; onChange: (v: boolean) => void; label: string }) {
  return (
    <label className="flex shrink-0 cursor-pointer items-center gap-2 text-sm font-medium">
      <span className={`relative inline-block h-5 w-9 rounded-full transition ${on ? 'bg-primary' : 'bg-border'}`}>
        <input type="checkbox" className="sr-only" checked={on} onChange={(e) => onChange(e.target.checked)} aria-label={label} />
        <span className={`absolute top-0.5 h-4 w-4 rounded-full bg-surface shadow transition ${on ? 'left-4' : 'left-0.5'}`} />
      </span>
      {on ? 'Ligado' : 'Desligado'}
    </label>
  )
}

function Section({ title, hint, on, onToggle, children }: { title: string; hint: string; on: boolean; onToggle: (v: boolean) => void; children: React.ReactNode }) {
  return (
    <Card>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 max-w-3xl"><h2 className="font-semibold">{title}</h2><p className="text-sm text-muted">{hint}</p></div>
        <Toggle on={on} onChange={onToggle} label={title} />
      </div>
      <div className={`mt-4 space-y-4 ${on ? '' : 'opacity-60'}`}>{children}</div>
    </Card>
  )
}

function Row({ label, children }: { label: string; children: React.ReactNode }) {
  return <div><span className="mb-1.5 block text-sm font-medium">{label}</span>{children}</div>
}

function Check({ on, onChange, children }: { on: boolean; onChange: (v: boolean) => void; children: React.ReactNode }) {
  return <label className="flex items-start gap-2 text-sm"><input type="checkbox" className="mt-1" checked={on} onChange={(e) => onChange(e.target.checked)} /><span>{children}</span></label>
}

/** Quais servidores e roteadores o resumo cobre (nenhum marcado = todos). */
function ScopePicker({ sm, agents, routers, onChange }: { sm: Summary; agents: Agent[]; routers: Job[]; onChange: (p: Partial<Summary>) => void }) {
  const [pick, setPick] = useState(sm.agent_ids.length + sm.router_job_ids.length > 0)
  const toggle = (list: number[], id: number) => (list.includes(id) ? list.filter((x) => x !== id) : [...list, id])
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap gap-2">
        {([[false, 'Todos os servidores e roteadores'], [true, 'Escolher quais']] as const).map(([v, label]) => (
          <label key={label} className={`flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-1.5 text-sm ${pick === v ? 'border-primary bg-primary/5' : 'border-border'}`}>
            <input type="radio" checked={pick === v} onChange={() => { setPick(v); if (!v) onChange({ agent_ids: [], router_job_ids: [] }) }} /> {label}
          </label>
        ))}
      </div>
      {pick && (
        <div className="rounded-lg border border-border p-2">
          <p className="px-1 pb-1 text-xs font-medium uppercase tracking-wide text-muted">Servidores</p>
          <div className="grid gap-1 sm:grid-cols-2 lg:grid-cols-3">
            {agents.map((a) => (
              <label key={a.id} className="flex min-w-0 items-center gap-2 rounded-md px-1 py-1 text-sm hover:bg-bg">
                <input type="checkbox" checked={sm.agent_ids.includes(a.id)} onChange={() => onChange({ agent_ids: toggle(sm.agent_ids, a.id) })} />
                <span className="min-w-0 truncate">{a.name}</span>
              </label>
            ))}
          </div>
          {routers.length > 0 && <>
            <p className="px-1 pb-1 pt-2 text-xs font-medium uppercase tracking-wide text-muted">Roteadores MikroTik</p>
            <div className="grid gap-1 sm:grid-cols-2 lg:grid-cols-3">
              {routers.map((j) => (
                <label key={j.id} className="flex min-w-0 items-center gap-2 rounded-md px-1 py-1 text-sm hover:bg-bg" title={`backup feito por ${j.agent_name}`}>
                  <input type="checkbox" checked={sm.router_job_ids.includes(j.id)} onChange={() => onChange({ router_job_ids: toggle(sm.router_job_ids, j.id) })} />
                  <span className="min-w-0 truncate">{j.name}</span>
                </label>
              ))}
            </div>
          </>}
          <p className="px-1 pt-2 text-xs text-muted">Um servidor marcado entra com todos os backups dele (arquivos e bancos). Os roteadores MikroTik entram só quando marcados aqui.{sm.agent_ids.length + sm.router_job_ids.length === 0 && ' Sem nenhum marcado, o resumo cobre todos.'}</p>
        </div>
      )}
    </div>
  )
}

function SummaryCard({ sm, agents, routers, channels, tzs, onChange, onRemove, onSendNow }: {
  sm: Summary; agents: Agent[]; routers: Job[]; channels: Channel[]; tzs: string[]
  onChange: (p: Partial<Summary>) => void; onRemove: () => void; onSendNow: () => void
}) {
  const [newTime, setNewTime] = useState('')
  function addTime() {
    const t = newTime.trim()
    if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(t) || sm.times.includes(t)) return
    onChange({ times: [...sm.times, t].sort() }); setNewTime('')
  }
  const cycleHint = sm.times.length > 1
    ? `Cada resumo traz o que rodou desde o horário anterior: o das ${sm.times[0]} cobre desde as ${sm.times[sm.times.length - 1]} da véspera.`
    : 'O resumo traz o que rodou nas 24 horas anteriores ao horário.'
  return (
    <div className="rounded-xl border border-border p-4">
      <div className="flex flex-wrap items-center gap-3">
        <Input className="min-w-0 flex-1" style={{ minWidth: '14rem' }} value={sm.name} placeholder="Nome do resumo (por exemplo, o nome do cliente)" onChange={(e) => onChange({ name: e.target.value })} aria-label="Nome do resumo" maxLength={80} />
        <Toggle on={sm.enabled} onChange={(v) => onChange({ enabled: v })} label={`Resumo ${sm.name}`} />
        <Button type="button" variant="ghost" onClick={onRemove}>Remover</Button>
      </div>
      <div className={`mt-4 space-y-4 ${sm.enabled ? '' : 'opacity-60'}`}>
        <Row label="Servidores e roteadores"><ScopePicker sm={sm} agents={agents} routers={routers} onChange={onChange} /></Row>
        <Row label="Enviar para"><ListPicker channels={channels} value={sm.channel_ids} onChange={(v) => onChange({ channel_ids: v })} /></Row>
        <Row label="Horários do resumo">
          <div className="flex flex-wrap items-center gap-2">
            {sm.times.map((t) => (
              <span key={t} className="inline-flex items-center gap-1 rounded-full border border-border bg-bg py-1 pl-3 pr-1 font-mono text-sm">{t}
                <button type="button" aria-label={`Remover ${t}`} className="rounded-full px-1.5 text-muted hover:text-danger" onClick={() => onChange({ times: sm.times.filter((x) => x !== t) })}>✕</button>
              </span>
            ))}
            <Input type="time" style={{ width: '8.5rem' }} value={newTime} onChange={(e) => setNewTime(e.target.value)} aria-label="Novo horário" />
            <Button type="button" variant="ghost" onClick={addTime} disabled={!newTime}>+ Horário</Button>
            <select className={sel} value={sm.timezone} onChange={(e) => onChange({ timezone: e.target.value })} aria-label="Fuso horário">
              {[...new Set([sm.timezone, ...tzs])].map((z) => <option key={z} value={z}>{z.replace(/_/g, ' ')}</option>)}
            </select>
          </div>
          <p className="mt-1.5 text-xs text-muted">{cycleHint}</p>
        </Row>
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <span>Se algum backup do ciclo ainda estiver rodando, esperar até</span>
          <Input type="number" min={0} max={240} style={{ width: '5.5rem' }} value={sm.wait_minutes} onChange={(e) => onChange({ wait_minutes: Math.max(0, Math.min(240, Number(e.target.value))) })} aria-label="Minutos de espera" />
          <span>minutos (0 = enviar no horário; o que ainda estiver rodando aparece como "em andamento").</span>
        </div>
        <Check on={sm.only_problems} onChange={(v) => onChange({ only_problems: v })}>Só enviar quando houver falha, aviso ou problema (agente offline, storage com erro)</Check>
        <Row label="Anexos do e-mail">
          <div className="flex flex-wrap gap-x-6 gap-y-2">
            <Check on={sm.attach_pdf} onChange={(v) => onChange({ attach_pdf: v })}>Relatório completo em PDF (todos os servidores, banco a banco)</Check>
            <Check on={sm.attach_logs} onChange={(v) => onChange({ attach_logs: v })}>Logs das execuções (.zip)</Check>
          </div>
        </Row>
        <Button type="button" variant="ghost" onClick={onSendNow} disabled={!sm.id}>{sm.id ? 'Enviar este resumo agora' : 'Salve para poder enviar agora'}</Button>
      </div>
    </div>
  )
}

export default function Strategy({ channels }: { channels: Channel[] }) {
  const [s, setS] = useState<StrategyView | null>(null)
  const [agents, setAgents] = useState<Agent[]>([])
  const [routers, setRouters] = useState<Job[]>([])
  const [links, setLinks] = useState<LinksView>({ links: [], strategy_events: [] })
  const [err, setErr] = useState('')
  const [msg, setMsg] = useState('')
  const [busy, setBusy] = useState(false)
  const [dirty, setDirty] = useState(false)
  useEffect(() => { api<StrategyView>('GET', '/api/notify/strategy').then(setS).catch((x) => setErr((x as ApiError).message)) }, [])
  useEffect(() => {
    api<{ agents: Agent[] }>('GET', '/api/agents').then((r) => setAgents((r.agents ?? []).filter((a) => !a.revoked_at).sort((a, b) => a.name.localeCompare(b.name)))).catch(() => {})
    api<LinksView>('GET', '/api/agents/notify').then(setLinks).catch(() => {})
    api<{ jobs: Job[] }>('GET', '/api/jobs').then((r) => setRouters((r.jobs ?? []).filter((j) => j.kind === 'mikrotik' && !j.parent_id).sort((a, b) => a.name.localeCompare(b.name)))).catch(() => {})
  }, [])
  if (!s) return err ? <ErrorBox message={err} /> : <p className="text-sm text-muted">Carregando…</p>
  // atualização funcional: cliques em sequência não se sobrescrevem
  const touch = () => { setDirty(true); setMsg('') }
  const pj = (p: Partial<PerJob>) => { setS((v) => v && { ...v, per_job: { ...v.per_job, ...p } }); touch() }
  const sm = (i: number, p: Partial<Summary>) => { setS((v) => v && { ...v, summaries: v.summaries.map((x, k) => (k === i ? { ...x, ...p } : x)) }); touch() }
  const of = (p: Partial<Offline>) => { setS((v) => v && { ...v, offline: { ...v.offline, ...p } }); touch() }
  const zones: string[] = (Intl as any).supportedValuesOf ? (Intl as any).supportedValuesOf('timeZone') : ['America/Sao_Paulo', 'UTC']
  const tzs = [...new Set(['America/Sao_Paulo', ...zones])]

  async function save(e: FormEvent) {
    e.preventDefault(); setErr(''); setMsg(''); setBusy(true)
    try { setS(await api<StrategyView>('PUT', '/api/notify/strategy', s)); setDirty(false); setMsg('Estratégia salva.') }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  async function sendNow(x: Summary) {
    if (dirty) { setErr('Salve a estratégia antes de enviar.'); return }
    if (!(await confirmar({ title: `Enviar o resumo ${x.name} agora?`, message: 'Vai um resumo das últimas 24 horas para os destinatários deste resumo, com os anexos escolhidos.', confirmLabel: 'Enviar agora' }))) return
    try { await api('POST', '/api/notify/strategy/send-now', { id: x.id }); setMsg(`Resumo ${x.name} enfileirado: chega em instantes (veja o Histórico de envios).`) } catch (e) { setErr((e as ApiError).message) }
  }
  async function remove(i: number) {
    const x = s!.summaries[i]
    if (x.id && !(await confirmar({ title: `Remover o resumo ${x.name || 'sem nome'}?`, message: 'Os destinatários dele deixam de receber este resumo quando você salvar a estratégia.', confirmLabel: 'Remover' }))) return
    setS((v) => v && { ...v, summaries: v.summaries.filter((_, k) => k !== i) }); touch()
  }
  function add() {
    setS((v) => v && { ...v, summaries: [...v.summaries, { ...newSummary(), name: v.summaries.length === 0 ? 'Todos os servidores' : '' }] }); touch()
  }

  return (
    <form onSubmit={save} className="space-y-6">
      <p className="max-w-3xl text-sm text-muted">Defina como o sistema avisa sobre os backups. E-mail e Telegram podem ser usados juntos ou separados: cada aviso vai para os destinatários que você marcar, pelo e-mail e/ou pelo Telegram de cada um. Cada job ainda pode ter um ajuste próprio no editor do job (etapa Revisão).</p>
      <Section title="A cada job" hint="Um aviso por execução, assim que ela termina. No e-mail vai o relatório da execução para o cliente final (resultado, o que foi garantido, cada banco de dados, pastas e roteador), sem log no corpo: o log vai anexo; no Telegram, uma mensagem curta. Cada agente pode ter destinatários próprios, que recebem também os avisos dos jobs dele: em Agentes, no ícone do sino." on={s.per_job.enabled} onToggle={(v) => pj({ enabled: v })}>
        <Row label="Avisar quando o backup terminar com"><EventPicker value={s.per_job.events} onChange={(v) => pj({ events: v })} /></Row>
        <Row label="Enviar para"><ListPicker channels={channels} value={s.per_job.channel_ids} onChange={(v) => pj({ channel_ids: v })} /></Row>
        <Row label="Anexos do e-mail">
          <div className="flex flex-wrap gap-x-6 gap-y-2">
            <Check on={s.per_job.attach_pdf} onChange={(v) => pj({ attach_pdf: v })}>Relatório da execução em PDF</Check>
            <Check on={s.per_job.attach_logs} onChange={(v) => pj({ attach_logs: v })}>Log completo da execução</Check>
          </div>
        </Row>
      </Section>
      <Card>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0 max-w-3xl">
            <h2 className="font-semibold">Resumos consolidados</h2>
            <p className="text-sm text-muted">Um único e-mail por ciclo com todos os backups dos servidores escolhidos: o resultado geral, o que foi garantido, o panorama e o detalhe de cada servidor (etapas, cada banco de dados, pastas e roteadores), no mesmo visual do aviso de cada job. Crie um resumo por cliente, cada um com os servidores e os destinatários dele; no Telegram vão os números e só o que precisa de atenção.</p>
          </div>
          <Button type="button" onClick={add}>+ Novo resumo</Button>
        </div>
        <div className="mt-4 space-y-4">
          {s.summaries.length === 0 && <p className="text-sm text-muted">Nenhum resumo ainda. Use <b>+ Novo resumo</b> para criar o primeiro (por exemplo, um com todos os servidores para a equipe de TI e um por cliente).</p>}
          {s.summaries.map((x, i) => (
            <SummaryCard key={x.id || `novo-${i}`} sm={x} agents={agents} routers={routers} channels={channels} tzs={tzs} onChange={(p) => sm(i, p)} onRemove={() => remove(i)} onSendNow={() => sendNow(x)} />
          ))}
          <a href="/api/reports/daily.pdf" target="_blank" rel="noopener noreferrer" className="inline-flex items-center rounded-lg border border-border bg-surface px-3.5 py-2 text-sm font-medium hover:bg-bg">Ver o PDF das últimas 24 h (todos os servidores)</a>
        </div>
      </Card>
      <Section title="Agente offline" hint="Avisa quando um agente para de dar sinal (máquina desligada ou sem rede): os backups dele não vão rodar. Os destinatários responsáveis por um agente (sino em Agentes, ou no destinatário) recebem o aviso só dos agentes deles, no mesmo prazo." on={s.offline.enabled} onToggle={(v) => of({ enabled: v })}>
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <span>Avisar depois de</span>
          <Input type="number" min={5} max={1440} style={{ width: '6rem' }} value={s.offline.minutes} onChange={(e) => of({ minutes: Number(e.target.value) })} aria-label="Minutos sem sinal" />
          <span>minutos sem sinal.</span>
        </div>
        <Row label="Enviar para (todos os agentes)"><ListPicker channels={channels} value={s.offline.channel_ids} onChange={(v) => of({ channel_ids: v })} /></Row>
        <OfflinePerAgent links={links} agents={agents} channels={channels} />
      </Section>
      <ErrorBox message={err} />
      {msg && <div className="rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-sm text-ok">{msg}</div>}
      <div className="sticky bottom-0 z-10 -mx-1 flex flex-wrap items-center gap-3 rounded-xl border border-border bg-surface/95 px-4 py-3 backdrop-blur">
        <Button disabled={busy || !dirty}>{busy ? 'Salvando…' : 'Salvar estratégia'}</Button>
        {dirty && <span className="text-sm text-accent">Alterações não salvas</span>}
      </div>
    </form>
  )
}

/** OfflinePerAgent mostra quem recebe o offline só de alguns agentes (0.0.84), agrupado por destinatário. */
function OfflinePerAgent({ links, agents, channels }: { links: LinksView; agents: Agent[]; channels: Channel[] }) {
  const by = new Map<number, string[]>()
  for (const l of links.links) {
    const a = agents.find((x) => x.id === l.agent_id)
    if (!a || !resolve(l.events, links.strategy_events).includes('offline')) continue
    by.set(l.channel_id, [...(by.get(l.channel_id) ?? []), a.name])
  }
  const rows = [...by.entries()].map(([cid, names]) => [channels.find((c) => c.id === cid)?.name, names] as const).filter(([n]) => n)
  return (
    <div className="space-y-1 text-sm">
      <div className="font-medium">Só dos agentes de que são responsáveis</div>
      {rows.length === 0
        ? <p className="text-xs text-muted">Nenhum ainda. Para um grupo receber o offline só das máquinas dele, use o sino do agente em <a className="text-primary hover:underline" href="#/agentes">Agentes</a>, ou “Responsável pelos agentes” no destinatário.</p>
        : <ul className="space-y-0.5 text-xs text-muted">{rows.map(([n, names]) => <li key={n}><b className="text-text">{n}</b>: {names.join(', ')}</li>)}</ul>}
    </div>
  )
}
