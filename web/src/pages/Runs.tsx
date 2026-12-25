import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Job, Restore, RESTORE_KIND, Run, RunCopy, RunLog, StepsStorage, User, api, ApiError, fmtBytes, fmtDate, fmtDuration, STATUS } from '../api'
import { Combo, ComboOption } from '../Combo'
import { RestoreWatch, cancelRestore, restoreActive, useRestore } from '../RestoreWatch'
import { pararBackup } from '../StopRun'
import { FailureDetails, RunProgress } from '../Progress'
import { Badge, Button, Card, CopyBox, ErrorBox, Modal, Spinner } from '../ui'
import { confirmar } from '../Dialogs'
import PeriodPicker, { Period, presetPeriod } from '../Period'

export function StatusBadge({ s, canceling }: { s: string; canceling?: boolean }) {
  const v = STATUS[s] ?? { label: s, tone: 'off' as const }
  if ((s === 'running' || s === 'queued') && canceling) {
    return <span className="inline-flex items-center gap-1.5 rounded-full bg-danger/10 px-2 py-0.5 text-xs font-medium text-danger"><Spinner />Cancelando…</span>
  }
  if (s === 'running' || s === 'queued') {
    return <span className="inline-flex items-center gap-1.5 rounded-full bg-primary/10 px-2 py-0.5 text-xs font-medium text-primary"><Spinner />{v.label}</span>
  }
  return <Badge tone={v.tone}>{v.label}</Badge>
}

export default function Runs({ me, jobFilter, restoreParam = 0 }: { me: User; jobFilter: number; restoreParam?: number }) {
  const [tab, setTab] = useState<'backups' | 'restores'>(restoreParam ? 'restores' : 'backups')
  const [runs, setRuns] = useState<Run[]>([])
  const [restores, setRestores] = useState<Restore[]>([])
  const [jobs, setJobs] = useState<Job[]>([])
  const [status, setStatus] = useState('')
  const [agent, setAgent] = useState(0)
  const [job, setJob] = useState(jobFilter)
  const [runFilter, setRunFilter] = useState(0) // "Restaurado N vezes · ver": as restaurações de um backup
  const [err, setErr] = useState('')
  const [open, setOpen] = useState<number | null>(null)
  const [openRestore, setOpenRestore] = useState<number | null>(restoreParam || null)
  const [period, setPeriod] = useState<Period | null>(null) // null = todo o período (as mais recentes)
  const limit = period ? 500 : 200
  useEffect(() => { if (restoreParam) { setTab('restores'); setOpenRestore(restoreParam) } }, [restoreParam])

  // job com etapas: o filtro inclui as etapas dele (nas restaurações, cada etapa tem o próprio registro)
  const jobIds = useMemo(() => (job ? [job, ...jobs.filter((j) => j.parent_id === job).map((j) => j.id)] : []), [job, jobs])
  const periodQ = useCallback((q: URLSearchParams) => {
    if (!period) return
    const cur = period.preset === 'custom' ? period : presetPeriod(period.preset)
    q.set('from', cur.from); q.set('to', cur.to); q.set('tz', Intl.DateTimeFormat().resolvedOptions().timeZone)
  }, [period])
  const loadRuns = useCallback(() => {
    const q = new URLSearchParams({ limit: String(limit) })
    if (status) q.set('status', status)
    if (job) q.set('job_id', String(job))
    if (agent) q.set('agent_id', String(agent))
    periodQ(q)
    return api<{ runs: Run[] }>('GET', `/api/runs?${q}`).then((r) => { setRuns(r.runs); setErr('') }).catch((x) => setErr((x as ApiError).message))
  }, [status, job, agent, periodQ, limit])
  const loadRestores = useCallback(() => {
    const q = new URLSearchParams({ limit: String(limit) })
    if (status && tab === 'restores') q.set('status', status)
    if (jobIds.length) q.set('job', jobIds.join(','))
    if (agent) q.set('agent', String(agent))
    if (runFilter) q.set('run', String(runFilter))
    periodQ(q)
    return api<{ restores: Restore[] }>('GET', `/api/restores?${q}`).then((r) => { setRestores(r.restores); setErr('') }).catch((x) => setErr((x as ApiError).message))
  }, [status, tab, jobIds, agent, runFilter, periodQ, limit])
  const load = useCallback(() => { loadRuns(); loadRestores() }, [loadRuns, loadRestores])
  const anyRunning = runs.some((r) => r.status === 'running' || r.status === 'queued') || restores.some((r) => restoreActive(r.status))
  useEffect(() => { load() }, [load])
  useEffect(() => { const t = setInterval(load, anyRunning ? 2000 : 5000); return () => clearInterval(t) }, [load, anyRunning])
  useEffect(() => { api<{ jobs: Job[] }>('GET', '/api/jobs').then((r) => setJobs(r.jobs)).catch(() => {}) }, [])
  useEffect(() => setJob(jobFilter), [jobFilter])
  function pickTab(t: 'backups' | 'restores') { setTab(t); setStatus('') }

  // seletores com busca, como no Restaurar (0.0.65): o servidor e o job ("tokio · mysql-prod-9.0"), agrupados por tipo
  const serverOptions = useMemo<ComboOption[]>(() => {
    const m = new Map<number, { name: string; online: boolean; n: number }>()
    for (const j of jobs) {
      const v = m.get(j.agent_id) ?? { name: j.agent_name, online: j.agent_online, n: 0 }
      if (j.kind !== 'group') v.n++
      m.set(j.agent_id, v)
    }
    const list = [...m.entries()].sort((a, b) => a[1].name.localeCompare(b[1].name, 'pt-BR'))
      .map(([id, v]) => ({ id, label: v.name, dot: v.online ? 'ok' as const : 'off' as const, hint: `${v.n} ${v.n === 1 ? 'job' : 'jobs'}` }))
    return [{ id: 0, label: 'Todos os servidores', hint: `${list.length} ${list.length === 1 ? 'servidor' : 'servidores'}` }, ...list]
  }, [jobs])
  const jobOptions = useMemo<ComboOption[]>(() => {
    const parents = new Map(jobs.filter((j) => j.kind === 'group').map((j) => [j.id, j]))
    const mine = jobs.filter((j) => !agent || j.agent_id === agent)
    const name = (j: Job) => `${j.agent_name} · ${j.step_label || j.name}`
    const order = (a: Job, b: Job) => name(a).localeCompare(name(b), 'pt-BR')
    const of = (kind: string) => mine.filter((j) => j.kind === kind).sort(order)
    const opt = (j: Job, group: string): ComboOption => {
      const p = j.parent_id ? parents.get(j.parent_id) : undefined
      return { id: j.id, label: name(j), group, hint: p ? `etapa de ${p.name}` : j.kind === 'group' ? 'todas as etapas' : undefined, search: j.name }
    }
    const groups: [string, Job[]][] = [['Jobs com etapas (todas as etapas)', of('group')], ['Arquivos', of('files')], ['Bancos de dados', of('database')], ['MikroTik', of('mikrotik')]]
    const total = mine.filter((j) => j.kind !== 'group').length
    return [{ id: 0, label: 'Todos os jobs', hint: `${total} ${total === 1 ? 'job' : 'jobs'}` }, ...groups.flatMap(([g, list]) => list.map((j) => opt(j, `${g} (${list.length})`)))]
  }, [jobs, agent])
  useEffect(() => { if (agent && job && !jobs.some((j) => j.id === job && j.agent_id === agent)) setJob(0) }, [agent, job, jobs])

  const runFilterRun = runFilter ? restores.find((x) => x.run_id === runFilter) : undefined
  const filtered = period || status || job !== 0 || agent !== 0 || runFilter !== 0
  const statuses = tab === 'backups' ? Object.entries(STATUS) : (['running', 'ok', 'failed', 'canceled'] as const).map((k) => [k, STATUS[k]] as const)
  const tabCls = (t: string) => `-mb-px border-b-2 px-3 py-2 text-sm font-medium ${tab === t ? 'border-primary text-primary' : 'border-transparent text-muted hover:text-text'}`
  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-2xl font-semibold">Histórico</h1>
        <p className="text-sm text-muted">Cada backup e cada restauração, com o log completo.</p>
      </div>
      <div className="grid gap-3 md:grid-cols-2">
        <Combo label="Servidor" options={serverOptions} value={agent} onChange={setAgent} placeholder="Buscar servidor…" empty="Nenhum servidor com esse nome." />
        <Combo label="Job" options={jobOptions} value={job} onChange={setJob} placeholder="Buscar job…" empty="Nenhum job com esse nome." />
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <select aria-label="Filtrar por estado" className="rounded-lg border border-border bg-surface px-2.5 py-2 text-sm" value={status} onChange={(e) => setStatus(e.target.value)}>
          <option value="">Todos os estados</option>
          {statuses.map(([k, v]) => <option key={k} value={k}>{k === 'running' && tab === 'restores' ? 'Em andamento' : v.label}</option>)}
        </select>
        <PeriodPicker value={period} onChange={setPeriod} allowAll align="left" />
        {filtered && <button type="button" className="text-sm text-primary hover:underline" onClick={() => { setPeriod(null); setStatus(''); setJob(0); setAgent(0); setRunFilter(0) }}>Limpar filtros</button>}
      </div>
      <div role="tablist" aria-label="O que mostrar" className="flex gap-1 border-b border-border">
        <button role="tab" type="button" aria-selected={tab === 'backups'} className={tabCls('backups')} onClick={() => pickTab('backups')}>Backups</button>
        <button role="tab" type="button" aria-selected={tab === 'restores'} className={tabCls('restores')} onClick={() => pickTab('restores')}>
          Restaurações ({restores.length >= limit ? `${limit}+` : restores.length}){restores.some((r) => restoreActive(r.status)) && <span className="ml-1.5 inline-block h-2 w-2 animate-pulse rounded-full bg-primary align-middle" aria-label="em andamento" />}
        </button>
      </div>
      <ErrorBox message={err} />
      {tab === 'backups' && <>
        {runs.length >= limit && <p className="-mt-3 text-xs text-muted">Mostrando as {limit} execuções mais recentes{period ? ' do período' : ''}. Escolha um período menor para ver as mais antigas.</p>}
        <Card className="tabela-cards-caixa overflow-x-auto p-0">
          <table className="tabela-cards w-full text-sm">
            <thead className="border-b border-border text-left text-muted">
              <tr><th className="p-3">Quando</th><th className="p-3">Job</th><th className="p-3">Tipo</th><th className="p-3">Estado</th><th className="p-3">Storage</th><th className="p-3">Duração</th><th className="p-3">Tamanho</th><th className="p-3">Itens</th></tr>
            </thead>
            <tbody>
              {runs.length === 0 && <tr><td colSpan={8} className="p-6 text-center text-muted">Nenhuma execução encontrada.</td></tr>}
              {runs.map((r) => (
                <tr key={r.id} className="cursor-pointer border-b border-border last:border-0 hover:bg-bg" onClick={() => setOpen(r.id)}>
                  <td className="p-3 whitespace-nowrap">{fmtDate(r.started_at ?? r.scheduled_for ?? r.created_at)}<div className="text-xs text-muted">{r.trigger === 'manual' ? 'manual' : 'agendado'}</div></td>
                  <td className="p-3 whitespace-nowrap"><b>{r.job_name}</b><div className="text-xs text-muted">{r.agent_name}</div></td>
                  <td className="p-3 whitespace-nowrap"><KindTag r={r} /></td>
                  <td className="p-3" data-card={r.status === 'running' && !r.cancel_requested ? 'full' : undefined}><StatusBadge s={r.status} canceling={r.cancel_requested} />{r.status === 'running' && !r.cancel_requested && <div className="mt-1 w-full sm:w-44"><RunProgress run={r} size="sm" /></div>}</td>
                  <td data-card="full" className="p-3"><StorageCell r={r} /></td>
                  <td className="p-3 whitespace-nowrap text-muted">{r.status === 'skipped' ? '—' : fmtDuration(r.started_at, r.finished_at ?? (r.status === 'running' ? new Date().toISOString() : null))}</td>
                  <td className="p-3 whitespace-nowrap text-muted">{fmtBytes(r.bytes_output)}</td>
                  <td className="p-3 text-muted">{r.files || '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </Card>
      </>}
      {tab === 'restores' && <>
        {runFilter !== 0 && <p className="-mt-2 text-sm">Restaurações do backup <b className="font-mono">{runFilterRun?.backup_name ?? `#${runFilter}`}</b> · <button type="button" className="text-primary hover:underline" onClick={() => setRunFilter(0)}>ver todas</button></p>}
        <RestoreTable list={restores} onOpen={setOpenRestore} />
        {restores.length >= limit && <p className="text-xs text-muted">Mostrando as {limit} restaurações mais recentes{period ? ' do período' : ''}.</p>}
      </>}
      {open !== null && <Modal title="Detalhe da execução" onClose={() => setOpen(null)}><Detail key={open} id={open} me={me} onChange={load} onOpen={setOpen}
        onRestores={(runId) => { setOpen(null); setRunFilter(runId); setTab('restores'); setStatus('') }} /></Modal>}
      {openRestore !== null && <Modal title="Detalhe da restauração" onClose={() => setOpenRestore(null)}><RestoreDetail key={openRestore} id={openRestore} me={me} onChange={loadRestores}
        onRun={(id) => { setOpenRestore(null); setOpen(id) }} /></Modal>}
    </div>
  )
}

function RestoreStatus({ x }: { x: Restore }) {
  if (restoreActive(x.status)) return <StatusBadge s="running" canceling={x.cancel_requested} />
  return <StatusBadge s={x.status} />
}

const fmtShort = (d: string | null) => (d ? new Date(d).toLocaleString('pt-BR', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' }) : '—')

function RestoreTable({ list, onOpen }: { list: Restore[]; onOpen: (id: number) => void }) {
  return (
    <Card className="tabela-cards-caixa p-0">
      <table className="tabela-cards w-full text-sm sm:table-fixed">
        <thead className="border-b border-border text-left text-muted">
          <tr><th className="w-[17%] p-3">Quando</th><th className="w-[18%] p-3">Backup</th><th className="w-[19%] p-3">O quê</th><th className="w-[26%] p-3">Estado</th><th className="w-[20%] p-3">Para onde</th></tr>
        </thead>
        <tbody>
          {list.length === 0 && <tr><td colSpan={5} className="p-6 text-center text-muted">Nenhuma restauração encontrada.</td></tr>}
          {list.map((x) => (
            <tr key={x.id} className="cursor-pointer border-b border-border last:border-0 hover:bg-bg" onClick={() => onOpen(x.id)}>
              <td className="p-3"><div className="break-words">{fmtDate(x.started_at ?? x.created_at)}</div><div className="truncate text-xs text-muted" title={x.username}>#{x.id}{x.username ? ` · ${x.username}` : ''}</div></td>
              <td className="p-3"><b className="block break-words">{x.job_name}</b><div className="break-words text-xs text-muted">{x.source_agent_name}{x.backup_at ? ` · de ${fmtShort(x.backup_at)}` : ''}</div></td>
              <td className="p-3"><Badge tone="off">{RESTORE_KIND[x.kind] ?? x.kind}</Badge><div className="mt-1 line-clamp-2 break-words text-xs text-muted" title={x.what}>{x.what}</div></td>
              <td className="p-3" data-card={x.status === 'running' && !x.cancel_requested ? 'full' : undefined}><RestoreStatus x={x} />
                {x.status === 'running' && !x.cancel_requested && <div className="mt-1 w-full min-w-0"><RunProgress run={{ status: 'running', phase: x.phase, progress_pct: x.progress_pct, progress: x.progress }} size="sm" /></div>}
                {x.status === 'failed' && x.error && <div className="mt-1 line-clamp-2 break-words text-xs text-danger" title={x.error}>{x.error}</div>}
                {!restoreActive(x.status) && <div className="mt-1 text-xs text-muted">{fmtDuration(x.started_at, x.finished_at)}{x.bytes > 0 ? ` · ${fmtBytes(x.bytes)}` : ''}</div>}</td>
              <td className="p-3"><div className="line-clamp-2 break-words" title={x.destination}>{x.destination || '—'}</div>{x.agent_id !== 0 && x.agent_id !== x.source_agent_id && <div className="truncate text-xs text-muted">em {x.agent_name}</div>}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </Card>
  )
}

function RestoreDetail({ id, me, onChange, onRun }: { id: number; me: User; onChange: () => void; onRun: (runId: number) => void }) {
  const { x, logs } = useRestore(id)
  const [err, setErr] = useState('')
  const box = useRef<HTMLPreElement>(null)
  useEffect(() => { if (box.current) box.current.scrollTop = box.current.scrollHeight }, [logs.length])
  useEffect(() => { if (x && !restoreActive(x.status)) onChange() }, [x?.status]) // eslint-disable-line react-hooks/exhaustive-deps
  if (!x) return <p className="text-muted">Carregando…</p>
  const active = restoreActive(x.status)
  const canCancel = active && !x.cancel_requested && me.role !== 'viewer' && !(x.kind === 'mikrotik' && x.phase === 'rebooting')
  const color = (l: string) => (l === 'error' ? 'text-danger' : l === 'warn' ? 'text-accent' : 'text-text')
  return (
    <div className="space-y-4 text-sm">
      <div className="flex flex-wrap items-center gap-3">
        <b className="text-base">{x.job_name}</b><RestoreStatus x={x} /><Badge tone="off">{RESTORE_KIND[x.kind] ?? x.kind}</Badge>
        {canCancel && <Button variant="danger" className="ml-auto" onClick={() => cancelRestore(x, setErr)}>Cancelar</Button>}
      </div>
      <ErrorBox message={err} />
      {active && !x.cancel_requested && <div className="rounded-lg border border-border p-3"><RunProgress run={{ status: 'running', phase: x.phase, progress_pct: x.progress_pct, progress: x.progress }} /></div>}
      {active && x.cancel_requested && <div role="status" className="flex items-start gap-2.5 rounded-lg border border-danger/40 bg-danger/10 px-3 py-2.5 text-danger"><Spinner className="mt-0.5 h-4 w-4 shrink-0" /><span><b>Cancelando, aguarde…</b> O que já foi restaurado fica onde está.</span></div>}
      {x.status === 'failed' && <FailureDetails status="failed" error={x.error || 'a restauração falhou'} />}
      {x.status === 'canceled' && <div className="rounded-lg border border-border bg-bg px-3 py-2 text-muted">Cancelada{x.error && x.error !== 'cancelado pelo usuário' ? `: ${x.error}` : ''}. O que já tinha sido restaurado ficou onde está{x.kind === 'files' || x.kind === 'extract' ? ' (a pasta de restauração pode estar incompleta)' : ''}.</div>}
      <div className="grid items-stretch gap-2 sm:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)]">
        <div className="min-w-0 rounded-lg border border-border bg-bg p-3">
          <div className="text-xs font-medium uppercase tracking-wide text-muted">Origem</div>
          <div className="mt-1 font-semibold">{x.source_agent_name || '—'}</div>
          <div className="text-muted">{x.job_name}{x.backup_at ? ` · backup de ${fmtDate(x.backup_at)}` : ''}</div>
          {x.backup_name && <div className="mt-1 truncate font-mono text-xs text-muted" title={x.backup_name}>{x.backup_name}</div>}
          {x.run_id > 0 && <button type="button" className="mt-2 text-xs text-primary hover:underline" onClick={() => onRun(x.run_id)}>Ver este backup →</button>}
        </div>
        <div className="flex items-center justify-center text-xl text-muted" aria-hidden="true"><span className="max-sm:rotate-90">→</span></div>
        <div className="min-w-0 rounded-lg border border-border bg-bg p-3">
          <div className="text-xs font-medium uppercase tracking-wide text-muted">Destino</div>
          {x.kind === 'download' || x.destination === 'navegador' ? <>
            <div className="mt-1 font-semibold">Download pelo navegador</div>
            <div className="text-muted">{x.agent_id === 0 ? 'baixado pelo Coruja, direto da nuvem' : `preparado em ${x.agent_name}`}</div>
          </> : <>
            <div className="mt-1 font-semibold">{x.agent_id === 0 ? 'Coruja (direto da nuvem)' : x.agent_name || '—'}{x.agent_id !== 0 && x.agent_id === x.source_agent_id && <span className="font-normal text-muted"> (o mesmo servidor)</span>}</div>
            <div className="break-words text-muted">{x.destination || '—'}</div>
          </>}
        </div>
      </div>
      <div><div className="text-xs text-muted">O que foi pedido</div><div className="break-words">{x.what || '—'}</div></div>
      <dl className="grid grid-cols-2 gap-x-4 gap-y-2 sm:grid-cols-3">
        <div className="col-span-2 min-w-0 sm:col-span-1"><dt className="text-xs text-muted">Pedido por</dt><dd className="truncate" title={x.username}>{x.username || '—'}</dd></div>
        <Item k="Início" v={fmtDate(x.started_at ?? x.created_at)} /><Item k="Fim" v={fmtDate(x.finished_at)} />
        <Item k={active ? 'Até agora' : 'Duração'} v={fmtDuration(x.started_at, x.finished_at ?? (active ? new Date().toISOString() : null))} /><Item k="Restaurado" v={x.bytes ? fmtBytes(x.bytes) : '—'} /><Item k="Itens" v={x.items ? String(x.items) : '—'} />
      </dl>
      <div>
        <div className="mb-1 font-medium">Log</div>
        <pre ref={box} className="max-h-72 overflow-y-auto whitespace-pre-wrap break-words rounded-lg border border-border bg-bg p-3 text-xs leading-relaxed">
          {logs.length === 0 ? <span className="text-muted">Sem registros.</span> : logs.map((l) => <div key={l.seq} className={color(l.level)}><span className="text-muted">{new Date(l.at).toLocaleTimeString('pt-BR')} </span>{l.text}</div>)}
        </pre>
      </div>
    </div>
  )
}

type JobInfo = { kind?: string; format?: string; has_cloud?: boolean; net_destination?: boolean; keep?: number; engine?: string }

function Detail({ id, me, onChange, onOpen, onRestores }: { id: number; me: User; onChange: () => void; onOpen: (id: number) => void; onRestores: (runId: number) => void }) {
  const [run, setRun] = useState<Run | null>(null)
  const [steps, setSteps] = useState<Run[] | null>(null) // job com várias etapas: o resultado de cada uma
  const [groupRun, setGroupRun] = useState(0)            // etapa: a execução do job principal
  const [copies, setCopies] = useState<RunCopy[]>([])     // cópias em outros storages (0.0.47)
  const [pendingCopies, setPendingCopies] = useState<{ copy_id: number; label: string }[]>([]) // cópias do job sem este backup
  const [job, setJob] = useState<JobInfo>({})
  const [logs, setLogs] = useState<RunLog[]>([])
  const [note, setNote] = useState('')
  const [err, setErr] = useState('')
  const [live, setLive] = useState(false)
  const [canceling, setCanceling] = useState(false)
  const [restoreCount, setRestoreCount] = useState(0) // restaurações deste backup (0.0.65)
  const [extractId, setExtractId] = useState(0)       // a extração pedida aqui, acompanhada com a barra
  const [pending, setPending] = useState(0) // segundos restantes de atualização após uma ação (reenviar/extrair)
  const box = useRef<HTMLPreElement>(null)
  const stick = useRef(true)
  const lastSeq = useRef(0)

  const merge = useCallback((add: RunLog[]) => {
    if (!add.length) return
    setLogs((cur) => {
      const m = new Map(cur.map((l) => [l.seq, l]))
      add.forEach((l) => m.set(l.seq, l))
      const out = [...m.values()].sort((a, b) => a.seq - b.seq)
      lastSeq.current = out.length ? out[out.length - 1].seq : 0
      return out
    })
  }, [])

  const load = useCallback(() => {
    api<{ run: Run; logs: RunLog[]; job: JobInfo; steps?: Run[]; group_run_id?: number; copies?: RunCopy[]; pending_copies?: { copy_id: number; label: string }[]; restores?: number }>('GET', `/api/runs/${id}`).then((d) => { setRun(d.run); setRestoreCount(d.restores ?? 0); setCopies(d.copies ?? []); setPendingCopies(d.pending_copies ?? []); setJob(d.job ?? {}); merge(d.logs); setSteps(d.steps ?? null); setGroupRun(d.group_run_id ?? 0) }).catch((x) => setErr((x as ApiError).message))
  }, [id, merge])
  useEffect(() => { load() }, [load])

  // transmissão ao vivo enquanto a execução roda; depois dela, só atualiza se houver uma ação em andamento
  const running = run && (run.status === 'running' || run.status === 'queued')
  useEffect(() => {
    if (!running) return
    const es = new EventSource(`/api/runs/${id}/stream?after=${lastSeq.current}`)
    setLive(true)
    es.addEventListener('log', (e) => merge([JSON.parse((e as MessageEvent).data)]))
    es.addEventListener('run', (e) => setRun(JSON.parse((e as MessageEvent).data)))
    es.addEventListener('end', () => { es.close(); setLive(false); load(); onChange() })
    es.onerror = () => { es.close(); setLive(false); setTimeout(load, 3000) } // cai para a atualização comum
    return () => { es.close(); setLive(false) }
  }, [id, running, merge, load, onChange])
  useEffect(() => {
    if (pending <= 0) return
    const t = setInterval(() => { load(); setPending((p) => p - 3) }, 3000)
    return () => clearInterval(t)
  }, [pending, load])
  useEffect(() => { if (stick.current && box.current) box.current.scrollTop = box.current.scrollHeight }, [logs])

  useEffect(() => { if (!running) setCanceling(false) }, [running])
  // a duração corre na tela enquanto o backup roda (0.0.77)
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!running) return
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [running])
  if (!run) return <p className="text-muted">{err || 'Carregando…'}</p>
  const r = run
  const color = (l: string) => (l === 'error' ? 'text-danger' : l === 'warn' ? 'text-accent' : 'text-text')
  const canAct = me.role !== 'viewer' && !running && !!r.output_name
  const isDir = isDirBackup(r.output_name) || (!r.output_name && job.format === 'dir')
  const post = (path: string, body?: unknown, ok?: string) => api<{ restore_id?: number }>('POST', path, body).then((d) => { setErr(''); if (d?.restore_id) { setExtractId(d.restore_id); setNote(''); return } setPending(60); if (ok) setNote(ok) }).catch((x) => { setNote(''); setErr((x as ApiError).message) })
  return (
    <div className="space-y-4 text-sm">
      <div className="flex flex-wrap items-center gap-3">
        <b className="text-base">{r.job_name}</b><StatusBadge s={r.status} canceling={r.cancel_requested || canceling} />
        <span className="text-muted">{r.agent_name}</span>
        {live && <span className="inline-flex items-center gap-1 text-xs text-ok"><span className="inline-block h-2 w-2 animate-pulse rounded-full bg-ok" />ao vivo</span>}
        {running && me.role !== 'viewer' && <Button variant="danger" className="ml-auto" disabled={canceling || r.cancel_requested} onClick={async () => {
          // 0.0.98: pergunta se quer mesmo parar e o que fazer com o que já foi copiado (como na lista de Jobs)
          const kind = job.kind === 'group' ? 'misto' : isDir ? 'pasta' : 'arquivo'
          try {
            if (!(await pararBackup({ runId: r.id, agentId: r.agent_id, name: r.job_name, kind, group: job.kind === 'group' }))) return
            setCanceling(true); setErr(''); onChange(); load()
          } catch (x) { setCanceling(false); setErr((x as ApiError).message) }
        }}>{canceling || r.cancel_requested ? <span className="inline-flex items-center gap-2"><Spinner className="h-3.5 w-3.5" />Cancelando…</span> : 'Parar o backup'}</Button>}
      </div>
      {running && (r.cancel_requested || canceling) && (
        <div role="status" className="flex items-start gap-2.5 rounded-lg border border-danger/40 bg-danger/10 px-3 py-2.5 text-danger">
          <Spinner className="mt-0.5 h-4 w-4 shrink-0" />
          <span><b>Cancelando, aguarde…</b> O agente está interrompendo o backup e cuidando do que já foi copiado, como você escolheu (o log abaixo mostra o que ficou).</span>
        </div>
      )}
      <ErrorBox message={err} />
      {!running && (r.status === 'failed' || r.status === 'missed' || r.status === 'warning') && <FailureDetails status={r.status} error={r.error} hint={r.hint} />}
      {note && <div className="rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-ok">{note}</div>}
      {r.status === 'skipped' && <div className="rounded-lg border border-border bg-bg px-3 py-2 text-muted"><b className="text-text">Esta execução não rodou.</b> {r.error ? `${r.error.replace(/^pulado:\s*/, '').replace(/^./, (c) => c.toUpperCase())}.` : ''} Não é uma falha: o horário foi pulado para não rodar dois backups do mesmo job ao mesmo tempo.</div>}
      {running && !(r.cancel_requested || canceling) && <div className="rounded-lg border border-border p-3"><RunProgress run={r} /></div>}
      {r.status !== 'skipped' && <dl className="grid grid-cols-2 gap-x-4 gap-y-2 sm:grid-cols-3">
        <Item k="Início" v={fmtDate(r.started_at)} /><Item k="Fim" v={running ? 'em andamento' : fmtDate(r.finished_at)} /><Item k={running ? 'Até agora' : 'Duração'} v={fmtDuration(r.started_at, r.finished_at ?? (running ? new Date(now).toISOString() : null))} />
        <Item k={r.backup_kind === 'incremental' ? (isDir ? 'Copiado (novo ou alterado)' : 'Origem (alterada)') : isDir ? 'Copiado' : 'Origem'} v={fmtBytes(r.bytes_source)} /><Item k={isDir ? 'Gravado no destino' : running ? 'Gerado até agora' : 'Arquivo gerado'} v={fmtBytes(r.bytes_output)} /><Item k="Itens" v={String(r.files || '—')} />
        <Item k="Tipo" v={r.backup_kind === 'incremental' ? (isDir ? 'Incremental (o que não mudou é link físico)' : 'Incremental (só o que mudou)') : 'Completo (full)'} />
        {job.kind !== 'group' && (<>
        <div className="col-span-2 sm:col-span-3"><Item k={(isDir ? 'Pasta (arquivos abertos)' : 'Arquivo') + (running && r.output_name ? ' · sendo gravada' : '')} v={r.output_name || (running ? 'definido em instantes…' : r.status === 'failed' || r.status === 'canceled' ? 'não gerado: o backup não chegou ao fim' : '—')} /></div>
        <div className="col-span-2 sm:col-span-3"><Item k={isDir ? 'SHA-256 do catálogo da pasta' : 'SHA-256'} v={r.sha256 || '—'} mono /></div>
        </>)}
        {r.cloud_status === 'none' && !!r.steps_storage?.with_storage && <div className="col-span-2 sm:col-span-3"><Item k={`Storage das etapas (${stepsStorageText(r.steps_storage).status})`} v={r.steps_storage.dests.join(' · ') || '—'} /></div>}
        {r.cloud_status !== 'none' && <div className="col-span-2 sm:col-span-3"><Item k={`Storage (${r.cloud_status === 'ok' ? `conferido por ${r.cloud_verified_by}` : 'envio falhou'})`} v={r.dest_name ? `${r.dest_name} › ${r.cloud_path || '—'}` : r.cloud_path || '—'} /></div>}
        {copies.map((c, i) => (
          <div key={c.copy_id} className="col-span-2 sm:col-span-3">
            <Item k={`Cópia ${i + 1} (${c.status === 'ok' ? `conferida por ${c.verified_by}` : c.status === 'skipped' ? 'não enviada' : 'envio falhou'})`}
              v={c.status === 'ok' ? `${c.label} › ${c.path || '—'}` : `${c.label}${c.error ? ` · ${c.error}` : ''}`} />
          </div>
        ))}
      </dl>}

      {groupRun > 0 && <button className="text-sm text-primary hover:underline" onClick={() => onOpen(groupRun)}>← Esta é uma etapa de um job com várias etapas: ver a execução completa</button>}
      {job.kind === 'group' && (
        <div className="rounded-lg border border-border">
          <div className="border-b border-border px-3 py-2 font-medium">Etapas</div>
          {!steps || steps.length === 0 ? <p className="px-3 py-2 text-muted">{running ? 'As etapas aparecem aqui conforme rodam.' : 'Nenhuma etapa registrada.'}</p> : (
            <ul className="divide-y divide-border">
              {steps.map((x) => (
                <li key={x.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
                  <b className="min-w-0 truncate">{x.job_name.startsWith(r.job_name + ' - ') ? x.job_name.slice(r.job_name.length + 3) : x.job_name}</b>
                  <StatusBadge s={x.status} />
                  <span className="text-xs text-muted">{x.output_name ? `${fmtBytes(x.bytes_output)} · ${x.output_name}` : x.error || ''}</span>
                  <button className="ml-auto text-primary hover:underline" onClick={() => onOpen(x.id)}>Detalhes, log e restauração →</button>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
      {canAct && (copies.length > 0 || pendingCopies.length > 0) && !isDir && (
        <div className="space-y-2 rounded-lg border border-border bg-bg p-3">
          <div className="font-medium">Cópias em outros storages</div>
          {copies.map((c, i) => (
            <div key={c.copy_id} className="flex flex-wrap items-center gap-2 text-sm">
              <span className="min-w-0 flex-1 truncate" title={c.path || c.error}>{i + 1}. {c.label} · {c.status === 'ok' ? <span className="text-ok">conferida</span> : <span className="text-danger">{c.status === 'skipped' ? 'não enviada' : 'falhou'}</span>}</span>
              {c.status === 'ok' && !c.net && <a className="inline-flex items-center rounded-lg border border-border bg-surface px-3 py-1.5 text-sm font-medium hover:bg-bg" href={`/api/runs/${r.id}/download?copy=${c.copy_id}`}>⬇ Baixar desta cópia</a>}
              {c.status !== 'ok' && <Button variant="ghost" onClick={async () => await confirmar({ title: `Reenviar à cópia em ${c.label}?`, message: 'O arquivo deste backup que está no agente é enviado de novo a esta cópia e conferido lá.', confirmLabel: 'Reenviar', icon: 'enviar' }) && post(`/api/runs/${r.id}/reupload?copy=${c.copy_id}`, undefined, 'Pedido enviado ao agente; acompanhe o log abaixo.')}>☁ Reenviar à cópia</Button>}
            </div>
          ))}
          {pendingCopies.map((c) => (
            <div key={c.copy_id} className="flex flex-wrap items-center gap-2 text-sm">
              <span className="min-w-0 flex-1 truncate">{c.label} · <span className="text-muted">ainda não tem este backup (cópia criada depois)</span></span>
              <Button variant="ghost" onClick={async () => await confirmar({ title: `Enviar à cópia em ${c.label}?`, message: 'O arquivo deste backup que está no agente é enviado a esta cópia e conferido lá. Só funciona se o arquivo ainda estiver no agente.', confirmLabel: 'Enviar', icon: 'enviar' }) && post(`/api/runs/${r.id}/reupload?copy=${c.copy_id}`, undefined, 'Pedido enviado ao agente; acompanhe o log abaixo.')}>☁ Enviar a esta cópia</Button>
            </div>
          ))}
        </div>
      )}
      {restoreCount > 0 && <p className="text-sm">Restaurado <b>{restoreCount} {restoreCount === 1 ? 'vez' : 'vezes'}</b> · <button type="button" className="text-primary hover:underline" onClick={() => onRestores(r.id)}>ver</button></p>}
      {canAct && <RestorePanel run={r} job={job} onAction={(p, b) => post(p, b, 'Pedido enviado ao agente; acompanhe o log abaixo.')} />}
      {extractId > 0 && <RestoreWatch id={extractId} onDone={() => load()} />}

      <div>
        <div className="mb-1 font-medium">Log</div>
        <pre ref={box} onScroll={(e) => { const el = e.currentTarget; stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40 }} className="max-h-72 overflow-auto rounded-lg border border-border bg-bg p-3 text-xs leading-relaxed">
          {logs.length === 0 ? <span className="text-muted">{running ? 'Aguardando as primeiras linhas…' : 'Sem registros.'}</span> :
            logs.map((l) => <div key={l.seq} className={color(l.level)}><span className="text-muted">{new Date(l.at).toLocaleTimeString('pt-BR')} </span>{l.seq >= 10000 && <span className="text-muted">[ação] </span>}{l.text}</div>)}
        </pre>
      </div>
    </div>
  )
}

function RestorePanel({ run, job, onAction }: { run: Run; job: JobInfo; onAction: (path: string, body?: unknown, ok?: string) => Promise<void> }) {
  const [target, setTarget] = useState('')
  const [openPerms, setOpenPerms] = useState(true) // tudo o que for extraído sai com 777
  const [guide, setGuide] = useState(false)
  const inCloud = run.cloud_status === 'ok'
  const isDir = isDirBackup(run.output_name)
  const done = run.status === 'ok' || run.status === 'warning' || run.cloud_status === 'ok' || run.cloud_status === 'failed' || run.status === 'failed'
  if (!done) return null
  return (
    <div className="space-y-3 rounded-lg border border-border bg-bg p-3">
      <div className="font-medium">Restauração e ações</div>
      <div className="flex flex-wrap items-center gap-2">
        {inCloud && job.net_destination && !isDir && <Button variant="ghost" onClick={() => onAction(`/api/runs/${run.id}/fetch`, undefined)}>⬇ Trazer do storage para o agente</Button>}
        {(inCloud && !job.net_destination || (run.copies_ok ?? 0) > 0) && <a className="inline-flex items-center rounded-lg bg-primary px-3.5 py-2 text-sm font-medium text-primary-contrast hover:opacity-90" href={`/api/runs/${run.id}/download`}>⬇ Baixar da nuvem</a>}
        {run.cloud_status === 'failed' && job.has_cloud && !isDir && <Button variant="ghost" onClick={async () => await confirmar({ title: 'Reenviar ao storage?', message: 'O arquivo local deste backup é enviado de novo e conferido.', confirmLabel: 'Reenviar', icon: 'enviar' }) && onAction(`/api/runs/${run.id}/reupload`, undefined)}>☁ Reenviar ao storage</Button>}
        <input aria-label="Pasta de destino" className="w-56 rounded-lg border border-border bg-surface px-3 py-2 text-sm" placeholder="pasta de restauração (opcional)" value={target} onChange={(e) => setTarget(e.target.value)} />
        <Button variant="ghost" onClick={() => onAction(`/api/runs/${run.id}/extract`, { target, open_perms: openPerms }, undefined)}>{isDir ? '📂 Copiar a pasta para o agente' : '📂 Extrair no agente'}</Button>
        {<label className="flex items-center gap-1.5 text-xs" title="O que for extraído fica com leitura, gravação e execução para todos os usuários da máquina (sem precisar ser root para abrir)."><input type="checkbox" checked={openPerms} onChange={(e) => setOpenPerms(e.target.checked)} /> Liberar permissões (777)</label>}
        {job.kind === 'files' && <a className="inline-flex items-center rounded-lg border border-border bg-surface px-3.5 py-2 text-sm font-medium hover:bg-bg" href={`#/restaurar?job=${run.job_id}`}>🔎 Navegar e restaurar arquivos</a>}
        {job.kind === 'database' && <a className="inline-flex items-center rounded-lg border border-border bg-surface px-3.5 py-2 text-sm font-medium hover:bg-bg" href={`#/restaurar?job=${run.job_id}`}>🗄 Restaurar banco…</a>}
        {job.kind === 'mikrotik' && <a className="inline-flex items-center rounded-lg border border-border bg-surface px-3.5 py-2 text-sm font-medium hover:bg-bg" href={`#/restaurar?job=${run.job_id}`}>🛜 Baixar arquivos ou restaurar no roteador…</a>}
        <button className="text-primary hover:underline" onClick={() => setGuide(!guide)}>{guide ? 'Ocultar guia' : 'Como restaurar manualmente'}</button>
      </div>
      {isDir ? <p className="text-xs text-muted">Este backup é uma pasta com os arquivos abertos{run.cloud_path ? <> em <code>{run.cloud_path}</code></> : ''}: dá para abrir e copiar dela direto. “Copiar a pasta para o agente” traz tudo para <code>restores/&lt;pasta&gt;</code> dentro da pasta de backups do agente, conferindo cada arquivo pelo catálogo, sem sobrescrever nada. O andamento aparece logo abaixo e fica registrado na aba Restaurações.</p>
      : <p className="text-xs text-muted">“Extrair no agente” descompacta o arquivo local em <code>restores/&lt;pasta&gt;</code> dentro da pasta de backups do agente, sem sobrescrever nada.{run.backup_kind === 'incremental' && ' Por ser incremental, o agente aplica em ordem o full da semana e os incrementais até este (buscando no storage de rede o que não estiver no agente) e remove o que tinha sido apagado na origem.'} O andamento aparece logo abaixo e fica registrado na aba Restaurações. Se a cópia local já foi removida, baixe da nuvem (ou, num storage de rede, use “Trazer do storage”).</p>}
      {guide && <Guide run={run} job={job} />}
    </div>
  )
}

/** Carimbo no nome do backup: o novo (0.0.36: _AAAA-MM-DD_HHh-MMm-SSs) e o antigo (-AAAAMMDD-HHMMSS). */
const STAMP = /(_\d{4}-\d{2}-\d{2}_\d{2}h-\d{2}m-\d{2}s|-\d{8}-\d{6})([-_]inc|[-_]manual)?(\.tar\.gz)?$/

/** Prefixo gravado no nome (<agente>_<job>, ou só o job nos nomes antigos): é também a pasta dentro do .tar.gz. */
function prefixOf(name: string) { return name.replace(STAMP, '') }

/** Backup em pasta (arquivos abertos): o nome não tem extensão. */
function isDirBackup(name: string) { return !!name && !name.endsWith('.tar.gz') }

function Guide({ run, job }: { run: Run; job: JobInfo }) {
  const f = run.output_name
  const eng = job.engine
  const files = `# 1) Confira o arquivo (o SHA-256 está no detalhe desta execução)
sha256sum ${f}
# 2) Veja o que há dentro, sem extrair
tar -tzf ${f} | head
# 3) Extraia numa pasta SEGURA (não direto em /)
mkdir -p /restaurar && tar -xzf ${f} -C /restaurar
# 4) Copie de volta só o que precisar, por exemplo:
cp -a /restaurar/etc/exemplo.conf /etc/exemplo.conf`
  const dbs: Record<string, string> = {
    mysql: `mkdir -p /restaurar && tar -xzf ${f} -C /restaurar
# cada banco é um arquivo .sql (já inclui CREATE DATABASE)
mysql -u root -p < /restaurar/${prefixOf(f)}/NOME_DO_BANCO.sql
# em contêiner:  docker exec -i NOME_DO_CONTEINER mysql -u root -p < arquivo.sql`,
    postgres: `mkdir -p /restaurar && tar -xzf ${f} -C /restaurar
# formato custom: crie o banco e restaure
createdb -U postgres NOME_DO_BANCO
pg_restore -U postgres -d NOME_DO_BANCO --no-owner /restaurar/*/NOME_DO_BANCO.dump
# papéis/globais (opcional): psql -U postgres -f /restaurar/*/globals.sql`,
    mongodb: `mkdir -p /restaurar && tar -xzf ${f} -C /restaurar
mongorestore --archive=/restaurar/*/NOME_DO_BANCO.archive.gz --gzip --drop
# em contêiner:  docker exec -i NOME_DO_CONTEINER mongorestore --archive --gzip --drop < arquivo.archive.gz`,
  }
  dbs.mariadb = dbs.mysql
  // SQL Server (0.0.92): o .bak nativo; no Windows 10+ o tar já vem no sistema
  dbs.sqlserver = `# PowerShell: extraia numa pasta que o serviço do SQL Server consiga ler
mkdir C:\\restaurar; tar -xzf ${f} -C C:\\restaurar
# veja os arquivos de dados e de log dentro do backup (sqlcmd ou SQL Server Management Studio):
sqlcmd -S .\\SQLEXPRESS -E -Q "RESTORE FILELISTONLY FROM DISK = N'C:\\restaurar\\${prefixOf(f)}\\NOME_DO_BANCO.bak'"
# restaure com outro nome, movendo os arquivos (troque os nomes lógicos pelos da lista acima):
sqlcmd -S .\\SQLEXPRESS -E -Q "RESTORE DATABASE [NOME_NOVO] FROM DISK = N'C:\\restaurar\\${prefixOf(f)}\\NOME_DO_BANCO.bak' WITH MOVE N'NOME_LOGICO' TO N'C:\\Dados\\NOME_NOVO.mdf', MOVE N'NOME_LOGICO_log' TO N'C:\\Dados\\NOME_NOVO_log.ldf', RECOVERY"`
  const pre = prefixOf(f)
  const novo = f.includes('_inc.tar.gz') // nome novo: _AAAA-MM-DD_HHh-MMm-SSs_inc
  const incr = `# Backup INCREMENTAL: ele só tem o que mudou. Restaure a semana EM ORDEM:
# o full mais recente antes deste (nome sem "${novo ? '_inc' : '-inc'}") e cada incremental até este.
# 1) Liste os arquivos do job em ordem de data:
ls -1 ${pre}${novo ? '_' : '-'}*.tar.gz | sort
# 2) Extraia um por vez, do full até ${f}:
mkdir -p /restaurar
tar -xzf ${pre}${novo ? '_AAAA-MM-DD_HHh-MMm-SSs' : '-AAAAMMDD-HHMMSS'}.tar.gz -C /restaurar       # o full
tar -xzf ${pre}${novo ? '_AAAA-MM-DD_HHh-MMm-SSs_inc' : '-AAAAMMDD-HHMMSS-inc'}.tar.gz -C /restaurar   # cada incremental, em ordem
tar -xzf ${f} -C /restaurar
# 3) Depois de CADA incremental, apague em /restaurar os caminhos da lista "deleted"
#    de /restaurar/.coruja-manifest.json (o que foi apagado na origem).
# "Extrair no agente" faz tudo isso sozinho.`
  const mtk = `# 1) Confira e extraia (dentro há config.rsc, o export com dados sensíveis, o .backup e o info.txt)
sha256sum ${f}
mkdir -p /restaurar && tar -xzf ${f} -C /restaurar && cat /restaurar/*/info.txt
# 2) Envie o arquivo ao roteador (Winbox: Files, ou por SFTP/SCP):
scp /restaurar/*/config.rsc admin@ROTEADOR:/
# 3a) Export .rsc: é a configuração COMPLETA, para um roteador ZERADO (por cima de uma
#     configuração existente, o /import para no primeiro item repetido). Zere e aplique:
ssh admin@ROTEADOR "/system reset-configuration no-defaults=yes skip-backup=yes run-after-reset=config.rsc"
#     (se as interfaces ainda não existirem no boot, ponha ":delay 15s" na 1ª linha do .rsc)
#     num roteador já sem configuração:  /import file-name=config.rsc
# 3b) .backup: só no MESMO modelo; pede a senha do .backup definida no job (o roteador reinicia)
ssh admin@ROTEADOR "/system backup load name=NOME.backup password=SENHA-DO-BACKUP"`
  const where = run.cloud_path || f
  const pasta = `# Este backup é uma PASTA com os arquivos abertos (não há nada para descompactar).
# Cada pasta é completa, mesmo nos incrementais (o que não mudou é link físico para a anterior).
# 1) Veja o que há dentro (no storage ou na pasta de backups do agente):
ls -la "${where}/"
# 2) Copie de volta só o que precisar, preservando dono, permissões e datas:
cp -a "${where}/etc/exemplo.conf" /etc/exemplo.conf
# Em SMB e FTP, dono, permissões e links simbólicos não ficam no storage: estão no catálogo
# ${where}/.coruja-catalogo.json.gz, e a restauração pelo Coruja os recria.`
  const text = job.kind === 'database' ? (dbs[eng ?? ''] ?? files) : job.kind === 'mikrotik' ? mtk : isDirBackup(f) ? pasta : run.backup_kind === 'incremental' ? incr : files
  return (
    <div className="space-y-2">
      <CopyBox text={text} />
      {run.cloud_path && <p className="text-xs text-muted">Cópia no storage: <code>{run.cloud_path}</code>.</p>}
      <p className="text-xs text-muted">Teste a restauração num ambiente separado antes de aplicar em produção.</p>
    </div>
  )
}

/** Full ou incremental: só se sabe ao terminar (antes disso, ou sem backup gerado, fica um traço). */
function KindTag({ r }: { r: Run }) {
  // o tipo aparece também enquanto roda e numa falha ou cancelamento (0.0.77); pulada, perdida e na fila não têm tipo
  if (!['ok', 'warning', 'running', 'failed', 'canceled'].includes(r.status)) return <span className="text-muted">—</span>
  return r.backup_kind === 'incremental'
    ? <span className="inline-flex rounded-full border border-primary/40 bg-primary/10 px-2 py-0.5 text-xs font-medium text-primary">Incremental</span>
    : <span className="inline-flex rounded-full border border-border px-2 py-0.5 text-xs font-medium">Full</span>
}

/** Em que storage o backup ficou (foto do momento da execução) e se o envio foi conferido. */
function StorageCell({ r }: { r: Run }) {
  const st = r.steps_storage
  if (st && st.with_storage > 0) return <StepsStorageCell st={st} />
  if (r.cloud_status === 'none') return <span className="text-xs text-muted">{r.status === 'ok' || r.status === 'warning' ? 'só no agente' : '—'}</span>
  const name = r.dest_name || 'storage'
  return (
    <div className="max-w-[12rem] max-sm:max-w-none">
      <div className="truncate max-sm:whitespace-normal" title={name}>☁ {name}</div>
      {r.cloud_status === 'ok' ? <div className="text-xs text-muted">enviado e conferido</div> : <div className="text-xs text-danger">envio falhou</div>}
      {!!r.copies_total && (r.copies_ok === r.copies_total
        ? <div className="text-xs text-muted">+ {r.copies_total} cópia{r.copies_total > 1 ? 's' : ''} conferida{r.copies_total > 1 ? 's' : ''}</div>
        : <div className="text-xs text-accent">{r.copies_total - (r.copies_ok ?? 0)} de {r.copies_total} cópia{r.copies_total > 1 ? 's' : ''} sem o arquivo</div>)}
    </div>
  )
}

const plural = (n: number, s: string, p: string) => `${n} ${n === 1 ? s : p}`

/** Num job com várias etapas, o principal não envia nada: o storage é o das etapas (0.0.80). */
function stepsStorageText(st: StepsStorage) {
  const where = st.dests.length === 1 ? st.dests[0] : st.dests.length > 1 ? `${st.dests.length} storages` : 'storage'
  const local = st.steps - st.with_storage
  const status = st.failed > 0
    ? `envio falhou em ${st.failed} de ${plural(st.with_storage, 'etapa', 'etapas')}`
    : `${st.ok === st.with_storage && st.ok === st.steps ? 'todas as ' : ''}${plural(st.ok, 'etapa conferida', 'etapas conferidas')}${local > 0 ? ` · ${local} só no agente` : ''}`
  return { where, status }
}

function StepsStorageCell({ st }: { st: StepsStorage }) {
  const { where, status } = stepsStorageText(st)
  return (
    <div className="max-w-[12rem] max-sm:max-w-none">
      <div className="truncate max-sm:whitespace-normal" title={st.dests.join('\n') || where}>☁ {where}</div>
      <div className={`text-xs ${st.failed > 0 ? 'text-danger' : 'text-muted'}`}>{status}</div>
      {!!st.copies_total && (st.copies_ok === st.copies_total
        ? <div className="text-xs text-muted">+ {plural(st.copies_total, 'cópia conferida', 'cópias conferidas')}</div>
        : <div className="text-xs text-accent">{st.copies_total - st.copies_ok} de {plural(st.copies_total, 'cópia', 'cópias')} sem o arquivo</div>)}
    </div>
  )
}

function Item({ k, v, mono }: { k: string; v: string; mono?: boolean }) {
  return <div><dt className="text-xs text-muted">{k}</dt><dd className={mono ? 'break-all font-mono text-xs' : '[overflow-wrap:anywhere]'}>{v}</dd></div>
}
