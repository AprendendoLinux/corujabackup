// Notificações › Estratégia: como o sistema avisa (a cada job, resumo consolidado, agente offline) e para quem.
import { FormEvent, useEffect, useState } from 'react'
import { Channel, api, ApiError } from '../api'
import { Button, Card, ErrorBox, Input } from '../ui'
import { confirmar } from '../Dialogs'

type PerJob = { enabled: boolean; events: string[]; channel_ids: number[]; attach_pdf: boolean; attach_logs: boolean }
type Summary = { enabled: boolean; times: string[]; timezone: string; channel_ids: number[]; only_problems: boolean; attach_pdf: boolean; attach_logs: boolean; wait_minutes: number }
type Offline = { enabled: boolean; minutes: number; channel_ids: number[] }
export type StrategyView = { per_job: PerJob; summary: Summary; offline: Offline }

export const EVENTS: [string, string, string][] = [['failed', 'Falha', 'inclui backups perdidos (que não rodaram)'], ['warning', 'Com avisos', 'concluído, mas algo merece atenção'], ['ok', 'Sucesso', 'tudo certo']]

const sel = 'rounded-lg border border-border bg-surface px-3 py-2'

/** Escolha das listas de destinatários, separadas por e-mail e Telegram. */
export function ListPicker({ channels, value, onChange }: { channels: Channel[]; value: number[]; onChange: (v: number[]) => void }) {
  if (channels.length === 0) return <p className="text-sm text-muted">Nenhuma lista de destinatários ainda: crie em <b>Destinatários</b>.</p>
  const toggle = (id: number) => onChange(value.includes(id) ? value.filter((x) => x !== id) : [...value, id])
  return (
    <div className="grid gap-3 sm:grid-cols-2">
      {([['email', '✉️ E-mail'], ['telegram', '✈️ Telegram']] as const).map(([t, label]) => {
        const list = channels.filter((c) => c.type === t)
        return (
          <fieldset key={t} className="min-w-0 rounded-lg border border-border p-2.5">
            <legend className="px-1 text-xs font-medium text-muted">{label}</legend>
            {list.length === 0 ? <p className="px-1 text-xs text-muted">Nenhuma lista de {t === 'email' ? 'e-mail' : 'Telegram'}.</p> : (
              <div className="space-y-1">
                {list.map((c) => (
                  <label key={c.id} className="flex items-center gap-2 rounded-md px-1 py-1 text-sm hover:bg-bg">
                    <input type="checkbox" checked={value.includes(c.id)} onChange={() => toggle(c.id)} />
                    <span className="min-w-0 truncate">{c.name}</span>{!c.enabled && <span className="text-xs text-muted">(desativada)</span>}
                  </label>
                ))}
              </div>
            )}
          </fieldset>
        )
      })}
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

export default function Strategy({ channels }: { channels: Channel[] }) {
  const [s, setS] = useState<StrategyView | null>(null)
  const [newTime, setNewTime] = useState('')
  const [err, setErr] = useState('')
  const [msg, setMsg] = useState('')
  const [busy, setBusy] = useState(false)
  const [dirty, setDirty] = useState(false)
  useEffect(() => { api<StrategyView>('GET', '/api/notify/strategy').then(setS).catch((x) => setErr((x as ApiError).message)) }, [])
  if (!s) return err ? <ErrorBox message={err} /> : <p className="text-sm text-muted">Carregando…</p>
  // atualização funcional: cliques em sequência não se sobrescrevem
  const touch = () => { setDirty(true); setMsg('') }
  const pj = (p: Partial<PerJob>) => { setS((v) => v && { ...v, per_job: { ...v.per_job, ...p } }); touch() }
  const sm = (p: Partial<Summary>) => { setS((v) => v && { ...v, summary: { ...v.summary, ...p } }); touch() }
  const of = (p: Partial<Offline>) => { setS((v) => v && { ...v, offline: { ...v.offline, ...p } }); touch() }
  const zones: string[] = (Intl as any).supportedValuesOf ? (Intl as any).supportedValuesOf('timeZone') : ['America/Sao_Paulo', 'UTC']
  const tzs = [...new Set([s.summary.timezone, 'America/Sao_Paulo', ...zones])]

  async function save(e: FormEvent) {
    e.preventDefault(); setErr(''); setMsg(''); setBusy(true)
    try { setS(await api<StrategyView>('PUT', '/api/notify/strategy', s)); setDirty(false); setMsg('Estratégia salva.') }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  async function sendNow() {
    if (dirty) { setErr('Salve a estratégia antes de enviar.'); return }
    if (!(await confirmar({ title: 'Enviar o resumo agora?', message: 'Vai um resumo das últimas 24 horas para as listas do resumo consolidado, com os anexos escolhidos.', confirmLabel: 'Enviar agora' }))) return
    try { await api('POST', '/api/notify/strategy/send-now'); setMsg('Resumo enfileirado: chega em instantes (veja o Histórico de envios).') } catch (x) { setErr((x as ApiError).message) }
  }
  function addTime() {
    const t = newTime.trim()
    if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(t) || s!.summary.times.includes(t)) return
    setS((v) => v && { ...v, summary: { ...v.summary, times: [...v.summary.times, t].sort() } }); touch(); setNewTime('')
  }
  const cycleHint = s.summary.times.length > 1
    ? `Cada resumo traz o que rodou desde o horário anterior: o das ${s.summary.times[0]} cobre desde as ${s.summary.times[s.summary.times.length - 1]} da véspera.`
    : 'O resumo traz o que rodou nas 24 horas anteriores ao horário.'

  return (
    <form onSubmit={save} className="space-y-6">
      <p className="max-w-3xl text-sm text-muted">Defina como o sistema avisa sobre os backups. E-mail e Telegram podem ser usados juntos ou separados: cada aviso vai para as listas que você marcar. Cada job ainda pode ter um ajuste próprio no editor do job (etapa Revisão).</p>
      <Section title="A cada job" hint="Um aviso por execução, assim que ela termina. No e-mail vai o resumo da execução (com as últimas linhas do log quando falha); no Telegram, uma mensagem curta." on={s.per_job.enabled} onToggle={(v) => pj({ enabled: v })}>
        <Row label="Avisar quando o backup terminar com"><EventPicker value={s.per_job.events} onChange={(v) => pj({ events: v })} /></Row>
        <Row label="Enviar para"><ListPicker channels={channels} value={s.per_job.channel_ids} onChange={(v) => pj({ channel_ids: v })} /></Row>
        <Row label="Anexos do e-mail">
          <div className="flex flex-wrap gap-x-6 gap-y-2">
            <Check on={s.per_job.attach_pdf} onChange={(v) => pj({ attach_pdf: v })}>Relatório da execução em PDF</Check>
            <Check on={s.per_job.attach_logs} onChange={(v) => pj({ attach_logs: v })}>Log completo da execução</Check>
          </div>
        </Row>
      </Section>
      <Section title="Resumo consolidado" hint="Um único envio com o resultado de todos os jobs do ciclo: no e-mail, resumo executivo, gráficos, a lista das execuções e os anexos; no Telegram, os números e só os jobs que precisam de atenção." on={s.summary.enabled} onToggle={(v) => sm({ enabled: v })}>
        <Row label="Horários do resumo">
          <div className="flex flex-wrap items-center gap-2">
            {s.summary.times.map((t) => (
              <span key={t} className="inline-flex items-center gap-1 rounded-full border border-border bg-bg py-1 pl-3 pr-1 font-mono text-sm">{t}
                <button type="button" aria-label={`Remover ${t}`} className="rounded-full px-1.5 text-muted hover:text-danger" onClick={() => { setS((v) => v && { ...v, summary: { ...v.summary, times: v.summary.times.filter((x) => x !== t) } }); touch() }}>✕</button>
              </span>
            ))}
            <Input type="time" style={{ width: '8.5rem' }} value={newTime} onChange={(e) => setNewTime(e.target.value)} aria-label="Novo horário" />
            <Button type="button" variant="ghost" onClick={addTime} disabled={!newTime}>+ Horário</Button>
            <select className={sel} value={s.summary.timezone} onChange={(e) => sm({ timezone: e.target.value })} aria-label="Fuso horário">
              {tzs.map((z) => <option key={z} value={z}>{z.replace(/_/g, ' ')}</option>)}
            </select>
          </div>
          <p className="mt-1.5 text-xs text-muted">{cycleHint}</p>
        </Row>
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <span>Se algum job do ciclo ainda estiver rodando, esperar até</span>
          <Input type="number" min={0} max={240} style={{ width: '5.5rem' }} value={s.summary.wait_minutes} onChange={(e) => sm({ wait_minutes: Math.max(0, Math.min(240, Number(e.target.value))) })} aria-label="Minutos de espera" />
          <span>minutos (0 = enviar no horário; o que ainda estiver rodando aparece como "em andamento").</span>
        </div>
        <Check on={s.summary.only_problems} onChange={(v) => sm({ only_problems: v })}>Só enviar quando houver falha, aviso ou problema (agente offline, nuvem com erro)</Check>
        <Row label="Enviar para"><ListPicker channels={channels} value={s.summary.channel_ids} onChange={(v) => sm({ channel_ids: v })} /></Row>
        <Row label="Anexos do e-mail">
          <div className="flex flex-wrap gap-x-6 gap-y-2">
            <Check on={s.summary.attach_pdf} onChange={(v) => sm({ attach_pdf: v })}>Relatório completo em PDF (resumo, gráficos e o detalhe de cada execução)</Check>
            <Check on={s.summary.attach_logs} onChange={(v) => sm({ attach_logs: v })}>Logs das execuções (.zip)</Check>
          </div>
        </Row>
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant="ghost" onClick={sendNow}>Enviar um resumo agora</Button>
          <a href="/api/reports/daily.pdf" target="_blank" rel="noopener noreferrer" className="inline-flex items-center rounded-lg border border-border bg-surface px-3.5 py-2 text-sm font-medium hover:bg-bg">Ver o PDF das últimas 24 h</a>
        </div>
      </Section>
      <Section title="Agente offline" hint="Avisa quando um agente para de dar sinal (máquina desligada ou sem rede): os backups dele não vão rodar." on={s.offline.enabled} onToggle={(v) => of({ enabled: v })}>
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <span>Avisar depois de</span>
          <Input type="number" min={5} max={1440} style={{ width: '6rem' }} value={s.offline.minutes} onChange={(e) => of({ minutes: Number(e.target.value) })} aria-label="Minutos sem sinal" />
          <span>minutos sem sinal.</span>
        </div>
        <Row label="Enviar para"><ListPicker channels={channels} value={s.offline.channel_ids} onChange={(v) => of({ channel_ids: v })} /></Row>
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
