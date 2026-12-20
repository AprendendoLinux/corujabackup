// Notificações › Resumos (0.0.85): os resumos consolidados (diário, semanal ou mensal). Cada destinatário de um resumo
// recebe o próprio, só com os agentes e os roteadores de que é responsável. O aviso de cada execução fica no job, e o
// de agente offline, com os responsáveis (sino em Agentes).
import { FormEvent, useEffect, useState } from 'react'
import { Channel, api, ApiError } from '../api'
import { Button, Card, ErrorBox, Input } from '../ui'
import { confirmar } from '../Dialogs'

type Freq = 'daily' | 'weekly' | 'monthly'
/** Um resumo consolidado: frequência, horário(s), destinatários e o que vai anexo. */
type Summary = { id: number; name: string; enabled: boolean; freq: Freq; weekday: number; month_day: number; times: string[]; timezone: string; channel_ids: number[]; only_problems: boolean; attach_pdf: boolean; attach_logs: boolean; wait_minutes: number }
type View = { summaries: Summary[]; agents: Record<string, number[]>; routers: Record<string, number[]>; ok_jobs: Record<string, number[]> }

const newSummary = (): Summary => ({ id: 0, name: '', enabled: true, freq: 'daily', weekday: 1, month_day: 1, times: ['07:00'], timezone: 'America/Sao_Paulo', channel_ids: [], only_problems: false, attach_pdf: true, attach_logs: true, wait_minutes: 30 })

export const EVENTS: [string, string, string][] = [['failed', 'Falhas', 'inclui backups perdidos (que não rodaram)'], ['warning', 'Avisos', 'concluído, mas algo merece atenção'], ['ok', 'Sucessos', 'tudo certo']]
export const WEEKDAYS = ['domingo', 'segunda-feira', 'terça-feira', 'quarta-feira', 'quinta-feira', 'sexta-feira', 'sábado']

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

/** Escolha dos eventos (falhas, avisos, sucessos), em botões de marcar. */
export function EventPicker({ value, onChange, small }: { value: string[]; onChange: (v: string[]) => void; small?: boolean }) {
  return (
    <div className="flex flex-wrap gap-1.5">
      {EVENTS.map(([k, label, hint]) => {
        const on = value.includes(k)
        return (
          <button key={k} type="button" title={hint} aria-pressed={on} onClick={() => onChange(on ? value.filter((x) => x !== k) : [...value, k])}
            className={`rounded-full border ${small ? 'px-2.5 py-0.5 text-xs' : 'px-3 py-1 text-sm'} transition ${on ? 'border-primary bg-primary/10 font-medium text-text' : 'border-border text-muted hover:border-primary/50'}`}>
            {on ? '✓ ' : ''}{label}
          </button>
        )
      })}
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

function Row({ label, children }: { label: string; children: React.ReactNode }) {
  return <div><span className="mb-1.5 block text-sm font-medium">{label}</span>{children}</div>
}

function Check({ on, onChange, children }: { on: boolean; onChange: (v: boolean) => void; children: React.ReactNode }) {
  return <label className="flex items-start gap-2 text-sm"><input type="checkbox" className="mt-1" checked={on} onChange={(e) => onChange(e.target.checked)} /><span>{children}</span></label>
}

const plural = (n: number, um: string, varios: string) => `${n} ${n === 1 ? um : varios}`

/** coverText descreve do que um destinatário é responsável ("3 agentes e 1 roteador"). */
function coverText(view: View, cid: number): string {
  const count = (m: Record<string, number[]>) => (m[String(cid)] ?? []).length // destinatário → máquinas dele
  const a = count(view.agents), r = count(view.routers)
  return [a ? plural(a, 'agente', 'agentes') : '', r ? plural(r, 'roteador', 'roteadores') : ''].filter(Boolean).join(' e ')
}

/** Recipients: os destinatários do resumo, com o que cada um recebe e os avisos (sem responsabilidade; sucesso em dobro). */
function Recipients({ sm, view, channels, onlyProblems }: { sm: Summary; view: View; channels: Channel[]; onlyProblems: (c: Channel) => void }) {
  const chosen = channels.filter((c) => sm.channel_ids.includes(c.id))
  if (chosen.length === 0) return null
  return (
    <ul className="mt-2 space-y-1.5 text-sm">
      {chosen.map((c) => {
        const cover = coverText(view, c.id)
        const ok = (view.ok_jobs[String(c.id)] ?? []).length
        return (
          <li key={c.id} className="rounded-lg bg-bg px-3 py-2">
            <b>{c.name}</b>{' '}
            {cover
              ? <span className="text-muted">recebe o resumo de {cover} de que é responsável.</span>
              : <span className="text-danger">não é responsável por nenhum agente ou roteador: <b>não recebe</b> este resumo. Marque as máquinas dele no sino de cada agente, em <a className="underline" href="#/agentes">Agentes</a>, ou em “Responsável por” no destinatário.</span>}
            {cover && ok > 0 && sm.enabled && (
              <div className="mt-1 flex flex-wrap items-center gap-2 text-xs text-accent">
                <span>Também recebe o aviso de <b>sucesso</b> de {plural(ok, 'job', 'jobs')} dessas máquinas, a cada execução: o mesmo sucesso chega duas vezes.</span>
                <Button type="button" variant="ghost" onClick={() => onlyProblems(c)}>Deixar só falhas e avisos</Button>
              </div>
            )}
          </li>
        )
      })}
    </ul>
  )
}

function TimeChips({ sm, onChange }: { sm: Summary; onChange: (p: Partial<Summary>) => void }) {
  const [newTime, setNewTime] = useState('')
  function addTime() {
    const t = newTime.trim()
    if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(t) || sm.times.includes(t)) return
    onChange({ times: [...sm.times, t].sort() }); setNewTime('')
  }
  return (<>
    {sm.times.map((t) => (
      <span key={t} className="inline-flex items-center gap-1 rounded-full border border-border bg-bg py-1 pl-3 pr-1 font-mono text-sm">{t}
        <button type="button" aria-label={`Remover ${t}`} className="rounded-full px-1.5 text-muted hover:text-danger" onClick={() => onChange({ times: sm.times.filter((x) => x !== t) })}>✕</button>
      </span>
    ))}
    <Input type="time" style={{ width: '8.5rem' }} value={newTime} onChange={(e) => setNewTime(e.target.value)} aria-label="Novo horário" />
    <Button type="button" variant="ghost" onClick={addTime} disabled={!newTime}>+ Horário</Button>
  </>)
}

function cycleHint(sm: Summary): string {
  const t = sm.times[0] ?? '07:00'
  switch (sm.freq) {
    case 'weekly': return `Toda ${WEEKDAYS[sm.weekday]} às ${t}, com os 7 dias anteriores. No e-mail, uma linha por backup (quantas vezes rodou, falhas, quanto salvou e a última execução), o gráfico da semana e o detalhe só do que não deu certo; o PDF traz todas as execuções.`
    case 'monthly': return `${sm.month_day > 0 ? `Todo dia ${sm.month_day}` : 'No último dia de cada mês'} às ${t}, com o mês anterior (desde o envio do mês passado). No e-mail, uma linha por backup, o gráfico do mês e o detalhe só do que não deu certo; o PDF traz todas as execuções.`
  }
  return sm.times.length > 1
    ? `Cada resumo traz o que rodou desde o horário anterior: o das ${sm.times[0]} cobre desde as ${sm.times[sm.times.length - 1]} da véspera.`
    : 'O resumo traz o que rodou nas 24 horas anteriores ao horário.'
}

function SummaryCard({ sm, view, channels, tzs, onChange, onRemove, onSendNow, onlyProblems }: {
  sm: Summary; view: View; channels: Channel[]; tzs: string[]
  onChange: (p: Partial<Summary>) => void; onRemove: () => void; onSendNow: () => void; onlyProblems: (c: Channel) => void
}) {
  const setFreq = (f: Freq) => onChange({ freq: f, times: f === 'daily' ? sm.times : sm.times.slice(0, 1).concat(sm.times.length ? [] : ['07:00']) })
  return (
    <div className="rounded-xl border border-border p-4">
      <div className="flex flex-wrap items-center gap-3">
        <Input className="min-w-0 flex-1" style={{ minWidth: '14rem' }} value={sm.name} placeholder="Nome do resumo (ex.: Diário, Semanal da diretoria)" onChange={(e) => onChange({ name: e.target.value })} aria-label="Nome do resumo" maxLength={80} />
        <Toggle on={sm.enabled} onChange={(v) => onChange({ enabled: v })} label={`Resumo ${sm.name}`} />
        <Button type="button" variant="ghost" onClick={onRemove}>Remover</Button>
      </div>
      <div className={`mt-4 space-y-4 ${sm.enabled ? '' : 'opacity-60'}`}>
        <Row label="Frequência">
          <div role="radiogroup" aria-label="Frequência" className="inline-flex rounded-lg border border-border p-0.5">
            {([['daily', 'Diário'], ['weekly', 'Semanal'], ['monthly', 'Mensal']] as const).map(([k, l]) => (
              <button key={k} type="button" role="radio" aria-checked={sm.freq === k} onClick={() => setFreq(k)}
                className={`rounded-md px-4 py-1.5 text-sm transition ${sm.freq === k ? 'bg-primary font-medium text-primary-contrast' : 'text-muted hover:text-text'}`}>{l}</button>
            ))}
          </div>
        </Row>
        <Row label={sm.freq === 'daily' ? 'Horários do resumo' : 'Quando'}>
          <div className="flex flex-wrap items-center gap-2">
            {sm.freq === 'weekly' && (
              <select className={sel} value={sm.weekday} onChange={(e) => onChange({ weekday: Number(e.target.value) })} aria-label="Dia da semana">
                {WEEKDAYS.map((d, i) => <option key={d} value={i}>{d[0].toUpperCase() + d.slice(1)}</option>)}
              </select>
            )}
            {sm.freq === 'monthly' && (
              <select className={sel} value={sm.month_day} onChange={(e) => onChange({ month_day: Number(e.target.value) })} aria-label="Dia do mês">
                {Array.from({ length: 28 }, (_, i) => i + 1).map((d) => <option key={d} value={d}>Dia {d}</option>)}
                <option value={0}>Último dia do mês</option>
              </select>
            )}
            {sm.freq === 'daily'
              ? <TimeChips sm={sm} onChange={onChange} />
              : <><span className="text-sm text-muted">às</span><Input type="time" style={{ width: '8.5rem' }} value={sm.times[0] ?? ''} onChange={(e) => onChange({ times: e.target.value ? [e.target.value] : [] })} aria-label="Horário" /></>}
            <select className={sel} value={sm.timezone} onChange={(e) => onChange({ timezone: e.target.value })} aria-label="Fuso horário">
              {[...new Set([sm.timezone, ...tzs])].map((z) => <option key={z} value={z}>{z.replace(/_/g, ' ')}</option>)}
            </select>
          </div>
          <p className="mt-1.5 text-xs text-muted">{cycleHint(sm)}</p>
        </Row>
        <Row label="Enviar para">
          <ListPicker channels={channels} value={sm.channel_ids} onChange={(v) => onChange({ channel_ids: v })} />
          <Recipients sm={sm} view={view} channels={channels} onlyProblems={onlyProblems} />
        </Row>
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <span>Se algum backup ainda estiver rodando no horário, esperar até</span>
          <Input type="number" min={0} max={240} style={{ width: '5.5rem' }} value={sm.wait_minutes} onChange={(e) => onChange({ wait_minutes: Math.max(0, Math.min(240, Number(e.target.value))) })} aria-label="Minutos de espera" />
          <span>minutos (0 = enviar no horário; o que ainda estiver rodando aparece como "em andamento").</span>
        </div>
        <Check on={sm.only_problems} onChange={(v) => onChange({ only_problems: v })}>Só enviar quando houver falha, aviso ou problema (agente offline, storage com erro)</Check>
        <Row label="Anexos do e-mail">
          <div className="flex flex-wrap gap-x-6 gap-y-2">
            <Check on={sm.attach_pdf} onChange={(v) => onChange({ attach_pdf: v })}>Relatório completo em PDF (todas as execuções, banco a banco)</Check>
            <Check on={sm.attach_logs} onChange={(v) => onChange({ attach_logs: v })}>Logs das execuções (.zip)</Check>
          </div>
        </Row>
        <Button type="button" variant="ghost" onClick={onSendNow} disabled={!sm.id}>{sm.id ? 'Enviar este resumo agora' : 'Salve para poder enviar agora'}</Button>
      </div>
    </div>
  )
}

export default function Strategy({ channels }: { channels: Channel[] }) {
  const [s, setS] = useState<View | null>(null)
  const [err, setErr] = useState('')
  const [msg, setMsg] = useState('')
  const [busy, setBusy] = useState(false)
  const [dirty, setDirty] = useState(false)
  useEffect(() => { api<View>('GET', '/api/notify/strategy').then(setS).catch((x) => setErr((x as ApiError).message)) }, [])
  if (!s) return err ? <ErrorBox message={err} /> : <p className="text-sm text-muted">Carregando…</p>
  // atualização funcional: cliques em sequência não se sobrescrevem
  const touch = () => { setDirty(true); setMsg('') }
  const sm = (i: number, p: Partial<Summary>) => { setS((v) => v && { ...v, summaries: v.summaries.map((x, k) => (k === i ? { ...x, ...p } : x)) }); touch() }
  const zones: string[] = (Intl as any).supportedValuesOf ? (Intl as any).supportedValuesOf('timeZone') : ['America/Sao_Paulo', 'UTC']
  const tzs = [...new Set(['America/Sao_Paulo', ...zones])]

  async function save(e: FormEvent) {
    e.preventDefault(); setErr(''); setMsg(''); setBusy(true)
    try { setS(await api<View>('PUT', '/api/notify/strategy', { summaries: s!.summaries })); setDirty(false); setMsg('Resumos salvos.') }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  async function sendNow(x: Summary) {
    if (dirty) { setErr('Salve os resumos antes de enviar.'); return }
    const period = x.freq === 'weekly' ? 'dos últimos 7 dias' : x.freq === 'monthly' ? 'desde o envio do mês passado' : 'das últimas 24 horas'
    if (!(await confirmar({ title: `Enviar o resumo ${x.name} agora?`, message: `Cada destinatário recebe o resumo ${period}, só com as máquinas de que é responsável, com os anexos escolhidos.`, confirmLabel: 'Enviar agora' }))) return
    try { await api('POST', '/api/notify/strategy/send-now', { id: x.id }); setMsg(`Resumo ${x.name} enfileirado: chega em instantes (veja o Histórico de envios).`) } catch (e) { setErr((e as ApiError).message) }
  }
  async function onlyProblems(c: Channel) {
    if (!(await confirmar({ title: `Deixar ${c.name} só com falhas e avisos?`, message: 'Nos jobs das máquinas de que ele é responsável, sai o aviso de sucesso a cada execução (o sucesso continua vindo no resumo). As falhas e os avisos continuam chegando na hora. Dá para voltar no editor de cada job.', confirmLabel: 'Deixar só falhas e avisos' }))) return
    try {
      const r = await api<{ jobs: number }>('POST', `/api/notifications/channels/${c.id}/only-problems`)
      const v = await api<View>('GET', '/api/notify/strategy')
      setS((old) => old && { ...old, ok_jobs: v.ok_jobs })
      setMsg(`${c.name}: o aviso de sucesso saiu de ${plural(r.jobs, 'job', 'jobs')}.`)
    } catch (e) { setErr((e as ApiError).message) }
  }
  async function remove(i: number) {
    const x = s!.summaries[i]
    if (x.id && !(await confirmar({ title: `Remover o resumo ${x.name || 'sem nome'}?`, message: 'Os destinatários dele deixam de receber este resumo quando você salvar.', confirmLabel: 'Remover' }))) return
    setS((v) => v && { ...v, summaries: v.summaries.filter((_, k) => k !== i) }); touch()
  }
  function add() {
    setS((v) => v && { ...v, summaries: [...v.summaries, { ...newSummary(), name: v.summaries.length === 0 ? 'Diário' : '' }] }); touch()
  }

  return (
    <form onSubmit={save} className="space-y-6">
      <Card>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0 max-w-3xl space-y-2 text-sm text-muted">
            <h2 className="text-base font-semibold text-text">Resumos consolidados</h2>
            <p>Um único e-mail por período com os backups das máquinas: o resultado geral, o que foi garantido e o detalhe de cada backup. <b>Cada destinatário recebe o próprio resumo, só com os agentes e os roteadores de que é responsável</b> (o sino em <a className="text-primary hover:underline" href="#/agentes">Agentes</a> e nos roteadores MikroTik em <a className="text-primary hover:underline" href="#/jobs">Jobs</a>, ou “Responsável por” no destinatário).</p>
            <p>O aviso de cada execução (falha, aviso, sucesso) é escolhido no próprio job, na etapa Revisão. O aviso de agente offline, e o de que ele voltou, vai para os responsáveis pelo agente.</p>
          </div>
          <Button type="button" onClick={add}>+ Novo resumo</Button>
        </div>
        <div className="mt-4 space-y-4">
          {s.summaries.length === 0 && <p className="text-sm text-muted">Nenhum resumo ainda. Use <b>+ Novo resumo</b> para criar o primeiro (por exemplo, um diário para a equipe de TI e um semanal para a diretoria).</p>}
          {s.summaries.map((x, i) => (
            <SummaryCard key={x.id || `novo-${i}`} sm={x} view={s} channels={channels} tzs={tzs} onChange={(p) => sm(i, p)} onRemove={() => remove(i)} onSendNow={() => sendNow(x)} onlyProblems={onlyProblems} />
          ))}
          <a href="/api/reports/daily.pdf" target="_blank" rel="noopener noreferrer" className="inline-flex items-center rounded-lg border border-border bg-surface px-3.5 py-2 text-sm font-medium hover:bg-bg">Ver o PDF das últimas 24 h (todas as máquinas)</a>
        </div>
      </Card>
      <ErrorBox message={err} />
      {msg && <div className="rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-sm text-ok">{msg}</div>}
      <div className="sticky bottom-0 z-10 -mx-1 flex flex-wrap items-center gap-3 rounded-xl border border-border bg-surface/95 px-4 py-3 backdrop-blur">
        <Button disabled={busy || !dirty}>{busy ? 'Salvando…' : 'Salvar resumos'}</Button>
        {dirty && <span className="text-sm text-accent">Alterações não salvas</span>}
      </div>
    </form>
  )
}
