// Restaurar: escolha o servidor e, nele, os arquivos ou um banco (dois seletores com busca, 0.0.64); depois um ponto na linha do tempo (cada backup), navegue nos arquivos como estavam naquele momento,
// veja as versões de um arquivo e restaure só o que marcar (numa pasta de restauração ou no local original).
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Agent, ContainerInfo, ENGINE_LABEL, ENGINE_PORT, Job, Run, RunLog, User, api, ApiError, fmtBytes } from '../api'
import { Badge, Button, Card, CopyBox, ErrorBox, Field, Input, Modal, Spinner } from '../ui'
import { confirmar } from '../Dialogs'
import { FolderList, FolderPicker } from '../Picker'
import { Combo, ComboOption } from '../Combo'
import { RestoreWatch } from '../RestoreWatch'
import { RunProgress, RunProgressData } from '../Progress'
import { MikrotikRestore } from './MikrotikRestore'

type Entry = { name: string; dir: boolean; link?: boolean; size: number; modified: number; here: boolean; files?: number }
type Listing = { dir: string; entries: Entry[]; files: number; incremental: boolean; chain: number }
type Version = { archive: string; size: number; modified: number; backups: number; latest: string }
/** O que ainda existe de cada backup (0.0.37): ok, apagado (missing) ou com a cadeia incompleta (broken). */
type RunPresence = { state: 'ok' | 'missing' | 'broken'; missing?: string[]; no_full?: boolean }
type Presence = { checked: boolean; where: string[]; errors: string[]; runs: Record<string, RunPresence>; problems: number }

const fmtWhen = (s: string | null) => (s ? new Date(s).toLocaleString('pt-BR', { day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit' }) : '—')
const fmtUnix = (n: number) => (n ? new Date(n * 1000).toLocaleString('pt-BR', { day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit' }) : '—')
const join = (dir: string, name: string) => (dir === '/' ? '/' + name : dir + '/' + name)
const dayKey = (s: string | null) => {
  const d = s ? new Date(s).toLocaleDateString('pt-BR', { weekday: 'long', day: '2-digit', month: 'long' }) : ''
  return d.charAt(0).toUpperCase() + d.slice(1)
}

function FolderIcon() {
  return <svg aria-hidden width="18" height="18" viewBox="0 0 24 24" fill="currentColor" className="shrink-0 text-accent"><path d="M3 6a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" /></svg>
}
function FileIcon() {
  return <svg aria-hidden width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" className="shrink-0 text-muted"><path d="M14 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9z" /><path d="M14 3v6h6" /></svg>
}

export default function Restore({ me, jobParam }: { me: User; jobParam: number }) {
  const [jobs, setJobs] = useState<Job[]>([])
  const [jobId, setJobId] = useState(jobParam)
  const [agentId, setAgentId] = useState(0)
  const [runs, setRuns] = useState<Run[] | null>(null)
  const [runId, setRunId] = useState(0)
  const [err, setErr] = useState('')
  const [presence, setPresence] = useState<Presence | null>(null)
  const [checking, setChecking] = useState(false)
  const [agents, setAgents] = useState<Agent[]>([])
  // quem lê e restaura o backup (0.0.65): o servidor do job ou, se ele morreu, outro escolhido pelo administrador
  const [via, setVia] = useState(0)
  const [pickVia, setPickVia] = useState(false)
  useEffect(() => { api<{ agents: Agent[] }>('GET', '/api/agents').then((r) => setAgents(r.agents)).catch(() => { /* sem a lista: só o servidor do job */ }) }, [])
  useEffect(() => {
    api<{ jobs: Job[] }>('GET', '/api/jobs').then((r) => {
      setJobs(r.jobs)
      // veio de um job (ex.: "Restaurar" na lista de Jobs): abre o servidor dele; um job com etapas abre o primeiro item
      const from = r.jobs.find((j) => j.id === jobParam)
      const saved = readServer()
      const first = from ?? r.jobs.find((j) => j.agent_id === saved && restorable(j) && j.kind !== 'mikrotik') ?? [...r.jobs].filter(restorable).sort(byServer)[0]
      if (first) { setAgentId(first.agent_id); setJobId(from && restorable(from) ? from.id : firstOf(r.jobs, first.agent_id)) }
    }).catch((x) => setErr((x as ApiError).message))
  }, [jobParam])
  // servidores com algo para restaurar, em ordem alfabética (0.0.63): escolhe-se o servidor e, nele, arquivos ou um banco
  const servers = useMemo(() => {
    const m = new Map<number, { id: number; name: string; online: boolean; files: Job[]; dbs: Job[]; mts: Job[] }>()
    for (const j of jobs) {
      if (j.kind === 'group') continue
      let sv = m.get(j.agent_id)
      if (!sv) { sv = { id: j.agent_id, name: j.agent_name, online: j.agent_online, files: [], dbs: [], mts: [] }; m.set(j.agent_id, sv) }
      if (j.kind === 'database') sv.dbs.push(j)
      else if (j.kind === 'mikrotik') sv.mts.push(j)
      else sv.files.push(j)
    }
    const order = (a: Job, b: Job) => label(a).localeCompare(label(b), 'pt-BR')
    return [...m.values()].map((v) => ({ ...v, files: v.files.sort(order), dbs: v.dbs.sort(order), mts: v.mts.sort(order) })).sort((a, b) => a.name.localeCompare(b.name, 'pt-BR'))
  }, [jobs])
  const server = servers.find((v) => v.id === agentId)
  // mais de um job com etapas no mesmo servidor: o nome do job aparece junto, para distinguir etapas de mesmo nome
  const parents = useMemo(() => new Map(jobs.filter((j) => j.kind === 'group').map((j) => [j.id, j])), [jobs])
  const manyParents = server ? new Set([...server.files, ...server.dbs, ...server.mts].map((j) => j.parent_id ?? 0)).size > 1 : false
  // o primeiro seletor tem servidores e, à parte, os roteadores MikroTik (0.0.67): um roteador não é um "servidor", e
  // ninguém o procuraria dentro do servidor que faz o backup dele. Roteador = id negativo (o do job)
  function pickServer(id: number) {
    if (id < 0) {
      const j = jobs.find((x) => x.id === -id)
      if (j) { setAgentId(j.agent_id); setJobId(j.id) }
      return
    }
    setAgentId(id); setJobId(firstOf(jobs, id)); try { localStorage.setItem(SERVER_KEY, String(id)) } catch { /* tudo bem */ }
  }
  const routerMode = jobs.find((j) => j.id === jobId)?.kind === 'mikrotik'
  // seletores com busca (0.0.64): servidores com falha no último backup primeiro; os itens agrupados em Arquivos e Bancos de dados
  const serverOptions = useMemo<ComboOption[]>(() => {
    const opts = servers.filter((v) => v.files.length + v.dbs.length > 0).map((v) => {
      const items = [...v.files, ...v.dbs]
      const failed = items.filter((j) => j.last_run?.status === 'failed').length
      const n = items.length
      const what = `${n} ${n === 1 ? 'item' : 'itens'} (${[v.files.length && 'arquivos', v.dbs.length && `${v.dbs.length} ${v.dbs.length === 1 ? 'banco' : 'bancos'}`].filter(Boolean).join(', ')})`
      return { id: v.id, label: v.name, dot: v.online ? 'ok' as const : 'off' as const, warn: failed > 0, hint: failed ? `${what} · ${failed} com falha no último backup` : what, failed }
    })
    const anyFailed = opts.some((o) => o.failed)
    const routers = servers.flatMap((v) => v.mts.map((j) => {
      const lr = j.last_run
      const last = !lr ? 'sem backups ainda' : lr.status === 'failed' ? 'último backup falhou' : `último: ${fmtWhen(lr.started_at ?? lr.created_at)}`
      return { id: -j.id, label: label(j), dot: v.online ? 'ok' as const : 'off' as const, warn: lr?.status === 'failed', group: `Roteadores MikroTik (${servers.reduce((n, x) => n + x.mts.length, 0)})`,
        hint: `${j.mikrotik?.host ? `${j.mikrotik.host} · ` : ''}backup feito por ${v.name} · ${last}`, search: `${j.name} ${j.mikrotik?.host ?? ''} mikrotik roteador` }
    })).sort((a, b) => a.label.localeCompare(b.label, 'pt-BR'))
    const srv = !anyFailed ? opts.map((o) => ({ ...o, group: routers.length ? 'Servidores' : undefined }))
      : [...opts.filter((o) => o.failed).map((o) => ({ ...o, group: 'Precisam de atenção' })), ...opts.filter((o) => !o.failed).map((o) => ({ ...o, group: 'Servidores' }))]
    return [...srv, ...routers]
  }, [servers])
  const itemOptions = useMemo<ComboOption[]>(() => {
    if (!server) return []
    const opt = (j: Job, group: string): ComboOption => {
      const lr = j.last_run
      const parent = j.parent_id ? parents.get(j.parent_id) : undefined
      const off = parent ? !parent.enabled : !j.enabled // etapa não tem agenda própria: vale a do job principal
      const what = j.kind === 'mikrotik' ? `roteador ${j.mikrotik?.host ?? ''}`.trim() : j.kind === 'database'
        ? [ENGINE_LABEL[j.db?.engine ?? ''] ?? 'Banco', j.db?.mode === 'docker' ? j.db.container : j.db?.host].filter(Boolean).join(' · ')
        : j.backup_mode === 'incremental' ? 'full + incrementais' : 'completo a cada execução'
      const last = !lr ? 'sem backups ainda' : lr.status === 'failed' ? `último backup falhou (${fmtWhen(lr.started_at ?? lr.created_at)})` : `último: ${fmtWhen(lr.started_at ?? lr.created_at)} · ${fmtBytes(lr.bytes_output)}`
      return { id: j.id, label: label(j), group, warn: lr?.status === 'failed', hint: `${manyParents && parent ? `${parent.name} · ` : ''}${what} · ${last}`, search: j.name, tag: off ? <Badge tone="off">desativado</Badge> : undefined }
    }
    if (routerMode) return []
    return [...server.files.map((j) => opt(j, 'Arquivos')), ...server.dbs.map((j) => opt(j, `Bancos de dados (${server.dbs.length})`))]
  }, [server, parents, manyParents, routerMode])
  // confere onde os backups ficam (pasta do agente, storage, nuvem) o que ainda existe: marca apagados e cadeias incompletas
  useEffect(() => {
    setPresence(null)
    if (!jobId) return
    let vivo = true
    setChecking(true)
    api<Presence>('GET', `/api/jobs/${jobId}/presence`).then((p) => { if (vivo) setPresence(p) }).catch(() => { /* sem conferência: nada marcado */ }).finally(() => { if (vivo) setChecking(false) })
    return () => { vivo = false }
  }, [jobId])
  useEffect(() => {
    setRuns(null); setRunId(0)
    if (!jobId) return
    api<{ runs: Run[] }>('GET', `/api/runs?job_id=${jobId}&limit=500`).then((r) => {
      const ok = r.runs.filter((x) => (x.status === 'ok' || x.status === 'warning') && x.output_name)
      setRuns(ok)
      if (ok[0]) setRunId(ok[0].id)
    }).catch((x) => setErr((x as ApiError).message))
  }, [jobId])
  const job = jobs.find((j) => j.id === jobId)
  useEffect(() => { setVia(0); setPickVia(false) }, [jobId])
  const reader = via || job?.agent_id || 0
  const others = useMemo(() => agents.filter((a) => a.online && !a.revoked_at && a.id !== job?.agent_id), [agents, job?.agent_id])
  const isAdmin = me.role === 'admin'
  const run = runs?.find((r) => r.id === runId) ?? null
  const pres = (id: number): RunPresence | undefined => (presence?.checked ? presence.runs[String(id)] : undefined)
  const byArchive = useMemo(() => new Map((runs ?? []).map((r) => [r.output_name, r])), [runs])
  const groups = useMemo(() => {
    const g: { day: string; runs: Run[] }[] = []
    for (const r of runs ?? []) {
      const d = dayKey(r.started_at)
      if (!g.length || g[g.length - 1].day !== d) g.push({ day: d, runs: [] })
      g[g.length - 1].runs.push(r)
    }
    return g
  }, [runs])
  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-2xl font-semibold">Restaurar</h1>
        <p className="mt-1 text-sm text-muted">Escolha o servidor e o que restaurar (os arquivos ou um dos bancos), ou um roteador MikroTik, e, depois, um backup na linha do tempo: navegue nos arquivos como estavam naquele momento e restaure ou baixe só o que precisar, restaure os bancos ou aplique a configuração no roteador.</p>
      </div>
      {servers.length > 0 && (
        <div className="grid gap-3 md:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
          <Combo label={serverOptions.some((o) => o.id < 0) ? 'Servidor ou roteador' : `Servidor (${servers.length})`} options={serverOptions} value={routerMode ? -jobId : agentId} onChange={pickServer} placeholder="Buscar servidor ou roteador…" empty="Nenhum servidor ou roteador com esse nome." />
          {server && !routerMode && <Combo label="O que restaurar" options={itemOptions} value={jobId} onChange={setJobId} placeholder="Buscar arquivos ou banco…" empty="Nada com esse nome neste servidor." />}
        </div>
      )}
      {job && (!job.agent_online || pickVia || via !== 0) && (
        <OtherServer job={job} agents={others} via={via} isAdmin={isAdmin} offline={!job.agent_online} onPick={(id) => setVia(id)} onClose={() => { setVia(0); setPickVia(false) }} />
      )}
      {job && job.agent_online && !pickVia && via === 0 && isAdmin && job.cloud_account_id && others.length > 0 && (
        <p className="-mt-2 text-xs text-muted">Servidor perdido ou quer restaurar noutro lugar? <button type="button" className="text-primary hover:underline" onClick={() => setPickVia(true)}>Ler e restaurar este backup por outro servidor…</button></p>
      )}
      <ErrorBox message={err} />
      {jobId !== 0 && runs && runs.length === 0 && <Card><p className="text-sm text-muted">Este job ainda não tem backups concluídos.</p></Card>}
      {runs && runs.length > 0 && job && (
        <div className="grid gap-4 lg:grid-cols-[18rem_1fr]">
          <Card className="min-w-0 p-0">
            <div className="border-b border-border px-4 py-3"><h2 className="font-semibold">Linha do tempo</h2><p className="text-xs text-muted">{runs.length} backup(s); o mais recente no topo</p>
              <p className="mt-1 text-xs text-muted" aria-live="polite">
                {checking ? <span className="inline-flex items-center gap-1.5"><Spinner /> conferindo os arquivos…</span>
                  : presence?.checked ? (presence.problems ? <span className="text-danger">{presence.problems} backup(s) não podem ser restaurados</span> : <>arquivos conferidos: {presence.where.join(', ')}</>)
                  : presence ? <span title={presence.errors.join('; ')}>arquivos não conferidos: {presence.errors[0]}</span> : null}
              </p></div>
            <ol className="scroll-fino max-h-[70vh] overflow-y-auto p-2" aria-label="Backups">
              {groups.map((g) => (
                <li key={g.day}>
                  <div className="px-2 pb-1 pt-2 text-xs font-medium text-muted">{g.day}</div>
                  <ul className="space-y-1">
                    {g.runs.map((r) => { const p = pres(r.id); return (
                      <li key={r.id}>
                        <button type="button" onClick={() => setRunId(r.id)} aria-current={r.id === runId}
                          className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-sm transition ${r.id === runId ? 'bg-primary text-primary-contrast' : 'hover:bg-bg'}`}>
                          <span className={`h-2.5 w-2.5 shrink-0 rounded-full ${r.backup_kind === 'incremental' ? 'border-2 border-current' : 'bg-current'}`} aria-hidden />
                          <span className={`min-w-0 flex-1 ${p?.state === 'missing' ? 'opacity-60' : ''}`}>
                            <span className={`block font-medium tabular-nums ${p?.state === 'missing' ? 'line-through' : ''}`}>{new Date(r.started_at ?? r.created_at).toLocaleTimeString('pt-BR', { hour: '2-digit', minute: '2-digit' })}</span>
                            <span className={`block truncate text-xs ${r.id === runId ? 'opacity-80' : 'text-muted'}`}>{r.backup_kind === 'incremental' ? 'incremental' : 'full'} · {fmtBytes(r.bytes_output)}{r.status === 'warning' ? ' · com avisos' : ''}</span>
                            {p && p.state !== 'ok' && <span className={`block text-xs font-medium ${r.id === runId ? '' : 'text-danger'}`}>{p.state === 'missing' ? '⚠ arquivo apagado' : '⚠ cadeia incompleta'}</span>}
                          </span>
                        </button>
                      </li>
                    ) })}
                  </ul>
                </li>
              ))}
            </ol>
          </Card>
          {run && (
            <div className="min-w-0 space-y-3">
              {(pres(run.id)?.state ?? 'ok') !== 'ok' && <Unrestorable p={pres(run.id)!} />}
              {job.kind === 'database' && <DbRestore key={`${run.id}-${reader}`} me={me} run={run} agents={agents} via={reader} />}
              {job.kind === 'mikrotik' && <MikrotikRestore key={`${run.id}-${reader}`} me={me} job={job} run={run} via={reader} />}
              {job.kind === 'files' && <Browser key={`${run.id}-${reader}`} me={me} job={job} run={run} byArchive={byArchive} onPick={(id) => setRunId(id)} agents={agents} via={reader} />}
            </div>
          )}
        </div>
      )}
    </div>
  )
}

const SERVER_KEY = 'coruja.restaurar.servidor'
function readServer() { try { return Number(localStorage.getItem(SERVER_KEY)) || 0 } catch { return 0 } }
const restorable = (j: Job) => j.kind === 'files' || j.kind === 'database' || j.kind === 'mikrotik'
const label = (j: Job) => j.step_label || j.name
const kindOrder = (j: Job) => (j.kind === 'database' ? 1 : j.kind === 'mikrotik' ? 2 : 0)
const byServer = (a: Job, b: Job) => a.agent_name.localeCompare(b.agent_name, 'pt-BR') || kindOrder(a) - kindOrder(b) || label(a).localeCompare(label(b), 'pt-BR')
/** O primeiro item do servidor: os arquivos, senão o primeiro banco. */
function firstOf(jobs: Job[], agentId: number): number {
  const mine = [...jobs].filter((j) => j.agent_id === agentId && restorable(j)).sort(byServer)
  return (mine.find((j) => j.kind !== 'mikrotik') ?? mine[0])?.id ?? 0
}

/** ?agent= nas chamadas quando quem lê/restaura não é o servidor do job (0.0.65). */
const viaQ = (run: Run, agent: number, sep = '?') => (agent && agent !== run.agent_id ? `${sep}agent=${agent}` : '')

/** Restauração em outro servidor (0.0.65): o servidor do job está desconectado (ou o administrador quer outro lugar). */
function OtherServer({ job, agents, via, isAdmin, offline, onPick, onClose }: { job: Job; agents: Agent[]; via: number; isAdmin: boolean; offline: boolean; onPick: (id: number) => void; onClose: () => void }) {
  const opts: ComboOption[] = agents.map((a) => {
    const old = !!a.agent_version && !atLeast(a.agent_version, [0, 0, 65])
    return { id: a.id, label: a.name, dot: 'ok' as const, warn: old, hint: old ? `versão ${a.agent_version}: atualize para a 0.0.65 para restaurar backups de outro servidor` : `${a.hostname || a.ip} · ${a.docker_available ? 'com Docker' : 'sem Docker'} · versão ${a.agent_version}` }
  })
  const tone = offline && !via ? 'border-accent/50 bg-accent/10' : 'border-border bg-surface'
  return (
    <div className={`space-y-3 rounded-xl border p-4 text-sm ${tone}`} role="region" aria-label="Restaurar por outro servidor">
      <div className="flex items-start justify-between gap-3">
        <p>
          {offline ? <><b>O servidor {job.agent_name} está desconectado.</b> </> : <><b>Restaurar por outro servidor.</b> </>}
          {!job.cloud_account_id
            ? <>Os backups deste job ficam só no disco do próprio servidor (o job não grava num storage): sem ele, não há de onde lê-los.</>
            : isAdmin
              ? <>Os backups dele estão no storage: escolha outro servidor para lê-los de lá e restaurar arquivos ou bancos nele.</>
              : <>Um administrador pode restaurar os backups dele por outro servidor.</>}
        </p>
        {!offline && <button type="button" className="shrink-0 text-xs text-muted hover:text-text" onClick={onClose}>✕ voltar para {job.agent_name}</button>}
      </div>
      {isAdmin && !!job.cloud_account_id && (agents.length === 0
        ? <p className="text-muted">Nenhum outro servidor conectado agora.</p>
        : <div className="max-w-xl"><Combo label="Ler e restaurar por" options={opts} value={via} onChange={onPick} placeholder="Buscar servidor…" /></div>)}
      {via !== 0 && <p className="text-xs text-muted">O servidor escolhido busca cada backup no storage e confere o SHA-256. Na primeira vez, para listar os arquivos de um backup ele precisa ler o arquivo inteiro (num backup grande, alguns minutos); depois, fica guardado nele. Um storage de rede precisa aceitar a conexão desse servidor (ex.: a exportação NFS liberada para o IP dele).</p>}
    </div>
  )
}

function atLeast(v: string, min: [number, number, number]) {
  const p = v.split(/[.-]/).map((x) => Number(x) || 0)
  for (let i = 0; i < 3; i++) { if ((p[i] ?? 0) !== min[i]) return (p[i] ?? 0) > min[i] }
  return true
}

/** Aviso do backup que não pode ser restaurado: o arquivo dele sumiu, ou falta uma peça da cadeia antes dele. */
function Unrestorable({ p }: { p: RunPresence }) {
  return (
    <div role="alert" className="rounded-lg border border-danger/40 bg-danger/10 px-3 py-2 text-sm">
      {p.state === 'missing'
        ? <><b>O arquivo deste backup não existe mais</b> (a retenção ou alguém o apagou). Escolha outro ponto na linha do tempo.</>
        : <><b>Cadeia incompleta:</b> este incremental só tem o que mudou e depende {p.no_full ? 'de um backup full que nem está mais no histórico' : <>de {p.missing!.length > 1 ? 'arquivos' : 'um arquivo'} que não {p.missing!.length > 1 ? 'existem' : 'existe'} mais: <span className="break-all font-mono text-xs">{p.missing!.join(', ')}</span></>}. A restauração não teria de onde partir: escolha um backup a partir do full seguinte.</>}
    </div>
  )
}

/** Andamento da leitura do backup para montar a lista de arquivos (0.0.69). state "" = nada pedido recentemente. */
type IndexState = { state: '' | 'starting' | 'running' | 'ok' | 'failed' | 'canceled'; phase?: string; progress_pct?: number; progress?: RunProgressData; message?: string; started_at?: string }

function Browser({ me, job, run, byArchive, onPick, agents, via }: { me: User; job: Job; run: Run; byArchive: Map<string, Run>; onPick: (id: number) => void; agents: Agent[]; via: number }) {
  const viaName = via !== run.agent_id ? agents.find((a) => a.id === via)?.name ?? '' : ''
  const [dir, setDir] = useState('/')
  const [list, setList] = useState<Listing | null>(null)
  const [err, setErr] = useState('')
  const [noIndex, setNoIndex] = useState(false)
  const [indexing, setIndexing] = useState(false)
  const [ix, setIx] = useState<IndexState | null>(null)
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [kinds] = useState(() => new Map<string, boolean>()) // caminho → é pasta
  const [versions, setVersions] = useState<string | null>(null)
  const [restoreReq, setRestoreReq] = useState<{ run: Run; paths: string[] } | null>(null)
  const [dlBusy, setDlBusy] = useState(false)
  const load = useCallback((d: string) => {
    setErr('')
    api<Listing>('GET', `/api/runs/${run.id}/browse?dir=${encodeURIComponent(d)}${viaQ(run, via, '&')}`).then((r) => { setList(r); setNoIndex(false); setIndexing(false) }).catch((x) => {
      const m = (x as ApiError).message
      if (m.includes('sem catálogo')) setNoIndex(true); else setErr(m)
      setList(null)
    })
  }, [run, via])
  useEffect(() => { load(dir) }, [dir, load])
  useEffect(() => { setIx(null); setIndexing(false) }, [run, via])
  // sem a lista: a leitura pode já estar em andamento (pedida antes de recarregar a página, ou por outra pessoa)
  useEffect(() => {
    if (!noIndex || indexing) return
    api<IndexState>('GET', `/api/runs/${run.id}/index${viaQ(run, via)}`).then((st) => {
      if (st.state === 'starting' || st.state === 'running') { setIx(st); setIndexing(true) } else if (st.state === 'failed') setIx(st)
    }).catch(() => { /* servidor antigo: fica o botão */ })
  }, [noIndex, indexing, run, via])
  // enquanto a lista é montada: o andamento a cada 2 s; terminou, carrega a pasta; falhou, mostra o motivo
  useEffect(() => {
    if (!indexing) return
    const tick = () => api<IndexState>('GET', `/api/runs/${run.id}/index${viaQ(run, via)}`).then((st) => {
      setIx(st)
      if (st.state === 'failed' || st.state === 'canceled') setIndexing(false)
      else if (st.state === 'ok' || st.state === '') load(dir)
    }).catch(() => load(dir))
    tick()
    const t = setInterval(tick, 2000)
    return () => clearInterval(t)
  }, [indexing, dir, load, run, via])
  function startIndex() {
    setErr(''); setIx({ state: 'starting', phase: 'cataloging' })
    api('POST', `/api/runs/${run.id}/index${viaQ(run, via)}`).then(() => setIndexing(true)).catch((x) => { setIx(null); setErr((x as ApiError).message) })
  }
  const crumbs = dir === '/' ? [] : dir.split('/').slice(1)
  const covered = (p: string) => [...picked].some((x) => p === x || p.startsWith(x + '/'))
  async function download(r: Run, paths: string[], zip: boolean) {
    setErr(''); setDlBusy(true)
    try {
      const d = await api<{ url: string; name: string }>('POST', `/api/runs/${r.id}/download${viaQ(r, via)}`, { paths, zip })
      const a = document.createElement('a')
      a.href = d.url; a.download = d.name; document.body.appendChild(a); a.click(); a.remove()
    } catch (x) { setErr((x as ApiError).message) } finally { setDlBusy(false) }
  }
  const onlyFile = picked.size === 1 && kinds.get([...picked][0]) === false
  function toggle(p: string) {
    const n = new Set([...picked].filter((x) => !x.startsWith(p + '/')))
    if (picked.has(p)) n.delete(p); else n.add(p)
    setPicked(n)
  }
  const allHere = list?.entries.every((e) => covered(join(dir, e.name))) ?? false
  return (
    <Card className="min-w-0 p-0">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border px-4 py-3">
        <div className="min-w-0">
          <h2 className="font-semibold">{fmtWhen(run.started_at)} <span className="ml-1 align-middle"><Badge tone={run.backup_kind === 'incremental' ? 'warn' : 'ok'}>{run.backup_kind === 'incremental' ? 'Incremental' : 'Full'}</Badge></span></h2>
          <p className="truncate text-xs text-muted">{run.output_name}{list ? ` · ${list.files.toLocaleString('pt-BR')} arquivo(s) nesta pasta e subpastas` : ''}</p>
          {viaName && <p className="text-xs text-accent">lido do storage pelo servidor {viaName}</p>}
        </div>
      </div>
      <nav aria-label="Pasta atual" className="flex flex-wrap items-center gap-1 px-4 pt-3 text-sm">
        <button type="button" className="rounded px-1.5 py-0.5 font-medium text-primary hover:bg-bg" onClick={() => setDir('/')}>Origens</button>
        {crumbs.map((c, i) => (
          <span key={i} className="flex items-center gap-1"><span className="text-muted">/</span>
            <button type="button" className="rounded px-1.5 py-0.5 text-primary hover:bg-bg" onClick={() => setDir('/' + crumbs.slice(0, i + 1).join('/'))}>{c}</button></span>
        ))}
      </nav>
      <div className="p-4 pt-2">
        <ErrorBox message={err} />
        {noIndex && (
          <div className="rounded-xl border border-border bg-bg p-4 text-sm">
            {viaName
              ? <><b>{viaName} ainda não tem a lista de arquivos deste backup.</b> Ele monta a lista lendo o arquivo inteiro do storage (num backup grande, alguns minutos; o andamento aparece aqui). Depois, fica guardada nele.</>
              : <><b>Este backup ainda não tem índice no agente.</b> Ele é de antes da 0.0.23 (ou o agente foi reinstalado). O agente pode montar o índice lendo o próprio arquivo{job.cloud_account_id ? ' (trazendo-o do storage de rede, se preciso)' : ''}.</>}
            {run.backup_kind === 'incremental' && ' Num incremental, a lista completa é montada lendo o backup full e cada incremental até este.'}
            <div className="mt-3">
              {indexing && ix ? (
                <div className="max-w-xl">
                  <RunProgress run={{ status: 'running', phase: ix.phase || 'cataloging', progress_pct: ix.progress_pct ?? 0, progress: ix.progress }} />
                  {ix.state === 'starting' && <p className="mt-1 text-xs text-muted">pedido enviado a {viaName || 'o agente'}; o andamento aparece em instantes</p>}
                </div>
              ) : indexing ? <span className="inline-flex items-center gap-2 text-muted"><Spinner /> Montando o índice…</span>
              : <>
                {ix?.state === 'failed' && <div role="alert" className="mb-3 rounded-lg border border-danger/40 bg-danger/10 px-3 py-2"><b className="text-danger">A leitura do backup falhou.</b> {ix.message}</div>}
                {ix?.state === 'canceled' && <p className="mb-3 text-muted">A leitura do backup foi cancelada.</p>}
                <Button onClick={startIndex}>{ix?.state === 'failed' || ix?.state === 'canceled' ? 'Tentar de novo' : viaName ? `Ler o backup em ${viaName}` : 'Gerar índice'}</Button>
              </>}
            </div>
          </div>
        )}
        {list && (
          <div className="overflow-x-auto">
            <table className="tabela-cards w-full text-sm">
              <thead className="border-b border-border text-left text-xs text-muted">
                <tr>
                  <th className="w-8 py-2"><input type="checkbox" aria-label="Marcar tudo nesta pasta" checked={allHere && list.entries.length > 0} onChange={() => {
                    const n = new Set(picked)
                    for (const e of list.entries) { const p = join(dir, e.name); kinds.set(p, e.dir); if (allHere) n.delete(p); else if (!covered(p)) n.add(p) }
                    setPicked(n)
                  }} /></th>
                  <th className="py-2">Nome</th><th className="py-2 text-right">Tamanho</th><th className="px-3 py-2">Modificado</th><th className="py-2" />
                </tr>
              </thead>
              <tbody>
                {dir !== '/' && <tr className="border-b border-border"><td /><td colSpan={4} className="py-2"><button type="button" className="text-primary hover:underline" onClick={() => setDir(dir.split('/').slice(0, -1).join('/') || '/')}>↑ pasta acima</button></td></tr>}
                {list.entries.length === 0 && <tr><td colSpan={5} className="py-6 text-center text-muted">Pasta vazia neste backup.</td></tr>}
                {list.entries.map((e) => {
                  const p = join(dir, e.name)
                  const inherited = covered(p) && !picked.has(p)
                  return (
                    <tr key={e.name} className="border-b border-border last:border-0 hover:bg-bg">
                      <td data-card="check" className="py-1.5"><input type="checkbox" aria-label={`Marcar ${e.name}`} checked={covered(p)} disabled={inherited} onChange={() => { kinds.set(p, e.dir); toggle(p) }} /></td>
                      <td className="py-1.5">
                        {e.dir
                          ? <button type="button" className="flex items-center gap-2 text-left hover:underline" onClick={() => setDir(p)}><FolderIcon /><span className="font-medium">{e.name}</span></button>
                          : <span className="flex items-center gap-2"><FileIcon /><span>{e.name}{e.link && <span className="ml-1 text-xs text-muted">(atalho)</span>}</span></span>}
                        {list.incremental && e.here && <span className="ml-7 text-[11px] text-accent">{e.dir ? 'tem mudanças neste backup' : 'mudou neste backup'}</span>}
                      </td>
                      <td className="py-1.5 text-right tabular-nums text-muted">{e.dir ? (e.files ? <span title={`${e.files.toLocaleString('pt-BR')} arquivo(s)`}>{e.size ? fmtBytes(e.size) : '0 B'}<span className="block text-[11px]">{e.files.toLocaleString('pt-BR')} arq.</span></span> : '') : fmtBytes(e.size)}</td>
                      <td className="px-3 py-1.5 tabular-nums text-muted">{e.dir ? '' : fmtUnix(e.modified)}</td>
                      <td className="py-1.5 text-right">{!e.dir && !e.link && <button type="button" className="text-xs text-primary hover:underline" onClick={() => setVersions(p)}>versões</button>}</td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
      </div>
      {picked.size > 0 && (
        <div className="sticky bottom-0 flex flex-wrap items-center justify-between gap-3 border-t border-border bg-surface/95 px-4 py-3 backdrop-blur">
          <div className="min-w-0 text-sm"><b>{picked.size}</b> item(ns) marcado(s): <span className="text-muted">{[...picked].slice(0, 3).join(', ')}{picked.size > 3 ? '…' : ''}</span></div>
          <div className="flex flex-wrap gap-2">
            <Button variant="ghost" onClick={() => setPicked(new Set())}>Limpar</Button>
            <Button variant="ghost" disabled={dlBusy} onClick={() => download(run, [...picked], !onlyFile)}>{dlBusy ? 'Preparando…' : onlyFile ? '⬇ Baixar arquivo' : '⬇ Baixar .zip'}</Button>
            <Button onClick={() => setRestoreReq({ run, paths: [...picked] })}>Restaurar…</Button>
          </div>
        </div>
      )}
      {versions && <Modal title="Versões do arquivo" onClose={() => setVersions(null)}><Versions job={job} path={versions} byArchive={byArchive} dlBusy={dlBusy} via={via}
        onOpen={(runId) => { setVersions(null); onPick(runId) }}
        onRestore={(r) => { const p = versions; setVersions(null); setRestoreReq({ run: r, paths: [p] }) }}
        onDownload={(r) => download(r, [versions], false)} /></Modal>}
      {restoreReq && <Modal title={restoreReq.run.id === run.id ? 'Restaurar os itens marcados' : 'Restaurar esta versão'} onClose={() => setRestoreReq(null)}>
        <RestoreForm me={me} run={restoreReq.run} paths={restoreReq.paths} agents={agents} via={via} onDone={() => { if (restoreReq.run.id === run.id) setPicked(new Set()) }} /></Modal>}
    </Card>
  )
}

function Versions({ job, path, byArchive, onOpen, onRestore, onDownload, dlBusy, via }: {
  job: Job; path: string; byArchive: Map<string, Run>; dlBusy: boolean; via: number
  onOpen: (runId: number) => void; onRestore: (r: Run) => void; onDownload: (r: Run) => void
}) {
  const [vs, setVs] = useState<Version[] | null>(null)
  const [err, setErr] = useState('')
  useEffect(() => { api<{ versions: Version[] }>('GET', `/api/jobs/${job.id}/versions?path=${encodeURIComponent(path)}${via && via !== job.agent_id ? `&agent=${via}` : ''}`).then((r) => setVs(r.versions)).catch((x) => setErr((x as ApiError).message)) }, [job.id, job.agent_id, path, via])
  return (
    <div className="space-y-3 text-sm">
      <p className="break-all font-mono text-xs text-muted">{path}</p>
      <ErrorBox message={err} />
      {!vs && !err && <span className="inline-flex items-center gap-2 text-muted"><Spinner /> Procurando nos backups…</span>}
      {vs && vs.length === 0 && <p className="text-muted">Nenhuma versão encontrada nos backups com índice neste agente.</p>}
      {vs && vs.length > 0 && (
        <ol className="space-y-2">
          {vs.map((v, i) => {
            const r = byArchive.get(v.latest)
            return (
              <li key={v.archive + i} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border p-3">
                <div>
                  <div className="font-medium">{i === 0 ? 'Versão mais recente' : `Versão de ${fmtUnix(v.modified)}`}</div>
                  <div className="text-xs text-muted">modificado em {fmtUnix(v.modified)} · {fmtBytes(v.size)} · presente em {v.backups} backup(s)</div>
                </div>
                {r ? (
                  <div className="flex flex-wrap gap-2">
                    <Button onClick={() => onRestore(r)}>Restaurar esta versão</Button>
                    <Button variant="ghost" disabled={dlBusy} onClick={() => onDownload(r)}>{dlBusy ? 'Preparando…' : '⬇ Baixar'}</Button>
                    <button type="button" className="text-xs text-primary hover:underline" onClick={() => onOpen(r.id)}>abrir o backup</button>
                  </div>
                ) : <span className="text-xs text-muted">backup fora do histórico</span>}
              </li>
            )
          })}
        </ol>
      )}
      <p className="text-xs text-muted">“Restaurar esta versão” restaura só este arquivo, na versão escolhida; “Baixar” entrega o arquivo ao navegador.</p>
    </div>
  )
}

function RestoreForm({ me, run, paths: initial, onDone, agents, via }: { me: User; run: Run; paths: string[]; onDone: () => void; agents: Agent[]; via: number }) {
  const [paths] = useState(initial) // a lista do momento em que a janela abriu (a seleção é limpa ao concluir)
  // em qual servidor restaurar (0.0.65): o do backup ou outro conectado (só administradores)
  const [to, setTo] = useState(via || run.agent_id)
  const other = to !== run.agent_id
  const toName = agents.find((a) => a.id === to)?.name ?? run.agent_name
  // Windows (0.0.91): o local original só existe entre máquinas do mesmo sistema; e as permissões são outras
  const osOf = (id: number) => agents.find((a) => a.id === id)?.os ?? ''
  const toWin = osOf(to) === 'windows'
  const crossOS = other && (osOf(run.agent_id) === 'windows') !== toWin && osOf(run.agent_id) !== '' && osOf(to) !== ''
  const servers = useServerOptions(agents, run, me.role === 'admin')
  const stamp = new Date().toISOString().slice(0, 16).replace(/[-:T]/g, '')
  const [mode, setMode] = useState<'restores' | 'dest' | 'original'>('restores')
  const original = mode === 'original'
  // permissões 777: marcadas por padrão nas pastas; no local original, desmarcadas (e com aviso se marcadas)
  const [openPerms, setOpenPerms] = useState(true)
  function pick(m: 'restores' | 'dest' | 'original') { setMode(m); setOpenPerms(m !== 'original') }
  const [target, setTarget] = useState(`restaurar-${stamp}`)
  const [dest, setDest] = useState('') // pasta do servidor escolhida na navegação (absoluta)
  const [picking, setPicking] = useState(false)
  // pasta-mãe comum dos itens: é a partir dela que eles entram na pasta escolhida
  const common = useMemo(() => {
    let c: string[] | null = null
    for (const p of paths) {
      const parent = p.split('/').filter(Boolean).slice(0, -1)
      if (c === null) c = parent
      else { let n = 0; while (n < c.length && n < parent.length && c[n] === parent[n]) n++; c = c.slice(0, n) }
    }
    return '/' + (c ?? []).join('/')
  }, [paths])
  const example = paths[0] ? (dest || '<pasta>') + '/' + paths[0].slice(common === '/' ? 1 : common.length + 1) : ''
  async function loadDisk(p: string): Promise<FolderList> {
    const r = await api<{ entries: { name: string }[]; free?: number; total?: number; used?: number; blocked?: string; mount?: string; fs?: string; disks?: FolderList['disks'] }>(
      'GET', `/api/agents/${to}/browse?area=disk&path=${encodeURIComponent('/' + p)}`)
    return { folders: r.entries.map((e) => e.name), free: r.free, total: r.total, used: r.used, mount: r.mount, fs: r.fs, blocked: r.blocked?.replace('o backup não é gravado', 'nada é restaurado').replace('gravar backups', 'gravar'), disks: r.disks }
  }
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [rid, setRid] = useState(0) // a restauração registrada (0.0.65)
  const [done, setDone] = useState('')
  async function go() {
    if (original && !(await confirmar({ title: other ? `Restaurar nos mesmos caminhos em ${toName}?` : 'Sobrescrever no local original?', message: `Os ${paths.length} item(ns) marcados vão para os mesmos caminhos ${other ? `no servidor ${toName}` : 'no agente'}, SUBSTITUINDO os arquivos que estiverem lá agora.${openPerms ? (toWin ? ' Os Usuários autenticados da máquina ganham controle total deles.' : ' Eles ficam com permissão 777 (qualquer usuário lê e altera).') : ''} Não há como desfazer.`, confirmLabel: 'Restaurar e sobrescrever', danger: true }))) return
    if (mode === 'dest' && !(await confirmar({ title: `Restaurar em ${dest}${other ? ` (${toName})` : ''}?`, message: `Os ${paths.length} item(ns) marcados vão para ${dest} (ex.: ${example}). Se já houver arquivos com o mesmo nome lá, eles são SUBSTITUÍDOS; o resto da pasta não é tocado.`, confirmLabel: 'Restaurar nesta pasta', danger: true }))) return
    setErr(''); setBusy(true)
    try {
      const r = await api<{ restore_id: number }>('POST', `/api/runs/${run.id}/restore${viaQ(run, to)}`, { paths, original, target: mode === 'restores' ? target : '', dest: mode === 'dest' ? dest : '', open_perms: openPerms })
      setRid(r.restore_id)
    } catch (x) { setErr((x as ApiError).message); setBusy(false) }
  }
  const finished = useCallback((st: string) => { setDone(st); setBusy(false); if (st === 'ok') onDone() }, [onDone])
  return (
    <div className="space-y-4 text-sm">
      <p>{paths.length} item(ns) do backup <b>{run.backup_kind === 'incremental' ? 'incremental' : 'full'}</b> de <b>{run.started_at ? new Date(run.started_at).toLocaleString('pt-BR') : '—'}</b> <span className="text-muted">({run.output_name})</span>. Pastas marcadas incluem tudo o que há dentro delas.</p>
      {servers.length > 1 && (
        <div className={busy || done !== '' ? 'pointer-events-none opacity-60' : ''}>
          <Combo label="Restaurar em qual servidor" options={servers} value={to} onChange={(id) => { setTo(id); setDest('') }} placeholder="Buscar servidor…" />
          {other && <p className="mt-1 text-xs text-muted">O backup é de <b>{run.agent_name}</b>; {toName} busca o arquivo no storage, confere o SHA-256 e restaura nele.</p>}
        </div>
      )}
      <fieldset className="space-y-2" disabled={busy || done !== ''}>
        <label className={`flex items-start gap-2.5 rounded-lg border p-3 ${mode === 'restores' ? 'border-primary' : 'border-border'}`}>
          <input type="radio" name="destino" className="mt-1" checked={mode === 'restores'} onChange={() => pick('restores')} />
          <span className="flex-1"><b className="block">Numa pasta de restauração (seguro)</b><span className="text-xs text-muted">Nada no servidor é alterado: os arquivos vão para <code>restores/&lt;nome&gt;</code> na pasta de backups do agente{other ? ` de ${toName}` : ''}, com os caminhos completos.</span>
            {mode === 'restores' && <Input className="mt-2 font-mono" value={target} onChange={(e) => setTarget(e.target.value)} aria-label="Nome da pasta de restauração" />}</span>
        </label>
        <label className={`flex items-start gap-2.5 rounded-lg border p-3 ${mode === 'dest' ? 'border-accent' : 'border-border'} ${me.role !== 'admin' ? 'opacity-60' : ''}`}>
          <input type="radio" name="destino" className="mt-1" checked={mode === 'dest'} disabled={me.role !== 'admin'} onChange={() => { pick('dest'); if (!dest) setPicking(true) }} />
          <span className="min-w-0 flex-1"><b className="block">Numa pasta do servidor (escolher)</b><span className="text-xs text-muted">{me.role === 'admin' ? 'Navegue nas pastas do servidor e escolha onde os itens entram. Arquivos com o mesmo nome lá são substituídos. ' + (toWin ? '' : 'Precisa do volume /:/host-rw no agente.') : 'Só administradores podem gravar em pastas do servidor.'}</span>
            {mode === 'dest' && <>
              <button type="button" aria-label="Pasta do servidor: escolher" onClick={() => setPicking(true)}
                className="mt-2 flex w-full min-w-0 items-center gap-2 rounded-lg border border-border bg-surface px-3 py-2 text-left hover:bg-bg">
                <FolderIcon /><span className={`truncate font-mono ${dest ? '' : 'text-muted'}`}>{dest || 'Escolha uma pasta…'}</span>
                <span className="ml-auto shrink-0 text-xs text-primary">{dest ? 'Trocar…' : 'Escolher…'}</span>
              </button>
              {dest && example && <span className="mt-1 block truncate text-xs text-muted" title={example}>Ex.: <code>{paths[0]}</code> → <code>{example}</code></span>}
            </>}
          </span>
        </label>
        <label className={`flex items-start gap-2.5 rounded-lg border p-3 ${original ? 'border-danger' : 'border-border'} ${me.role !== 'admin' ? 'opacity-60' : ''}`}>
          <input type="radio" name="destino" className="mt-1" checked={original} disabled={me.role !== 'admin' || crossOS} onChange={() => pick('original')} />
          <span><b className="block">{other ? 'Nos mesmos caminhos do original (sobrescreve)' : 'No local original (sobrescreve)'}</b><span className="text-xs text-muted">{me.role !== 'admin' ? 'Só administradores podem sobrescrever arquivos do servidor.' : crossOS ? `O backup é de outro sistema (${osOf(run.agent_id) === 'windows' ? 'Windows' : 'Linux'}) e ${toName} é ${toWin ? 'Windows' : 'Linux'}: restaure numa pasta escolhida.` : other ? `Os itens vão para os mesmos caminhos em ${toName} (ex.: /srv/app → /srv/app), substituindo o que houver lá: para reconstruir o servidor que se perdeu. ${toWin ? '' : 'Precisa do volume /:/host-rw no agente.'}` : 'Os arquivos voltam para onde estavam, substituindo os atuais. ' + (toWin ? '' : 'Precisa do volume /:/host-rw no agente.')}</span></span>
        </label>
        <label className="flex items-start gap-2.5 px-1 pt-1">
          <input type="checkbox" className="mt-1" checked={openPerms} onChange={(e) => setOpenPerms(e.target.checked)} />
          <span><b className="block">{toWin ? 'Liberar permissões' : 'Liberar permissões (777)'}</b><span className="text-xs text-muted">{toWin ? 'Os Usuários autenticados da máquina ganham controle total do que for restaurado: dá para abrir, copiar e alterar sem ser administrador. Desmarcado, os arquivos herdam as permissões da pasta onde forem gravados.' : 'O que for restaurado fica com leitura, gravação e execução para todos os usuários da máquina: dá para abrir, copiar e alterar sem ser root. Desmarcado, cada arquivo volta com o dono e as permissões do backup.'}</span>
            {original && openPerms && !toWin && <span className="mt-1 block text-xs text-danger">Atenção: no local original, 777 vale para os itens escolhidos e o que há dentro deles. Em pastas do sistema isso pode quebrar serviços (o sudo recusa /etc/sudoers com 777, o SSH recusa chaves em ~/.ssh) e expor senhas (/etc/shadow).</span>}</span>
        </label>
      </fieldset>
      <ErrorBox message={err} />
      {rid > 0 && <RestoreWatch id={rid} onDone={finished} />}
      {rid === 0 && <Button variant={original ? 'danger' : 'primary'} onClick={go} disabled={busy || (mode === 'restores' && !target.trim()) || (mode === 'dest' && !dest)}>{busy ? 'Restaurando…' : original ? 'Restaurar e sobrescrever' : mode === 'dest' ? 'Restaurar nesta pasta' : 'Restaurar na pasta'}</Button>}
      {picking && <FolderPicker title={`Restaurar em qual pasta de ${toName}?`} intro="Navegue até a pasta que vai receber os itens (ou crie uma nova). Eles entram nela a partir da pasta onde estavam."
        rootLabel="Raiz" newHint="Pasta nova: será criada na restauração." initial={dest.replace(/^\//, '')} load={loadDisk} onClose={() => { setPicking(false); if (!dest) setMode('restores') }}
        onPick={(p) => { setDest('/' + p.replace(/^\/+/, '')); setPicking(false) }} />}
    </div>
  )
}

type DbFile = { name: string; database?: string; bytes: number; tables: number }
type DbContents = { engine: string; version: string; files: DbFile[] }
const ENGINE: Record<string, string> = { mysql: 'MySQL', mariadb: 'MariaDB', postgres: 'PostgreSQL', mongodb: 'MongoDB', sqlserver: 'SQL Server' }

/** Servidores onde restaurar (0.0.65): o do backup (se conectado) e os outros conectados. Só administradores escolhem. */
function useServerOptions(agents: Agent[], run: Run, isAdmin: boolean): ComboOption[] {
  return useMemo(() => {
    if (!isAdmin) return []
    return agents.filter((a) => a.online && !a.revoked_at).sort((a, b) => Number(b.id === run.agent_id) - Number(a.id === run.agent_id) || a.name.localeCompare(b.name, 'pt-BR')).map((a) => {
      const old = a.id !== run.agent_id && !!a.agent_version && !atLeast(a.agent_version, [0, 0, 65])
      return { id: a.id, label: a.id === run.agent_id ? `${a.name} (o servidor do backup)` : a.name, dot: 'ok' as const, warn: old,
        hint: old ? `versão ${a.agent_version}: atualize para a 0.0.65` : `${a.docker_available ? 'com Docker' : 'sem Docker'} · versão ${a.agent_version}` }
    })
  }, [agents, run.agent_id, isAdmin])
}

/** Imagem padrão do servidor novo: a mesma versão (maior.menor) do servidor de origem, como no teste de restauração. */
function defaultImage(engine: string, version: string) {
  const m = /^(\d+)\.(\d+)/.exec(version)
  switch (engine) {
    case 'mysql': return m ? `mysql:${m[1]}.${m[2]}` : 'mysql:8.4'
    case 'mariadb': return m ? `mariadb:${m[1]}.${m[2]}` : 'mariadb:11.4'
    case 'postgres': return m ? `postgres:${m[1]}` : 'postgres:17'
    default: return m ? `mongo:${m[1]}.${m[2]}` : 'mongo:7.0'
  }
}
function older(from: string, to: string) {
  const a = /^(\d+)\.(\d+)/.exec(from), b = /^(\d+)\.(\d+)/.exec(to)
  if (!a || !b) return false
  return Number(b[1]) < Number(a[1]) || (b[1] === a[1] && Number(b[2]) < Number(a[2]))
}
function randomPassword() {
  const abc = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789'
  const b = crypto.getRandomValues(new Uint8Array(20))
  return [...b].map((x) => abc[x % abc.length]).join('')
}
const sameFamily = (a: string, b: string) => a === b || ((a === 'mysql' || a === 'mariadb') && (b === 'mysql' || b === 'mariadb'))
const DEFAULT_USER: Record<string, string> = { mysql: 'root', mariadb: 'root', postgres: 'postgres', mongodb: 'root', sqlserver: '' }

type DbMode = 'job' | 'existing' | 'new_container' | 'dump_dir'

/** Restaurar bancos de um backup de banco: no servidor de banco do job, em outro servidor de banco, num servidor novo
 * (contêiner criado no servidor) ou só os arquivos do dump; em qualquer servidor conectado (0.0.65). */
function DbRestore({ me, run, agents, via }: { me: User; run: Run; agents: Agent[]; via: number }) {
  const isAdmin = me.role === 'admin'
  const [contents, setContents] = useState<DbContents | null>(null)
  const [err, setErr] = useState('')
  const [chosen, setChosen] = useState<Record<string, boolean>>({})
  const [targets, setTargets] = useState<Record<string, string>>({})
  const [overwrite, setOverwrite] = useState(false)
  const [busy, setBusy] = useState(false)
  const [rid, setRid] = useState(0) // a restauração registrada (0.0.65)
  const [done, setDone] = useState('')
  const stamp = (run.started_at ?? '').slice(0, 10).replace(/-/g, '')
  const [to, setTo] = useState(via || run.agent_id)
  const other = to !== run.agent_id
  const toAgent = agents.find((a) => a.id === to)
  const toName = toAgent?.name ?? run.agent_name
  const servers = useServerOptions(agents, run, isAdmin)
  const [mode, setMode] = useState<DbMode>(other ? 'existing' : 'job')
  // outro servidor de banco
  const [ex, setEx] = useState({ kind: 'docker' as 'docker' | 'network' | 'local', container: '', host: '', port: '', user: '', password: '' })
  const [containers, setContainers] = useState<ContainerInfo[] | null>(null)
  const [probe, setProbe] = useState<{ version: string; databases: string[] } | null>(null)
  const [probing, setProbing] = useState(false)
  // servidor novo
  const [nc, setNc] = useState({ name: '', port: '', image: '', password: randomPassword() })
  // arquivos do dump
  const [dd, setDd] = useState({ where: 'restores' as 'restores' | 'dir', folder: `dumps-${stamp || 'backup'}`, dir: '' })
  const [picking, setPicking] = useState(false)
  const [dlBusy, setDlBusy] = useState(false)
  const engine = contents?.engine ?? ''
  // Windows (0.0.92): sem Docker; o SQL Server é sempre uma instância da própria máquina do agente
  const toWin = toAgent?.os === 'windows'
  const mssql = engine === 'sqlserver'
  const noDocker = toWin || mssql
  useEffect(() => {
    if (mssql) setEx((e) => (e.kind === 'local' ? e : { ...e, kind: 'local', host: '' }))
    else if (toWin) setEx((e) => (e.kind === 'network' ? e : { ...e, kind: 'network', host: e.host || 'localhost' }))
  }, [mssql, toWin])
  useEffect(() => { if (noDocker && mode === 'new_container') setMode(other ? 'existing' : 'job') }, [noDocker, mode, other])
  useEffect(() => {
    api<DbContents>('GET', `/api/runs/${run.id}/databases${viaQ(run, via)}`).then((c) => {
      setContents(c)
      setNc((n) => ({ ...n, name: n.name || `${c.engine}-restaurado` }))
      setEx((e) => ({ ...e, user: e.user || (DEFAULT_USER[c.engine] ?? 'root') }))
    }).catch((x) => setErr((x as ApiError).message))
  }, [run, via])
  // nomes de destino: ao lado do original (no servidor do job) ou o mesmo nome (noutro lugar)
  useEffect(() => {
    const t: Record<string, string> = {}
    for (const f of contents?.files ?? []) if (f.database) t[f.database] = mode === 'job' ? `${f.database}_restaurado_${stamp}` : f.database
    setTargets(t)
    if (mode !== 'job' && mode !== 'existing') setOverwrite(false)
  }, [contents, mode, stamp])
  useEffect(() => { if (other && mode === 'job') setMode('existing') }, [other, mode])
  useEffect(() => { setProbe(null) }, [to, ex.kind, ex.container, ex.host, ex.port, ex.user, ex.password])
  useEffect(() => {
    setContainers(null)
    if (mode !== 'existing' || ex.kind !== 'docker' || !toAgent?.docker_available) return
    api<{ containers: ContainerInfo[] }>('GET', `/api/agents/${to}/containers`).then((r) => setContainers(r.containers)).catch(() => setContainers([]))
  }, [mode, ex.kind, to, toAgent?.docker_available])
  const dbs = (contents?.files ?? []).filter((f) => f.database)
  const picked = dbs.filter((f) => chosen[f.database!])
  const dbIn = () => ({ engine, mode: ex.kind, container: ex.kind === 'docker' ? ex.container.trim() : '', host: ex.kind !== 'docker' ? ex.host.trim() : '', port: Number(ex.port) || (ex.kind === 'local' ? 0 : ENGINE_PORT[engine] || 0), user: ex.user.trim(), password: ex.password })
  async function test() {
    setErr(''); setProbing(true)
    try { setProbe(await api<{ version: string; databases: string[] }>('POST', `/api/agents/${to}/db-test`, { db: dbIn() })) } catch (x) { setErr((x as ApiError).message) } finally { setProbing(false) }
  }
  const clash = probe ? picked.filter((f) => probe.databases.includes(targets[f.database!] ?? '')).map((f) => targets[f.database!]) : []
  const ready = picked.length > 0 && (mode !== 'existing' || (ex.kind === 'local' || (ex.user.trim() !== '' && (ex.kind === 'docker' ? ex.container.trim() !== '' : ex.host.trim() !== ''))))
    && (mode !== 'new_container' || (nc.name.trim() !== '' && nc.password.length >= 12)) && (mode !== 'dump_dir' || (dd.where === 'restores' ? dd.folder.trim() !== '' : dd.dir !== ''))
  async function download() {
    setErr(''); setDlBusy(true)
    try {
      const d = await api<{ url: string; name: string }>('POST', `/api/runs/${run.id}/download${viaQ(run, via)}`, { paths: picked.map((f) => f.database!), zip: picked.length > 1 })
      const a = document.createElement('a')
      a.href = d.url; a.download = d.name; document.body.appendChild(a); a.click(); a.remove()
    } catch (x) { setErr((x as ApiError).message) } finally { setDlBusy(false) }
  }
  async function go() {
    const list = picked.map((f) => ({ source: f.database!, target: overwrite && mode === 'job' ? f.database! : (targets[f.database!] ?? '').trim() }))
    const where = mode === 'job' ? 'no servidor de banco do job' : mode === 'existing' ? `no banco ${ex.kind === 'docker' ? `do contêiner ${ex.container}` : ex.kind === 'local' ? `da instância ${ex.host.trim() || 'padrão'} do SQL Server` : `de ${ex.host}`} (servidor ${toName})` : mode === 'new_container' ? `num servidor novo, o contêiner ${nc.name} em ${toName}` : `como arquivos, em ${dd.where === 'dir' ? dd.dir : `restores/${dd.folder}`} (servidor ${toName})`
    const msg = mode === 'dump_dir' ? `Os arquivos do dump de ${list.map((d) => d.source).join(', ')} vão ${where}. Nenhum banco é alterado.`
      : overwrite ? `Os bancos ${list.map((d) => d.target).join(', ')} serão APAGADOS ${where} e recriados como estavam neste backup. Tudo o que mudou neles depois do backup será perdido.`
        : `Os bancos serão criados ${where}: ${list.map((d) => `${d.source} → ${d.target}`).join(', ')}.${mode === 'new_container' ? ` O contêiner fica rodando, com os dados no volume ${nc.name}-dados${nc.port ? ` e a porta ${nc.port} publicada` : ''}: a partir daí, ele é seu (o Coruja não o administra).` : ''}`
    if (!(await confirmar({ title: mode === 'dump_dir' ? 'Gravar os arquivos do dump?' : overwrite ? 'Sobrescrever os bancos?' : 'Restaurar os bancos?', message: msg, confirmLabel: overwrite ? 'Apagar e restaurar' : 'Restaurar', danger: overwrite }))) return
    setErr(''); setBusy(true)
    const dest = mode === 'job' ? undefined : mode === 'existing' ? { mode, db: dbIn() } : mode === 'new_container' ? { mode, name: nc.name.trim(), port: Number(nc.port) || 0, image: nc.image.trim(), password: nc.password }
      : { mode, dir: dd.where === 'dir' ? dd.dir : '', folder: dd.where === 'restores' ? dd.folder.trim() : '' }
    try {
      const r = await api<{ restore_id: number }>('POST', `/api/runs/${run.id}/restore-db${viaQ(run, to)}`, { databases: list, overwrite: overwrite && (mode === 'job' || mode === 'existing'), dest })
      setRid(r.restore_id)
    } catch (x) { setErr((x as ApiError).message); setBusy(false) }
  }
  const finished = useCallback((st: string) => { setDone(st); setBusy(false) }, [])
  const locked = busy || done !== ''
  const option = (m: DbMode, title: string, text: React.ReactNode, enabled = true, tone = 'border-primary') => (
    <label className={`flex items-start gap-2.5 rounded-lg border p-3 ${mode === m ? tone : 'border-border'} ${enabled ? '' : 'opacity-60'}`}>
      <input type="radio" name="db-destino" className="mt-1" checked={mode === m} disabled={!enabled || locked} onChange={() => setMode(m)} />
      <span className="min-w-0 flex-1"><b className="block">{title}</b><span className="text-xs text-muted">{text}</span></span>
    </label>
  )
  const vEngine = ENGINE[engine] ?? engine
  const sameEngine = (containers ?? []).filter((c) => sameFamily(c.engine, engine))
  return (
    <Card className="min-w-0 space-y-4 text-sm">
      <div>
        <h2 className="font-semibold">{fmtWhen(run.started_at)} <span className="ml-1 align-middle"><Badge tone="ok">Banco de dados</Badge></span></h2>
        <p className="text-xs text-muted">{run.output_name}{contents ? ` · ${vEngine} ${contents.version}` : ''}</p>
      </div>
      <ErrorBox message={err} />
      {!contents && !err && <span className="inline-flex items-center gap-2 text-muted"><Spinner /> Lendo o conteúdo do backup…</span>}
      {contents && (<>
        {servers.length > 1 && (
          <div className={`max-w-xl ${locked ? 'pointer-events-none opacity-60' : ''}`}>
            <Combo label="Restaurar em qual servidor" options={servers} value={to} onChange={setTo} placeholder="Buscar servidor…" />
          </div>
        )}
        <fieldset className="min-w-0 space-y-2" aria-label="Onde restaurar">
          <legend className="mb-1 text-xs font-medium text-muted">Onde restaurar{other ? ` em ${toName}` : ''}</legend>
          {!other && option('job', 'No servidor de banco do job', <>O contêiner ou servidor de onde o backup saiu, com as credenciais do job.</>)}
          {option('existing', mssql ? 'Em outra instância do SQL Server' : 'Em outro servidor de banco', mssql ? <>Uma instância do SQL Server instalada {other ? `em ${toName}` : 'nesta máquina'}, com o login do Windows ou um login SQL.</> : <>Um {vEngine} que já existe {other ? `em ${toName}` : 'neste servidor'} ({toWin ? 'num endereço, como localhost' : 'num contêiner ou num endereço'}), com usuário e senha.</>)}
          {option('new_container', `Num ${vEngine} novo (contêiner)`, mssql
            ? <>O SQL Server não é criado em contêiner pelo Coruja: restaure numa instância existente.</>
            : toWin || toAgent?.docker_available === false
            ? <>{toName} não tem Docker: não dá para criar um servidor de banco nele.</>
            : !isAdmin ? <>Só administradores criam um servidor de banco novo.</>
              : <>O Coruja cria um contêiner {defaultImage(engine, contents.version)} {other ? `em ${toName}` : 'neste servidor'}, com volume de dados e reinício automático, e restaura nele. Ele fica rodando: a partir daí, é seu.</>,
          !noDocker && toAgent?.docker_available !== false && isAdmin)}
          {option('dump_dir', 'Só os arquivos do dump', <>Grava o dump de cada banco ({engine === 'postgres' ? '.dump' : engine === 'mongodb' ? '.archive.gz' : mssql ? '.bak' : '.sql'}) numa pasta, para importar onde quiser{mssql ? ' (o .bak abre no SQL Server Management Studio)' : ''}. Nenhum banco é tocado.</>)}
        </fieldset>

        {mode === 'job' && (
          <div role="radiogroup" aria-label="Como restaurar" className="grid gap-2 sm:grid-cols-2">
            <label className={`flex items-start gap-2.5 rounded-lg border p-3 ${!overwrite ? 'border-primary' : 'border-border'}`}>
              <input type="radio" className="mt-1" checked={!overwrite} disabled={locked} onChange={() => setOverwrite(false)} />
              <span><b className="block">Em bancos novos (seguro)</b><span className="text-xs text-muted">Cria um banco com outro nome ao lado do original. Nada existente é alterado.</span></span>
            </label>
            <label className={`flex items-start gap-2.5 rounded-lg border p-3 ${overwrite ? 'border-danger' : 'border-border'} ${!isAdmin ? 'opacity-60' : ''}`}>
              <input type="radio" className="mt-1" checked={overwrite} disabled={!isAdmin || locked} onChange={() => setOverwrite(true)} />
              <span><b className="block">Sobrescrever os originais</b><span className="text-xs text-muted">{isAdmin ? 'Apaga o banco e o recria como estava no backup. O que mudou depois é perdido.' : 'Só administradores sobrescrevem bancos.'}</span></span>
            </label>
          </div>
        )}

        {mode === 'existing' && (
          <fieldset className="min-w-0 space-y-3 rounded-lg border border-border p-3" disabled={locked}>
            {!noDocker && <div role="radiogroup" aria-label="Onde está o banco" className="flex flex-wrap gap-4">
              <label className="flex items-center gap-2"><input type="radio" checked={ex.kind === 'docker'} onChange={() => setEx({ ...ex, kind: 'docker' })} /> Num contêiner de {toName}</label>
              <label className="flex items-center gap-2"><input type="radio" checked={ex.kind === 'network'} onChange={() => setEx({ ...ex, kind: 'network' })} /> Num endereço (no servidor ou na rede)</label>
            </div>}
            <div className="grid gap-3 sm:grid-cols-2">
              {ex.kind === 'local'
                ? <div className="grid grid-cols-[1fr_6rem] gap-2">
                    <Field label="Instância" hint="vazio = a padrão (MSSQLSERVER)"><Input value={ex.host} onChange={(e) => setEx({ ...ex, host: e.target.value })} placeholder="SQLEXPRESS" /></Field>
                    <Field label="Porta TCP" hint="opcional"><Input inputMode="numeric" value={ex.port} onChange={(e) => setEx({ ...ex, port: e.target.value.replace(/\D/g, '') })} /></Field>
                  </div>
                : ex.kind === 'docker'
                ? <Field label="Contêiner" hint={containers === null ? (toAgent?.docker_available === false ? `${toName} não tem Docker` : 'carregando…') : sameEngine.length ? `${sameEngine.length} contêiner(es) de ${vEngine} em ${toName}` : `nenhum contêiner de ${vEngine} encontrado em ${toName}`}>
                    <Input list="db-containers" value={ex.container} onChange={(e) => setEx({ ...ex, container: e.target.value })} placeholder="nome do contêiner" />
                    <datalist id="db-containers">{sameEngine.map((c) => <option key={c.name} value={c.name}>{c.image}</option>)}</datalist>
                  </Field>
                : <div className="grid grid-cols-[1fr_6rem] gap-2">
                    <Field label="Endereço"><Input value={ex.host} onChange={(e) => setEx({ ...ex, host: e.target.value })} placeholder="127.0.0.1 ou db.empresa.local" /></Field>
                    <Field label="Porta"><Input inputMode="numeric" value={ex.port} onChange={(e) => setEx({ ...ex, port: e.target.value.replace(/\D/g, '') })} placeholder={String(ENGINE_PORT[engine] ?? '')} /></Field>
                  </div>}
              <div className="grid grid-cols-2 gap-2">
                <Field label="Usuário" hint={ex.kind === 'local' ? 'vazio = login do Windows (conta do agente)' : undefined}><Input value={ex.user} onChange={(e) => setEx({ ...ex, user: e.target.value })} autoComplete="off" /></Field>
                <Field label="Senha"><Input type="password" value={ex.password} onChange={(e) => setEx({ ...ex, password: e.target.value })} autoComplete="new-password" /></Field>
              </div>
            </div>
            <div className="flex flex-wrap items-center gap-3">
              <Button variant="ghost" disabled={probing || (ex.kind === 'docker' ? !ex.container.trim() : ex.kind === 'network' && !ex.host.trim())} onClick={test}>{probing ? 'Conectando…' : 'Testar a conexão'}</Button>
              {probe && <span className="text-xs">Conectado: <b>{vEngine} {probe.version}</b> · {probe.databases.length} banco(s)</span>}
            </div>
            {probe && older(contents.version, probe.version) && <p className="text-xs text-accent">⚠ O backup é de um {vEngine} {contents.version} e este servidor é {probe.version}, mais antigo: a restauração pode falhar (recursos ou collations que a versão antiga não conhece).</p>}
            {clash.length > 0 && !overwrite && <p className="text-xs text-accent">⚠ Já existe(m) neste servidor: {clash.join(', ')}. Troque o nome abaixo ou marque sobrescrever.</p>}
            {isAdmin && <label className="flex items-center gap-2 text-xs"><input type="checkbox" checked={overwrite} onChange={(e) => setOverwrite(e.target.checked)} /> Sobrescrever bancos com o mesmo nome (apaga e recria)</label>}
          </fieldset>
        )}

        {mode === 'new_container' && (
          <fieldset className="min-w-0 space-y-3 rounded-lg border border-border p-3" disabled={locked}>
            <div className="grid gap-3 sm:grid-cols-3">
              <Field label="Nome do contêiner" hint={`dados no volume ${nc.name || '…'}-dados`}><Input value={nc.name} onChange={(e) => setNc({ ...nc, name: e.target.value })} /></Field>
              <Field label="Porta no servidor" hint="vazio = não publica (só outros contêineres alcançam)"><Input inputMode="numeric" value={nc.port} onChange={(e) => setNc({ ...nc, port: e.target.value.replace(/\D/g, '') })} placeholder={`ex.: ${(ENGINE_PORT[engine] ?? 3306) + 1}`} /></Field>
              <Field label="Imagem" hint="vazio = a mesma versão do backup"><Input value={nc.image} onChange={(e) => setNc({ ...nc, image: e.target.value })} placeholder={defaultImage(engine, contents.version)} /></Field>
            </div>
            <Field label={`Senha do ${DEFAULT_USER[engine] ?? 'root'} (gerada agora)`} hint="Anote: ela não fica guardada no Coruja. As contas que eram donas de views e rotinas (DEFINER) são criadas com senhas aleatórias.">
              <div className="flex gap-2"><div className="min-w-0 flex-1"><CopyBox text={nc.password} /></div><Button variant="ghost" onClick={() => setNc({ ...nc, password: randomPassword() })}>Gerar outra</Button></div>
            </Field>
          </fieldset>
        )}

        {mode === 'dump_dir' && (
          <fieldset className="min-w-0 space-y-2 rounded-lg border border-border p-3" disabled={locked}>
            <label className="flex items-start gap-2.5">
              <input type="radio" className="mt-1" checked={dd.where === 'restores'} onChange={() => setDd({ ...dd, where: 'restores' })} />
              <span className="flex-1"><b className="block">Numa pasta de restauração</b><span className="text-xs text-muted">Em <code>restores/&lt;nome&gt;</code>, na pasta de backups do agente{other ? ` de ${toName}` : ''}.</span>
                {dd.where === 'restores' && <Input className="mt-2 font-mono" value={dd.folder} onChange={(e) => setDd({ ...dd, folder: e.target.value })} aria-label="Nome da pasta" />}</span>
            </label>
            <label className={`flex items-start gap-2.5 ${!isAdmin ? 'opacity-60' : ''}`}>
              <input type="radio" className="mt-1" checked={dd.where === 'dir'} disabled={!isAdmin} onChange={() => { setDd({ ...dd, where: 'dir' }); if (!dd.dir) setPicking(true) }} />
              <span className="min-w-0 flex-1"><b className="block">Numa pasta do servidor (escolher)</b><span className="text-xs text-muted">{isAdmin ? 'Precisa do volume /:/host-rw no agente.' : 'Só administradores gravam em pastas do servidor.'}</span>
                {dd.where === 'dir' && <button type="button" onClick={() => setPicking(true)} className="mt-2 flex w-full min-w-0 items-center gap-2 rounded-lg border border-border bg-surface px-3 py-2 text-left hover:bg-bg">
                  <FolderIcon /><span className={`truncate font-mono ${dd.dir ? '' : 'text-muted'}`}>{dd.dir || 'Escolha uma pasta…'}</span><span className="ml-auto shrink-0 text-xs text-primary">{dd.dir ? 'Trocar…' : 'Escolher…'}</span></button>}</span>
            </label>
          </fieldset>
        )}

        <table className="tabela-cards w-full">
          <thead className="border-b border-border text-left text-xs text-muted"><tr><th className="w-8 py-2" /><th className="py-2">Banco no backup</th><th className="py-2 text-right">Tamanho</th><th className="px-3 py-2 text-right">Tabelas</th>{mode !== 'dump_dir' && <th className="py-2">Restaurar como</th>}</tr></thead>
          <tbody>
            {dbs.map((f) => (
              <tr key={f.database} className="border-b border-border last:border-0">
                <td data-card="check" className="py-2"><input type="checkbox" aria-label={`Restaurar ${f.database}`} checked={!!chosen[f.database!]} disabled={locked} onChange={(e) => setChosen({ ...chosen, [f.database!]: e.target.checked })} /></td>
                <td className="py-2 font-mono">{f.database}</td>
                <td className="py-2 text-right tabular-nums text-muted">{fmtBytes(f.bytes)}</td>
                <td className="px-3 py-2 text-right tabular-nums text-muted">{f.tables}</td>
                {mode !== 'dump_dir' && <td className="py-2">{overwrite && mode === 'job' ? <span className="font-mono text-danger">{f.database} (sobrescreve)</span>
                  : <Input className="font-mono" aria-label={`Nome do banco restaurado para ${f.database}`} value={targets[f.database!] ?? ''} disabled={locked} onChange={(e) => setTargets({ ...targets, [f.database!]: e.target.value })} />}</td>}
              </tr>
            ))}
          </tbody>
        </table>
        {rid > 0 && <RestoreWatch id={rid} onDone={finished}
          okText={mode === 'new_container' ? <>Restauração concluída. Servidor novo: contêiner <b>{nc.name}</b> em {toName}{nc.port ? <>, porta <b>{nc.port}</b></> : ' (sem porta publicada)'}, usuário <b>{DEFAULT_USER[engine]}</b>, com a senha que você anotou.</> : undefined} />}
        <div className="flex flex-wrap gap-2">
          {rid === 0 && <Button variant={overwrite ? 'danger' : 'primary'} disabled={busy || !ready} onClick={go}>{busy ? 'Restaurando…' : mode === 'dump_dir' ? `Gravar ${picked.length} dump(s)` : overwrite ? `Apagar e restaurar ${picked.length} banco(s)` : `Restaurar ${picked.length} banco(s)`}</Button>}
          <Button variant="ghost" disabled={dlBusy || picked.length === 0} onClick={download} title="Baixa pelo navegador o dump dos bancos marcados, como está no backup">{dlBusy ? 'Preparando…' : picked.length > 1 ? '⬇ Baixar os dumps (.zip)' : '⬇ Baixar o dump'}</Button>
        </div>
        {picking && <FolderPicker title={`Gravar os dumps em qual pasta de ${toName}?`} intro="Navegue até a pasta que vai receber os arquivos do dump (ou crie uma nova)."
          rootLabel="Raiz" newHint="Pasta nova: será criada na restauração." initial={dd.dir.replace(/^\//, '')}
          load={async (p) => {
            const r = await api<{ entries: { name: string }[]; free?: number; total?: number; used?: number; blocked?: string; mount?: string; fs?: string; disks?: FolderList['disks'] }>('GET', `/api/agents/${to}/browse?area=disk&path=${encodeURIComponent('/' + p)}`)
            return { folders: r.entries.map((e) => e.name), free: r.free, total: r.total, used: r.used, mount: r.mount, fs: r.fs, blocked: r.blocked?.replace('o backup não é gravado', 'nada é gravado').replace('gravar backups', 'gravar'), disks: r.disks }
          }}
          onClose={() => { setPicking(false); if (!dd.dir) setDd({ ...dd, where: 'restores' }) }}
          onPick={(p) => { setDd({ ...dd, dir: '/' + p.replace(/^\/+/, '') }); setPicking(false) }} />}
      </>)}
    </Card>
  )
}
