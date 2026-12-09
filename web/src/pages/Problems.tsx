import { useCallback, useEffect, useState } from 'react'
import { api, ApiError, fmtDate, type User } from '../api'
import { Button, Card, ErrorBox, Spinner } from '../ui'
import { FailureDetails } from '../Progress'

/** Problema encontrado nos backups (0.0.61): aberto e resolvido sozinho pelo Server, com nota opcional da equipe. */
export type Problem = {
  id: number; kind: 'job' | 'agent'; job_id?: number; agent_id?: number; job_name?: string; agent_name: string
  severity: 'failed' | 'warning' | 'missed' | 'offline'; status: 'open' | 'resolved'
  first_seen_at: string; last_seen_at: string; occurrences: number; first_run_id?: number; last_run_id?: number
  first_error?: string; last_error?: string; hint?: string
  agent_version_open?: string; server_version_open?: string
  resolved_at?: string; resolved_how?: 'run_ok' | 'agent_back' | 'job_deleted' | 'agent_deleted' | 'manual'; resolved_run_id?: number
  agent_version_resolved?: string; server_version_resolved?: string; job_changed_at?: string
  note?: string; note_by?: string; note_at?: string
}

type Filter = 'open' | 'resolved' | 'all'

const SEVERITY: Record<Problem['severity'], { label: string; cls: string }> = {
  failed: { label: 'Falha', cls: 'border-danger/40 bg-danger/10 text-danger' },
  warning: { label: 'Aviso', cls: 'border-accent/50 bg-accent/15 text-text' },
  missed: { label: 'Horário perdido', cls: 'border-danger/40 bg-danger/10 text-danger' },
  offline: { label: 'Agente fora do ar', cls: 'border-danger/40 bg-danger/10 text-danger' },
}

/** Quanto tempo o problema ficou (ou está) aberto, em linguagem natural. */
export function fmtSpan(a: string, b?: string) {
  const s = Math.max(0, Math.round(((b ? new Date(b) : new Date()).getTime() - new Date(a).getTime()) / 1000))
  if (s < 3600) return `${Math.max(1, Math.round(s / 60))} min`
  const h = Math.floor(s / 3600)
  if (h < 48) return `${h} h${s % 3600 >= 60 ? ` ${Math.floor((s % 3600) / 60)} min` : ''}`
  const d = Math.floor(h / 24)
  return `${d} dias${h % 24 ? ` e ${h % 24} h` : ''}`
}

/** Como foi resolvido: o que o sistema viu acontecer, em frases. */
export function resolution(p: Problem): string[] {
  const out: string[] = []
  switch (p.resolved_how) {
    case 'run_ok': out.push(`O backup de ${fmtDate(p.resolved_at ?? null)} terminou com sucesso.`); break
    case 'agent_back': out.push(`O agente voltou a se conectar em ${fmtDate(p.resolved_at ?? null)}.`); break
    case 'job_deleted': out.push('O job foi excluído.'); break
    case 'agent_deleted': out.push('O agente foi excluído ou revogado.'); break
    case 'manual': out.push(`Marcado como resolvido por ${p.note_by || 'um usuário'}.`); break
  }
  if (p.agent_version_open && p.agent_version_resolved && p.agent_version_open !== p.agent_version_resolved) {
    out.push(`No meio do caminho, o agente foi atualizado da versão ${p.agent_version_open} para a ${p.agent_version_resolved}.`)
  }
  if (p.server_version_open && p.server_version_resolved && p.server_version_open !== p.server_version_resolved) {
    out.push(`O Coruja Backup (Server) foi atualizado da versão ${p.server_version_open} para a ${p.server_version_resolved}.`)
  }
  if (p.job_changed_at) out.push(`O job foi alterado em ${fmtDate(p.job_changed_at)}.`)
  return out
}

export default function Problems({ me }: { me: User }) {
  const [filter, setFilter] = useState<Filter>('open')
  const [list, setList] = useState<Problem[] | null>(null)
  const [open, setOpen] = useState(0)
  const [err, setErr] = useState('')
  const load = useCallback(() => {
    api<{ problems: Problem[]; open: number }>('GET', `/api/problems?status=${filter}`)
      .then((r) => { setList(r.problems); setOpen(r.open); setErr('') })
      .catch((x) => setErr((x as ApiError).message))
  }, [filter])
  useEffect(() => {
    setList(null)
    load()
    const t = setInterval(load, 30000)
    return () => clearInterval(t)
  }, [load])
  const canNote = me.role !== 'viewer'
  const tabs: [Filter, string][] = [['open', `Abertos${open ? ` (${open})` : ''}`], ['resolved', 'Resolvidos'], ['all', 'Todos']]
  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-bold">Problemas</h1>
        <p className="text-muted">Os problemas encontrados nos backups e nos agentes, quando foram resolvidos e como. O Coruja abre e resolve cada um sozinho; a equipe pode deixar uma nota.</p>
      </div>
      <div role="tablist" aria-label="Filtrar problemas" className="inline-flex rounded-xl border border-border bg-surface p-1">
        {tabs.map(([k, label]) => (
          <button key={k} role="tab" type="button" aria-selected={filter === k} onClick={() => setFilter(k)}
            className={`rounded-lg px-3 py-1.5 text-sm font-medium transition ${filter === k ? 'bg-primary text-primary-contrast' : 'text-muted hover:text-text'}`}>{label}</button>
        ))}
      </div>
      <ErrorBox message={err} />
      {list === null && !err && <div className="flex items-center gap-2 text-muted"><Spinner />Carregando…</div>}
      {list && list.length === 0 && (
        <Card className="text-center text-muted">
          {filter === 'open' ? <><div className="text-lg font-semibold text-ok">Nenhum problema aberto 🎉</div><div className="mt-1 text-sm">Todos os jobs e agentes estão em dia.</div></> : 'Nenhum problema registrado ainda.'}
        </Card>
      )}
      <div className="space-y-4">
        {list?.map((p) => <ProblemCard key={p.id} p={p} canNote={canNote} onSaved={load} />)}
      </div>
    </div>
  )
}

function ProblemCard({ p, canNote, onSaved }: { p: Problem; canNote: boolean; onSaved: () => void }) {
  const [editing, setEditing] = useState<'' | 'note' | 'resolve'>('')
  const [text, setText] = useState(p.note ?? '')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const isOpen = p.status === 'open'
  const sev = SEVERITY[p.severity] ?? SEVERITY.failed
  const title = p.kind === 'agent' ? `Agente ${p.agent_name}` : p.job_name || 'Job excluído'
  const runLink = (id?: number) => (id && p.job_id ? `#/historico?job=${p.job_id}&run=${id}` : '')
  function save(resolve: boolean) {
    setBusy(true)
    api('PATCH', `/api/problems/${p.id}`, { note: text, resolve })
      .then(() => { setEditing(''); setErr(''); onSaved() })
      .catch((x) => setErr((x as ApiError).message))
      .finally(() => setBusy(false))
  }
  return (
    <Card className={`space-y-3 border-l-4 ${isOpen ? 'border-l-danger' : 'border-l-ok'}`}>
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="truncate text-lg font-semibold">{title}</h2>
            <span className={`rounded-full border px-2 py-0.5 text-xs font-medium ${sev.cls}`}>{sev.label}</span>
            <span className={`rounded-full px-2 py-0.5 text-xs font-semibold ${isOpen ? 'bg-danger/15 text-danger' : 'bg-ok/15 text-ok'}`}>{isOpen ? 'Aberto' : 'Resolvido'}</span>
          </div>
          {p.kind === 'job' && <div className="text-sm text-muted">Agente {p.agent_name || '—'}</div>}
        </div>
        {isOpen && <div className="text-right text-sm text-muted">aberto há <b className="text-text">{fmtSpan(p.first_seen_at)}</b></div>}
      </div>

      <dl className="grid grid-cols-1 gap-x-6 gap-y-2 text-sm sm:grid-cols-3">
        <div><dt className="text-xs text-muted">Encontrado em</dt><dd>{fmtDate(p.first_seen_at)}{runLink(p.first_run_id) && <> · <a className="text-primary hover:underline" href={runLink(p.first_run_id)}>ver</a></>}</dd></div>
        <div><dt className="text-xs text-muted">{p.kind === 'agent' ? 'Última verificação' : 'Última ocorrência'}</dt><dd>{fmtDate(p.last_seen_at)}{p.kind === 'job' && <span className="text-muted"> · {p.occurrences} {p.occurrences === 1 ? 'vez' : 'vezes'}</span>}</dd></div>
        <div><dt className="text-xs text-muted">Resolvido em</dt><dd>{p.resolved_at ? <>{fmtDate(p.resolved_at)} <span className="text-muted">· ficou aberto {fmtSpan(p.first_seen_at, p.resolved_at)}</span></> : <span className="text-danger">ainda aberto</span>}</dd></div>
      </dl>

      {p.last_error && (isOpen
        ? <FailureDetails status={p.severity === 'warning' ? 'warning' : 'failed'} error={p.last_error} hint={p.hint} />
        : <details className="text-sm"><summary className="cursor-pointer text-muted hover:text-text">O que aconteceu</summary><div className="mt-2"><FailureDetails status={p.severity === 'warning' ? 'warning' : 'failed'} error={p.last_error} /></div></details>)}
      {p.first_error && p.first_error !== p.last_error && (
        <details className="text-sm"><summary className="cursor-pointer text-muted hover:text-text">Primeiro erro ({fmtDate(p.first_seen_at)})</summary><p className="mt-1 break-words font-mono text-xs">{p.first_error}</p></details>
      )}

      {!isOpen && (
        <div className="rounded-lg border border-ok/40 bg-ok/10 px-3 py-2.5 text-sm">
          <div className="font-semibold text-ok">Como foi resolvido</div>
          <ul className="mt-1 list-disc space-y-0.5 pl-5">
            {resolution(p).map((l, i) => <li key={i}>{l}</li>)}
          </ul>
          {runLink(p.resolved_run_id) && <a className="mt-1 inline-block text-primary hover:underline" href={runLink(p.resolved_run_id)}>Ver o backup que deu certo →</a>}
        </div>
      )}

      {p.note && editing === '' && (
        <div className="rounded-lg border border-border bg-bg px-3 py-2.5 text-sm">
          <div className="text-xs font-semibold uppercase tracking-wide text-muted">Nota da equipe</div>
          <p className="mt-1 whitespace-pre-wrap">{p.note}</p>
          <div className="mt-1 text-xs text-muted">{p.note_by}{p.note_at ? ` · ${fmtDate(p.note_at)}` : ''}</div>
        </div>
      )}

      {editing !== '' && (
        <div className="space-y-2">
          <label className="block text-sm font-medium" htmlFor={`nota-${p.id}`}>{editing === 'resolve' ? 'O que foi feito para resolver?' : 'Nota da equipe'}</label>
          <textarea id={`nota-${p.id}`} autoFocus rows={3} maxLength={4000} value={text} onChange={(e) => setText(e.target.value)}
            placeholder={editing === 'resolve' ? 'Ex.: corrigi a view v_obras no banco de origem.' : 'Ex.: estamos acompanhando; o disco foi trocado.'}
            className="w-full rounded-lg border border-border bg-surface px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-accent" />
          <ErrorBox message={err} />
          <div className="flex flex-wrap gap-2">
            <Button type="button" disabled={busy || (editing === 'resolve' && !text.trim())} onClick={() => save(editing === 'resolve')}>{busy ? 'Salvando…' : editing === 'resolve' ? 'Marcar como resolvido' : 'Salvar nota'}</Button>
            <Button type="button" variant="ghost" onClick={() => { setEditing(''); setText(p.note ?? ''); setErr('') }}>Cancelar</Button>
          </div>
        </div>
      )}

      {canNote && editing === '' && (
        <div className="flex flex-wrap gap-2 border-t border-border pt-3">
          <Button type="button" variant="ghost" onClick={() => setEditing('note')}>{p.note ? 'Editar a nota' : 'Escrever uma nota'}</Button>
          {isOpen && <Button type="button" variant="ghost" onClick={() => setEditing('resolve')}>Marcar como resolvido…</Button>}
        </div>
      )}
    </Card>
  )
}
