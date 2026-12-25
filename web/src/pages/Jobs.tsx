import { ReactNode, useCallback, useEffect, useState } from 'react'
import { Agent, Channel, CloudAccount, CLOUD_LABEL, ContainerInfo, DbView, ENGINE_LABEL, ENGINE_PORT, Job, User, api, ApiError, fmtBytes, fmtDate, STATUS } from '../api'
import { RunProgress } from '../Progress'
import { Actions, Badge, Button, Card, ErrorBox, Field, IconButton, Input, Modal, Spinner } from '../ui'
import { confirmar, escolher } from '../Dialogs'
import { StopKind, pararBackup } from '../StopRun'
import { FolderField, PathList, ShareField, TreePicker } from '../Picker'
import { isWinAgent, showPath } from '../paths'
import { LocalDirField, agentHasDiskPicker } from '../LocalDir'
import { Step, Wizard } from '../Wizard'
import { ScheduleEditor, describeSched, runWeekdays } from '../Schedule'
import Icon, { IconName } from '../Icon'
import { MikrotikSection, mtCheck, mtInitial, mtPayload } from './MikrotikForm'
import { EventPicker, ListPicker } from './Strategy'
import { OwnersView, emptyOwners, isRouter, ownersOf } from './Owners'
import { CLOUDY, CopiesEditor, CopyState, CopyStep, StorageFields, StoreLoc, accessOf, copiesCheck, copiesInitial, copiesPayload, copyLabel, liveCopies, locCheck } from './JobCopies'

/** O aviso de cada execução do job (0.0.85): quem recebe, cada um com os próprios eventos, e os anexos. */
type Recipient = { channel_id: number; events: string[] }
type JobAlerts = { recipients: Recipient[]; attach_pdf: boolean; attach_logs: boolean }
type NotifyState = JobAlerts & { off: boolean; apply_agent: boolean }
const NEW_EVENTS = ['failed', 'warning'] // o que um destinatário marcado recebe, até a pessoa mudar

export default function Jobs({ me }: { me: User }) {
  const [jobs, setJobs] = useState<Job[]>([])
  const [agents, setAgents] = useState<Agent[]>([])
  const [clouds, setClouds] = useState<CloudAccount[]>([])
  const [err, setErr] = useState('')
  const [info, setInfo] = useState('')
  const [edit, setEdit] = useState<Job | 'new' | null>(null)
  const canEdit = me.role !== 'viewer'
  const isAdmin = me.role === 'admin'
  const canNotify = canEdit // 0.0.90: o operador cuida dos avisos e dos responsáveis da equipe dele
  // responsáveis pelos roteadores MikroTik com backup individual (0.0.85)
  const [owners, setOwners] = useState<OwnersView>(emptyOwners)
  const [lists, setLists] = useState<Channel[]>([])
  const [ownersOf_, setOwnersOf] = useState<Job | null>(null)
  const loadOwners = useCallback(() => {
    if (!canNotify) return
    api<{ channels: Channel[] }>('GET', '/api/notifications/channels').then((r) => setLists(r.channels)).catch(() => {})
    api<OwnersView>('GET', '/api/agents/notify').then(setOwners).catch(() => {})
  }, [canNotify])
  useEffect(() => { loadOwners() }, [loadOwners])

  // até o agente começar, o job recém-disparado não tem execução "em andamento": acompanha de perto por um tempo
  const [waitingUntil, setWaitingUntil] = useState(0)
  const running = jobs.some((j) => j.last_run?.status === 'running' || j.last_run?.status === 'queued')
  const fast = running || Date.now() < waitingUntil
  const load = useCallback(() => {
    api<{ jobs: Job[] }>('GET', '/api/jobs').then((r) => { setJobs(r.jobs); setErr('') }).catch((x) => setErr((x as ApiError).message))
    api<{ agents: Agent[] }>('GET', '/api/agents').then((r) => setAgents(r.agents)).catch(() => {})
    api<{ accounts: CloudAccount[] }>('GET', '/api/clouds').then((r) => setClouds(r.accounts)).catch(() => {})
  }, [])
  useEffect(() => { load() }, [load])
  useEffect(() => { const t = setInterval(load, fast ? 2000 : 10000); return () => clearInterval(t) }, [load, fast])

  // jobs com várias etapas: as etapas aparecem dentro do job principal
  const top = jobs.filter((j) => !j.parent_id)
  const stepsOf = (id: number) => jobs.filter((x) => x.parent_id === id).sort((a, b) => (a.step_pos ?? 0) - (b.step_pos ?? 0))

  async function act(fn: () => Promise<unknown>, ok?: string) {
    try { await fn(); setErr(''); if (ok) setInfo(ok); load() } catch (x) { setInfo(''); setErr((x as ApiError).message) }
  }

  // Executar agora: num job de arquivos incremental, escolhe entre a regra do job, incremental e full
  const isLive = (j: Job) => j.last_run?.status === 'running' || j.last_run?.status === 'queued'
  /** O tipo do que está sendo copiado: muda o que "manter" e "excluir" querem dizer (0.0.98). */
  function stopKind(j: Job): StopKind {
    const one = (x: Job): StopKind => ((x.kind === 'files' || !x.kind) && x.format === 'dir' ? 'pasta' : 'arquivo')
    if (j.kind !== 'group') return one(j)
    const ks = new Set(stepsOf(j.id).map(one))
    return ks.size === 1 ? [...ks][0] : 'misto'
  }
  async function stop(j: Job) {
    const r = j.last_run
    if (!r) return
    try {
      if (await pararBackup({ runId: r.id, agentId: j.agent_id, name: j.name, kind: stopKind(j), group: j.kind === 'group' })) { setErr(''); load() }
    } catch (x) { setErr((x as ApiError).message) }
  }
  async function runNow(j: Job) {
    const start = async (mode: string, what: string) => act(async () => { await api('POST', `/api/jobs/${j.id}/run${mode ? `?mode=${mode}` : ''}`); setWaitingUntil(Date.now() + 30000) }, `${what} de "${j.name}" enviado ao agente.`)
    if (j.backup_mode === 'incremental' && (j.kind === 'files' || j.kind === 'group')) {
      const asDir = j.kind === 'group' ? stepsOf(j.id).some((x) => x.format === 'dir') : j.format === 'dir'
      const mode = await escolher({
        title: 'Executar agora', icon: 'executar', confirmLabel: 'Executar',
        message: <>O backup <b>{j.name}</b> começa agora no agente <b>{j.agent_name}</b>. Que tipo de backup?{j.kind === 'group' && ' A escolha vale para as etapas de pastas e arquivos; bancos e roteadores são sempre completos.'}</>,
        value: '',
        choices: [
          { id: '', label: 'Pela regra do job', desc: `Full ${fullDay(j.full_weekday ?? 0)} (ou se o último full passou de 7 dias); incremental nos outros dias.` },
          { id: 'incremental', label: 'Incremental', desc: asDir ? 'Copia só o que mudou; o resto vira link físico para a pasta anterior. Sem uma base válida, vira full.' : 'Só o que mudou desde o último backup, mesmo no dia do full. Sem uma base válida (primeiro backup, origens alteradas), vira full.' },
          { id: 'full', label: 'Full', desc: asDir ? 'Cópia completa da pasta.' : 'Tudo de novo, e os próximos incrementais partem dele. Para a retenção, ele entra na semana do full agendado (não conta como semana nova).' },
        ],
      })
      if (mode === null) return
      return start(mode, mode === 'full' ? 'Backup full' : mode === 'incremental' ? 'Backup incremental' : 'Backup')
    }
    if (await confirmar({ title: 'Executar agora?', message: <>O backup <b>{j.name}</b> começa agora no agente <b>{j.agent_name}</b>.</>, confirmLabel: 'Executar', icon: 'executar' })) start('', 'Backup')
  }

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold">Jobs de backup</h1>
          <p className="text-sm text-muted">O que salvar, quando e onde. O agente executa sozinho, mesmo se o Server estiver fora do ar.</p>
        </div>
        {canEdit && <Button onClick={() => setEdit('new')} disabled={agents.filter((a) => !a.revoked_at).length === 0} title={agents.length === 0 ? 'Cadastre um agente primeiro' : ''}>+ Novo job</Button>}
      </div>
      <ErrorBox message={err} />
      {info && <div className="rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-sm text-ok">{info}</div>}

      <Card className="tabela-cards-caixa overflow-x-auto p-0">
        <table className="tabela-cards w-full text-sm">
          <thead className="border-b border-border text-left text-muted">
            <tr><th className="p-3">Job</th><th className="p-3">Agenda</th><th className="p-3">Próxima</th><th className="p-3">Última execução</th><th className="p-3" /></tr>
          </thead>
          <tbody>
            {top.length === 0 && <tr><td colSpan={5} className="p-6 text-center text-muted">Nenhum job ainda. Clique em “Novo job”.</td></tr>}
            {top.map((j) => {
              const s = j.last_run ? STATUS[j.last_run.status] : null
              return (
                <tr key={j.id} className="border-b border-border align-top last:border-0">
                  <td className="p-3">
                    <b>{j.name}</b> {!j.enabled && <Badge tone="off">Pausado</Badge>}
                    {canNotify && isRouter(j) && (() => {
                      const own = ownersOf(owners.routers, j.id, lists)
                      return own.length > 0
                        ? <span className="ml-1 text-xs text-muted" title="Responsáveis por este roteador: têm ele nos resumos">🔔 {own.map((c) => c.name).join(', ')}</span>
                        : <button type="button" className="ml-1 text-xs text-accent hover:underline" title="Este roteador não entra no resumo de ninguém" onClick={() => setOwnersOf(j)}>🔕 sem responsável</button>
                    })()}
                    <div className="text-xs text-muted">{j.agent_name} {j.agent_online ? <span className="text-ok">● online</span> : <span>○ offline</span>} · {j.kind === 'group' ? `${stepsOf(j.id).length} etapa(s): ${stepsOf(j.id).map((x) => x.step_label).join(' · ')}` : j.kind === 'database' ? `🗄 ${ENGINE_LABEL[j.db?.engine ?? ''] ?? 'Banco'}${j.db?.mode === 'docker' ? ` · ${j.db?.container}` : ` · ${j.db?.host}`}` : j.kind === 'mikrotik' ? `MikroTik · ${j.mikrotik?.host ?? ''}` : `${j.paths.length} origem(ns)`}{j.backup_mode === 'incremental' && ` · full ${fullDay(j.full_weekday ?? 0)} + incrementais`}{j.format === 'dir' && ' · pasta com arquivos abertos'} · {j.cloud_account_id ? <span title={j.cloud_folder}>☁ {clouds.find((c) => c.id === j.cloud_account_id)?.name ?? 'nuvem'}{j.dest_share ? ` › ${j.dest_share}` : ''}</span> : 'só local'}{!!j.copies?.length && <span title={j.copies.map((c) => copyLabel(c, clouds)).join(' · ')}> + {j.copies.length} cópia{j.copies.length > 1 ? 's' : ''}</span>}</div>
                  </td>
                  <td className="p-3 text-muted">{describeSched(j.cron)}<div className="text-xs">{j.timezone}</div></td>
                  <td className="p-3 text-muted">{j.agent_paused ? <span title="O agente está pausado (máquina em manutenção): os backups automáticos voltam ao retomar, em Agentes. Executar agora continua funcionando.">pausado</span> : j.enabled ? fmtDate(j.next_run_at) : '—'}</td>
                  <td className="p-3">{j.last_run && (j.last_run.status === 'running' || j.last_run.status === 'queued') ? <LiveRun run={j.last_run} />
                    : s ? <><Badge tone={s.tone}>{s.label}</Badge><div className="mt-1 text-xs text-muted">{fmtDate(j.last_run!.started_at ?? j.last_run!.scheduled_for ?? j.last_run!.created_at)}</div></> : <span className="text-muted">nunca executou</span>}</td>
                  <td className="p-3 text-right whitespace-nowrap">
                    <Actions>
                      {canEdit && isLive(j) && <IconButton icon="parar" tone="danger" label={j.last_run!.cancel_requested ? 'Cancelando…' : 'Parar o backup em andamento'} disabled={!!j.last_run!.cancel_requested} onClick={() => stop(j)} />}
                      {canEdit && !isLive(j) && <IconButton icon="executar" label={j.backup_mode === 'incremental' && (j.kind === 'files' || j.kind === 'group') ? 'Executar agora (escolha full ou incremental)' : 'Executar agora'} onClick={() => runNow(j)} />}
                      <IconButton icon="historico" label="Histórico" href={`#/historico?job=${j.id}`} />
                      {canNotify && isRouter(j) && <IconButton icon="notificacoes" label="Responsáveis por este roteador" onClick={() => setOwnersOf(j)} />}
                      {canEdit && (<>
                        <IconButton icon="editar" label="Editar" onClick={() => setEdit(j)} />
                        <IconButton icon={j.enabled ? 'pausar' : 'ativar'} label={j.enabled ? 'Pausar' : 'Ativar'} onClick={() => act(() => api('PATCH', `/api/jobs/${j.id}`, { enabled: !j.enabled }))} />
                        <IconButton icon="excluir" tone="danger" label="Excluir" onClick={async () => await confirmar({ title: `Excluir o job "${j.name}"?`, message: (j.kind === 'group' ? 'As etapas dele também são excluídas. ' : '') + 'Todo o histórico dele também é apagado. Os arquivos de backup já gerados no agente e nos destinos não são apagados.', danger: true }) && act(() => api('DELETE', `/api/jobs/${j.id}`))} />
                      </>)}
                    </Actions>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </Card>

      {edit && <Modal wide title={edit === 'new' ? 'Novo job' : `Editar "${edit.name}"`} onClose={() => setEdit(null)}>
        <JobForm job={edit === 'new' ? null : edit} steps={edit === 'new' ? [] : stepsOf(edit.id)} agents={agents.filter((a) => !a.revoked_at)} clouds={clouds.filter((c) => c.status === 'connected')} isAdmin={canNotify} onDone={() => { setEdit(null); load() }} />
      </Modal>}
      {ownersOf_ && <RouterOwners job={ownersOf_} lists={lists.filter((c) => !c.team_id || c.team_id === agents.find((a) => a.id === ownersOf_.agent_id)?.team_id)} view={owners} onClose={() => setOwnersOf(null)} onSaved={() => { setOwnersOf(null); loadOwners() }} />}
    </div>
  )
}

/** Opção de um grupo (bolinha de seleção + texto, que pode conter campos). */
function Choice({ on, onClick, children, className = '' }: { on: boolean; onClick: () => void; children: ReactNode; className?: string }) {
  return (
    <div role="radio" aria-checked={on} tabIndex={0} onClick={onClick} onKeyDown={(e) => { if (e.target === e.currentTarget && (e.key === 'Enter' || e.key === ' ')) { e.preventDefault(); onClick() } }}
      className={`flex cursor-pointer flex-wrap items-center gap-x-1.5 gap-y-2 rounded-xl border px-3 py-2.5 text-sm transition ${className} ${on ? 'border-primary bg-primary/5 ring-1 ring-primary/30' : 'border-border hover:border-primary/50'}`}>
      <span className={`mr-1 flex h-4 w-4 shrink-0 items-center justify-center rounded-full border-2 ${on ? 'border-primary' : 'border-border'}`}>{on && <span className="h-2 w-2 rounded-full bg-primary" />}</span>
      {children}
    </div>
  )
}

/** Número escolhido nos botões − e + ou digitado; não deixa sair do intervalo. */
function Count({ value, min, max, onChange, unit }: { value: number; min: number; max: number; onChange: (n: number) => void; unit: string }) {
  const clamp = (n: number) => Math.max(min, Math.min(max, Math.round(n) || min))
  return (
    <span className="inline-flex flex-wrap items-center gap-1" onClick={(e) => e.stopPropagation()}>
      <button type="button" aria-label="Menos" className="h-7 w-7 rounded-md border border-border hover:border-primary/60" onClick={() => onChange(clamp(value - 1))}>−</button>
      <input aria-label={unit} type="number" min={min} max={max} value={value} onChange={(e) => onChange(clamp(+e.target.value))}
        className="h-7 w-16 rounded-md border border-border bg-surface px-1 text-center font-semibold [appearance:textfield] [&::-webkit-inner-spin-button]:appearance-none" />
      <button type="button" aria-label="Mais" className="h-7 w-7 rounded-md border border-border hover:border-primary/60" onClick={() => onChange(clamp(value + 1))}>+</button>
      <span>{unit}</span>
    </span>
  )
}

const WEEKDAYS = ['domingo', 'segunda-feira', 'terça-feira', 'quarta-feira', 'quinta-feira', 'sexta-feira', 'sábado']
const fullDay = (d: number) => (d === 0 || d === 6 ? `todo ${WEEKDAYS[d]}` : `toda ${WEEKDAYS[d]}`)
/** O dia do full que cabe na agenda (0.0.82): o escolhido, se o job roda nele; senão, o primeiro dia da semana em que
 * roda (de segunda a domingo). Agenda mensal: fica como está (lá vale a regra dos 7 dias). */
function fitFullDay(cron: string, day: number): number {
  const days = runWeekdays(cron)
  if (days === 'monthly' || days.length === 0 || days.includes(day)) return day
  return [1, 2, 3, 4, 5, 6, 0].find((d) => days.includes(d)) ?? day
}

/** inc: job incremental, em que a unidade da retenção é a semana (o full e os incrementais dele). */
function retentionText(keep: number, days: number, where: string, inc = false) {
  const at = where ? `No ${where}` : ''
  const u = (n: number) => (inc ? `${n} semana${n > 1 ? 's' : ''} (cada uma: o full e os incrementais dela)` : `${n} cópias`)
  if (keep && days) return `${at} ficam no máximo ${u(keep)}, e ${inc ? 'as semanas' : 'as cópias'} com mais de ${days} dias são apagadas.`.trim()
  if (days) return `${at} fica tudo dos últimos ${days} dias${inc ? ' (uma semana só sai inteira, quando o último incremental dela passar do prazo)' : ''}.`.trim()
  return `${at} ficam ${inc ? 'as últimas ' + u(keep || 7) : `as ${keep || 7} cópias mais recentes`}.`.trim()
}

/** Execução em andamento: indicador girando, fase e andamento, atualizados a cada 2 s. */
function LiveRun({ run }: { run: NonNullable<Job['last_run']> }) {
  const queued = run.status === 'queued'
  if (run.cancel_requested) {
    return (
      <a href={`#/historico?job=${run.job_id}`} className="block min-w-40" aria-live="polite">
        <span className="inline-flex items-center gap-1.5 rounded-full bg-danger/10 px-2 py-0.5 text-xs font-medium text-danger"><Spinner />Cancelando…</span>
        <div className="mt-1 text-xs text-muted">aguardando o agente parar</div>
      </a>
    )
  }
  return (
    <a href={`#/historico?job=${run.job_id}`} className="block min-w-40" aria-live="polite">
      <span className="inline-flex items-center gap-1.5 rounded-full bg-primary/10 px-2 py-0.5 text-xs font-medium text-primary">
        <Spinner />
        {queued ? 'Na fila' : 'Executando'}
      </span>
      <div className="mt-1 w-56 max-w-full"><RunProgress run={run} size="sm" /></div>
    </a>
  )
}

/** Responsáveis por um roteador MikroTik com backup individual: têm o roteador nos resumos deles. */
function RouterOwners({ job, lists, view, onClose, onSaved }: { job: Job; lists: Channel[]; view: OwnersView; onClose: () => void; onSaved: () => void }) {
  const [sel, setSel] = useState<number[]>(() => view.routers[String(job.id)] ?? [])
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const save = async () => {
    setBusy(true)
    try { await api('PUT', `/api/jobs/${job.id}/owners`, { channel_ids: sel }); onSaved() } catch (x) { setErr((x as ApiError).message); setBusy(false) }
  }
  return (
    <Modal title={`Responsáveis pelo roteador ${job.name}`} onClose={onClose}>
      <div className="space-y-4">
        <p className="text-sm text-muted">Os responsáveis por este roteador o têm nos <b>resumos</b> que recebem (Notificações › Resumos). O backup dele é feito pelo agente <b>{job.agent_name}</b>; o aviso de cada execução é escolhido no próprio job (Editar › Revisão).</p>
        <ErrorBox message={err} />
        <ListPicker channels={lists} value={sel} onChange={(v) => { setSel(v); setErr('') }} />
        <div className="flex justify-end gap-2">
          <Button variant="ghost" onClick={onClose}>Cancelar</Button>
          <Button onClick={save} disabled={busy}>{busy ? 'Salvando…' : 'Salvar'}</Button>
        </div>
      </div>
    </Modal>
  )
}

/** Recipients: os destinatários do aviso de cada execução, cada um com o que recebe (falhas, avisos, sucessos). */
function JobRecipients({ lists, value, onChange }: { lists: Channel[]; value: Recipient[]; onChange: (v: Recipient[]) => void }) {
  if (lists.length === 0) return <p className="text-sm text-muted">Nenhum destinatário ainda: cadastre em <b>Notificações › Destinatários</b>.</p>
  const of = (id: number) => value.find((r) => r.channel_id === id)
  const toggle = (id: number) => onChange(of(id) ? value.filter((r) => r.channel_id !== id) : [...value, { channel_id: id, events: NEW_EVENTS }])
  const setEv = (id: number, events: string[]) => onChange(value.map((r) => (r.channel_id === id ? { ...r, events } : r)))
  return (
    <div className="divide-y divide-border rounded-lg border border-border">
      {lists.map((c) => {
        const r = of(c.id)
        return (
          <div key={c.id} className="flex flex-wrap items-center gap-x-3 gap-y-1.5 px-3 py-2">
            <label className="flex min-w-0 flex-1 items-center gap-2 text-sm" style={{ minWidth: '12rem' }}>
              <input type="checkbox" checked={!!r} onChange={() => toggle(c.id)} />
              <span className="min-w-0 truncate">{c.name}</span>
              <span className="shrink-0 text-xs">{c.emails.length > 0 && '✉️'}{c.telegram.length > 0 && '✈️'}</span>
              {!c.enabled && <span className="text-xs text-muted">(desativado)</span>}
            </label>
            {r && <EventPicker small value={r.events} onChange={(ev) => setEv(c.id, ev)} />}
          </div>
        )
      })}
    </div>
  )
}

function JobForm({ job, steps: stepJobs, agents, clouds, isAdmin, onDone }: { job: Job | null; steps: Job[]; agents: Agent[]; clouds: CloudAccount[]; isAdmin: boolean; onDone: () => void }) {
  // aviso de cada execução deste job (0.0.85; desde a 0.0.90 também o operador, com os destinatários da equipe)
  const [notify, setNotify] = useState<NotifyState>({ recipients: [], attach_pdf: true, attach_logs: true, off: false, apply_agent: false })
  const [notifyLoaded, setNotifyLoaded] = useState<string>('')
  const [lists, setLists] = useState<Channel[]>([])
  useEffect(() => {
    if (!isAdmin) return
    api<{ channels: Channel[] }>('GET', '/api/notifications/channels').then((r) => setLists(r.channels)).catch(() => {})
    const init = { recipients: [], attach_pdf: true, attach_logs: true, off: false, apply_agent: false }
    if (job) api<JobAlerts>('GET', `/api/jobs/${job.id}/notify`).then((n) => { const v = { ...n, off: n.recipients.length === 0, apply_agent: false }; setNotify(v); setNotifyLoaded(JSON.stringify(v)) }).catch(() => {})
    else setNotifyLoaded(JSON.stringify(init))
  }, [isAdmin, job])
  const [f, setF] = useState({
    name: job?.name ?? '', agent_id: job?.agent_id ?? agents[0]?.id ?? 0,
    paths: job?.paths ?? [], excludes: job?.excludes ?? [],
    cron: job?.cron ?? '10 0 * * *', timezone: job?.timezone ?? 'America/Sao_Paulo',
    dest_subdir: job?.dest_subdir ?? '', keep: job?.keep ?? 7, enabled: job?.enabled ?? true,
    kind: job?.kind ?? 'files',
    cloud_account_id: job?.cloud_account_id ?? 0, cloud_folder: job?.cloud_folder ?? '', cloud_keep: job?.cloud_keep ?? 7, cloud_keep_days: job?.cloud_keep_days ?? 0,
    cloud_direct: job?.cloud_direct ?? false,
    dest_access_id: job?.dest_access_id ?? 0, dest_share: job?.dest_share ?? '', dest_base: job?.dest_base ?? '',
    backup_mode: job?.backup_mode ?? 'full', full_weekday: job?.full_weekday ?? 0,
    format: job?.format ?? 'tar',
  })
  const [db, setDb] = useState<DbState>(() => dbInitial(job))
  const [mt, setMt] = useState(() => mtInitial(job?.mikrotik))
  const [steps, setSteps] = useState<StepState[]>(() => stepsInitial(stepJobs))
  const [copies, setCopies] = useState<CopyState[]>(() => copiesInitial(job?.copies, steps))
  // etapa removida: sai das cópias; a cópia que era só de etapas removidas sai junto (não vira "todas")
  const stepKeysNow = steps.map((x) => x.key).join(',')
  useEffect(() => {
    setCopies((l) => {
      const next = liveCopies(l, steps).map((c) => ({ ...c, stepKeys: c.stepKeys.filter((k) => steps.some((x) => x.key === k)) }))
      return JSON.stringify(next) === JSON.stringify(l) ? l : next
    })
  }, [stepKeysNow]) // eslint-disable-line react-hooks/exhaustive-deps
  const isGroup = f.kind === 'group'
  const filesLike = f.kind === 'files' || isGroup // backup incremental e formato valem para os arquivos (no grupo, as etapas de arquivos)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [noWriteAgent, setNoWriteAgent] = useState(0) // agente sem a montagem gravável: usa a pasta padrão
  const [tree, setTree] = useState<'paths' | null>(null)
  // uma exclusão que é um caminho exato é o que foi desmarcado na árvore; padrões (*.tmp, cache/) ficam na lista de padrões
  const isExactPath = (p: string) => p.startsWith('/') && !/[*?]/.test(p)
  const agentName = agents.find((a) => a.id === Number(f.agent_id))?.name ?? 'agente'
  const winAgent = agents.find((a) => a.id === Number(f.agent_id))?.os === 'windows'
  const agentVersion = agents.find((a) => a.id === Number(f.agent_id))?.agent_version ?? ''
  const dest = clouds.find((c) => c.id === f.cloud_account_id)
  const destIsCloud = !!dest && ['gdrive', 'onedrive', 'dropbox'].includes(dest.type)
  // storage de rede (0.0.39): equipamento com acessos; no SMB e no NFS o job escolhe o compartilhamento/exportação
  const accesses = dest?.accesses ?? []
  const netAcc = !!dest && ['sftp', 'ftp', 'smb', 'nfs'].includes(dest.type)
  const hasShare = !!dest && ['smb', 'nfs', 's3'].includes(dest.type)
  const accessId = f.dest_access_id || (accesses.length === 1 ? accesses[0].id : 0)
  const shareWord = dest?.type === 'nfs' ? 'exportação' : dest?.type === 's3' ? 'bucket' : 'compartilhamento'
  // backup em pasta (arquivos abertos): só jobs de arquivos, fora da nuvem; num storage, sempre direto
  const asDir = filesLike && !destIsCloud && f.format === 'dir'
  const direct = !!dest && !destIsCloud && (f.cloud_direct || asDir) // grava direto no storage, sem arquivo no agente
  const inc = filesLike && f.backup_mode === 'incremental'
  const runDays = runWeekdays(f.cron)
  // o dia do full precisa ser um dia em que o job roda (0.0.82): ao mudar a agenda (ou ligar o incremental), ele vai para
  // o primeiro dia da semana em que o job roda, e a tela avisa
  const [moved, setMoved] = useState<{ cron: string; text: string } | null>(null)
  const fullMoved = moved && moved.cron === f.cron ? moved.text : '' // o aviso vale para a agenda que o causou
  useEffect(() => {
    if (!inc) return
    const day = fitFullDay(f.cron, f.full_weekday)
    if (day === f.full_weekday) return
    const old = WEEKDAYS[f.full_weekday]
    setMoved({ cron: f.cron, text: `O job não roda ${old === 'sábado' || old === 'domingo' ? 'no' : 'na'} ${old}: o backup full passou para ${fullDay(day)}.` })
    setF((v) => ({ ...v, full_weekday: day }))
  }, [inc, f.cron, f.full_weekday])
  const chains = inc && !asDir // retenção por semana (full + incrementais); em pasta, cada execução é completa
  const noLinks = !!dest && ['smb', 'ftp'].includes(dest.type) // storages sem links físicos
  // cópias em outros storages: só no .tar.gz gerado no agente (o arquivo de lá é que vai para cada cópia)
  // job com várias etapas (0.0.58): cada etapa vai para o storage padrão (o de cima), para outro ou para nenhum, e as
  // cópias escolhem as etapas; só as etapas com storage, em .tar.gz e sem gravação direta podem ter cópia
  const stepDest = (x: StepState) => x.store.mode === 'own' ? clouds.find((c) => c.id === x.store.cloud_account_id) : x.store.mode === 'none' ? undefined : dest
  const stepDirect = (x: StepState) => { const d = stepDest(x); return !!d && !CLOUDY.includes(d.type) && (f.cloud_direct || f.format === 'dir') }
  const stepCopyBlock = (x: StepState) => {
    const d = stepDest(x)
    if (!d) return 'não tem storage (a cópia é feita depois do envio ao storage da etapa)'
    if (x.kind === 'files' && f.format === 'dir' && !CLOUDY.includes(d.type)) return 'é em pasta (o backup em pasta vai só para o storage da etapa)'
    if (stepDirect(x)) return 'grava direto no storage (não há arquivo no agente para copiar)'
    return ''
  }
  const copySteps: CopyStep[] = isGroup ? steps.map((x) => ({ key: x.key, id: x.id, label: x.label.trim(), blocked: stepCopyBlock(x) })) : []
  const copiesBlocked = isGroup
    ? (copySteps.some((x) => !x.blocked) ? '' : 'Nenhuma etapa pode ter cópia: a cópia sai do arquivo gerado no agente, depois do envio ao storage da etapa (formato .tar.gz, sem a gravação direta).')
    : !dest ? 'Escolha o storage principal acima para poder ter cópias.' : asDir ? 'O backup em pasta vai só para o storage principal: as cópias valem no formato .tar.gz.'
    : direct ? 'Com a gravação direta no storage não há arquivo no agente para copiar: escolha "Gerar no agente e depois enviar" para ter cópias.' : ''
  const useCopies = !copiesBlocked && liveCopies(copies, isGroup ? steps : []).length > 0
  const allZones: string[] = (Intl as any).supportedValuesOf ? (Intl as any).supportedValuesOf('timeZone') : ['America/Sao_Paulo', 'UTC']
  // fusos do Brasil primeiro; o do job aparece mesmo que o navegador não o conheça
  const zones = [...new Set([f.timezone, ...allZones.filter((z) => z.startsWith('America/') && /Sao_Paulo|Manaus|Recife|Fortaleza|Belem|Bahia|Cuiaba|Campo_Grande|Porto_Velho|Boa_Vista|Rio_Branco|Noronha|Maceio|Araguaina|Santarem|Eirunepe/.test(z)), ...allZones])]

  const [step, setStep] = useState(0)
  const [reached, setReached] = useState(job ? 99 : 0)
  const STEPS: (Step & { id: StepId })[] = [
    { id: 'ident', title: 'Identificação', hint: 'Dê um nome ao job, escolha o agente onde ele roda e o que será salvo.' },
    { id: 'origem', title: 'Origem', hint: isGroup ? 'As etapas do job, executadas em sequência: pastas e arquivos, bancos de dados (em contêiner ou na rede) e roteadores MikroTik.' : f.kind === 'files' ? 'Marque as pastas e os arquivos do agente que entram no backup, e o que fica de fora.' : f.kind === 'mikrotik' ? 'O roteador, o acesso SSH e o que salvar dele.' : 'Onde está o banco de dados e quais bancos salvar.' },
    { id: 'agenda', title: 'Agenda', hint: 'Quando o backup roda e de que tipo ele é.' },
    { id: 'storage', title: 'Storage', hint: isGroup ? 'O storage padrão das etapas: para onde vão, em que pasta e por quanto tempo ficam lá. No próximo passo, cada etapa pode ir para outro lugar.' : 'Para qual storage o backup é enviado, em que pasta e por quanto tempo fica lá.' },
    ...(isGroup ? [{ id: 'etapas' as StepId, title: 'Por etapa', hint: 'Cada etapa vai para o storage padrão, para outro storage ou fica só no agente. Tudo no mesmo lugar? Deixe todas no padrão.' }] : []),
    { id: 'copias', title: 'Outras cópias', hint: isGroup ? 'Opcional (regra 3-2-1): o backup das etapas vai também para até 3 outros storages, conferido em cada um e com a retenção de cada cópia. Em cada cópia, escolha as etapas que ela leva.' : 'Opcional (regra 3-2-1): o mesmo backup vai também para até 3 outros storages, conferido em cada um e com a retenção de cada cópia.' },
    { id: 'local', title: 'Cópia local', hint: filesLike ? 'Em que formato o backup é gerado, onde ele fica no agente e quantas cópias ficam lá.' : 'Onde o backup é gerado no agente e quantas cópias ficam lá.' },
    { id: 'revisao', title: 'Revisão', hint: job ? 'Confira e salve as alterações.' : 'Confira tudo antes de criar o job.' },
  ]
  // mensagem de erro (ou '') das regras de cada etapa
  const sid = STEPS[Math.min(step, STEPS.length - 1)].id
  function check(i: StepId): string {
    if (i === 'ident') {
      if (f.name.trim().length < 2) return 'Dê um nome ao job (pelo menos 2 caracteres).'
      if (!f.agent_id) return 'Escolha o agente.'
    }
    if (i === 'origem') {
      if (f.kind === 'files' && f.paths.length === 0) return 'Selecione pelo menos uma pasta ou arquivo para salvar.'
      if (isGroup) { const m = stepsCheck(steps); if (m) return m }
      if (f.kind === 'mikrotik') { const m = mtCheck(mt); if (m) return m }
      if (f.kind === 'database' && db.mode === 'docker' && !db.container.trim()) return 'Escolha o contêiner do banco.'
      if (f.kind === 'database' && db.mode === 'network' && !db.host.trim()) return 'Informe o endereço do servidor de banco.'
    }
    if (i === 'agenda' && !f.cron.trim()) return 'Escolha quando o backup roda.'
    if (i === 'local') {
      const alone = isGroup ? steps.find((x) => !stepDest(x)) : undefined
      if (alone && Number(f.keep) === 0) return `A etapa "${alone.label.trim()}" não tem storage: o backup dela fica só no agente. Mantenha pelo menos 1 cópia local.`
      // job novo (ou que trocou de agente): a pasta local é escolhida no painel; jobs antigos podem continuar na pasta padrão
      const mustChoose = !job || job.agent_id !== Number(f.agent_id)
      if (!direct && mustChoose && agentHasDiskPicker(agentVersion) && noWriteAgent !== Number(f.agent_id) && !f.dest_subdir.startsWith('/')) return 'Escolha a pasta do backup local no agente.'
    }
    if (i === 'storage') {
      if (f.cloud_account_id && !f.cloud_keep && !f.cloud_keep_days) return 'Defina a retenção no destino: quantidade de cópias e/ou número de dias.'
      if (netAcc && accesses.length > 1 && !accessId) return 'Escolha o acesso ao storage que o job usa.'
      if (hasShare && !f.dest_share.trim()) return `Escolha o ${shareWord} onde o job grava.`
    }
    if (i === 'etapas' && isGroup) {
      for (const x of steps) {
        if (x.store.mode !== 'own') continue
        const m = locCheck(x.store, clouds)
        if (m) return `Storage da etapa "${x.label.trim()}": ${m}`
        const d = stepDest(x)
        if (x.kind === 'files' && f.format === 'dir' && d && CLOUDY.includes(d.type)) return `Etapa "${x.label.trim()}": nas nuvens, só o formato .tar.gz (o backup em pasta vai para storages de rede ou pasta local).`
      }
    }
    if (i === 'copias' && useCopies) { const m = copiesCheck(copies, clouds, copySteps); if (m) return m }
    return ''
  }
  function go(i: number) { setErr(''); setStep(i) }
  function next() {
    const m = check(sid)
    if (m) return setErr(m)
    setErr(''); setStep(step + 1); setReached(Math.max(reached, step + 1))
  }
  async function finish() {
    for (let i = 0; i < STEPS.length - 1; i++) { const m = check(STEPS[i].id); if (m) { setStep(i); setErr(m); return } }
    setErr(''); setBusy(true)
    const body: Record<string, unknown> = { name: f.name, agent_id: Number(f.agent_id), kind: f.kind, paths: f.paths, excludes: f.excludes, cron: f.cron, timezone: f.timezone, dest_subdir: f.dest_subdir, keep: Number(f.keep), enabled: f.enabled, backup_mode: inc ? 'incremental' : 'full', full_weekday: f.full_weekday }
    if (f.kind === 'files') body.format = asDir ? 'dir' : 'tar'
    if (isGroup) {
      delete body.paths; delete body.excludes
      body.steps = stepsPayload(steps, { backup_mode: inc ? 'incremental' : 'full', full_weekday: f.full_weekday, format: f.format === 'dir' ? 'dir' : 'tar' }).map((b, i) => {
        const x = steps[i]
        const st = x.store
        const d = stepDest(x)
        return { ...b, storage: st.mode === 'default' ? { own: false } : st.mode === 'none' || !d ? { own: true, cloud_account_id: 0 }
          : { own: true, cloud_account_id: st.cloud_account_id, cloud_folder: st.cloud_folder, cloud_keep: st.cloud_keep, cloud_keep_days: st.cloud_keep_days,
            cloud_direct: stepDirect(x), dest_access_id: accessOf(st, d), dest_share: st.dest_share, dest_base: st.dest_base } }
      })
    }
    if (f.cloud_account_id) Object.assign(body, { cloud_account_id: Number(f.cloud_account_id), cloud_folder: f.cloud_folder, cloud_keep: Number(f.cloud_keep), cloud_keep_days: Number(f.cloud_keep_days), cloud_direct: direct, dest_access_id: accessId, dest_share: f.dest_share, dest_base: f.dest_base })
    else Object.assign(body, { clear_cloud: true })
    body.copies = useCopies ? copiesPayload(copies, steps) : []
    if (f.kind === 'database') body.db = dbPayload(db)
    if (f.kind === 'mikrotik') body.mikrotik = mtPayload(mt)
    try {
      let id = job?.id
      if (job) await api('PATCH', `/api/jobs/${job.id}`, body)
      else id = (await api<{ id: number }>('POST', '/api/jobs', body)).id
      if (isAdmin && id && JSON.stringify(notify) !== notifyLoaded) {
        await api('PUT', `/api/jobs/${id}/notify`, { recipients: notify.off ? [] : notify.recipients.filter((r) => r.events.length > 0), attach_pdf: notify.attach_pdf, attach_logs: notify.attach_logs, apply_agent: notify.apply_agent })
      }
      onDone()
    }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  const sel = 'w-full rounded-lg border border-border bg-surface px-3 py-2'
  const cronLabel = describeSched(f.cron)
  const review: [string, ReactNode][] = [
    ['Nome', f.name], ['Agente', agentName], ['Tipo', isGroup ? `Várias etapas (${steps.length})` : f.kind === 'files' ? 'Pastas e arquivos' : f.kind === 'mikrotik' ? 'Roteador MikroTik' : `Banco de dados · ${ENGINE_LABEL[db.engine] ?? db.engine}`],
    isGroup
      ? ['Etapas', <ol className="list-decimal space-y-0.5 pl-5">{steps.map((x) => <li key={x.key}><b>{x.label}</b> <span className="font-normal text-muted">· {stepSummary(x, winAgent)}</span></li>)}</ol>]
    : f.kind === 'mikrotik'
      ? ['Roteador', `${mt.user}@${mt.host}:${mt.port || 22} · ${[mt.export && '.rsc', mt.export_sensitive && '.rsc com dados sensíveis', mt.binary && '.backup cifrado'].filter(Boolean).join(', ')}`]
      : [f.kind === 'files' ? 'O que salvar' : 'Banco', f.kind === 'files' ? f.paths.map((p) => showPath(p, winAgent)).join(', ') : dbWhere(db)],
    ...(f.kind === 'files' && f.excludes.length ? [['Fica de fora', f.excludes.map((p) => showPath(p, winAgent)).join(', ')] as [string, ReactNode]] : []),
    ['Agenda', `${cronLabel} · ${f.timezone}`], ['Tipo de backup', inc ? (asDir ? `Pasta completa ${fullDay(f.full_weekday)}; nos outros dias, o que não mudou é link físico para a pasta anterior` : `Full ${fullDay(f.full_weekday)}, incrementais nos outros dias`) : 'Completo (full) a cada execução'],
    ...(filesLike ? [['Formato', asDir ? 'Pasta com os arquivos abertos (sem compactar)' : 'Compactado (.tar.gz)'] as [string, ReactNode]] : []),
    ['Backup local', direct ? 'nenhum: gravado direto no storage' : `${f.dest_subdir.startsWith('/') ? f.dest_subdir : 'pasta padrão do agente'} · ${f.keep === 0 ? 'apagado após o envio' : `mantém ${f.keep} cópia(s)`}`],
    ['Storage', dest ? `${dest.name}${f.dest_share ? ` › ${f.dest_share}` : ''}${f.dest_base ? ` › ${f.dest_base}` : ''} · ${f.cloud_folder || 'pasta automática'} · ${retentionText(f.cloud_keep, f.cloud_keep_days, '', chains)}` : 'só a cópia local'],
    ...(isGroup && steps.some((x) => x.store.mode !== 'default') ? [['Storage das etapas', <ul className="space-y-0.5">{steps.map((x) => <li key={x.key}><b>{x.label}</b> <span className="font-normal text-muted">· {x.store.mode === 'default' ? `padrão (${dest?.name ?? 'só a cópia local'})` : x.store.mode === 'none' ? 'só a cópia local' : `${copyLabel(x.store, clouds)} · ${x.store.cloud_folder || 'pasta automática'} · ${retentionText(x.store.cloud_keep, x.store.cloud_keep_days, '', chains)}`}</span></li>)}</ul>] as [string, ReactNode]] : []),
    ...(useCopies ? [['Cópias', <ul className="space-y-0.5">{copies.map((c, i) => <li key={c.key}>{i + 1}. {copyLabel(c, clouds)} <span className="font-normal text-muted">· {c.cloud_folder || 'pasta automática'} · {retentionText(c.cloud_keep, c.cloud_keep_days, '', chains)}{isGroup ? ` · ${c.stepKeys.length ? c.stepKeys.map((k) => steps.find((x) => x.key === k)?.label).join(', ') : 'todas as etapas'}` : ''}</span></li>)}</ul>] as [string, ReactNode]] : []),
    ['Situação', f.enabled ? 'Ativo' : 'Pausado'],
  ]
  return (
    <Wizard steps={STEPS} current={step} maxReached={reached} onGo={go} onBack={() => go(step - 1)} onNext={next} onFinish={finish}
      finishLabel={job ? 'Salvar alterações' : 'Criar job'} busy={busy} err={err} freeJump={!!job}>
      {sid === 'ident' && (<>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label="Nome do job"><Input autoFocus value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></Field>
          <Field label="Agente">
            <select className={sel} value={f.agent_id} onChange={(e) => setF({ ...f, agent_id: Number(e.target.value), dest_subdir: job && job.agent_id === Number(e.target.value) ? job.dest_subdir : '' })}>
              {agents.map((a) => <option key={a.id} value={a.id}>{a.name}{a.online ? '' : ' (offline)'}</option>)}
            </select>
          </Field>
        </div>
        <div role="radiogroup" aria-label="O que salvar" className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
          {([['files', 'Pastas e arquivos', 'Qualquer pasta ou arquivo do agente, com exclusões.'], ['database', 'Banco de dados', winAgent ? 'SQL Server, MySQL, MariaDB, PostgreSQL ou MongoDB, com teste de restauração.' : 'MySQL, MariaDB, PostgreSQL ou MongoDB, com teste de restauração.'], ['mikrotik', 'Roteador MikroTik', 'Export .rsc e backup .backup do RouterOS, por SSH a partir do agente.'], ['group', 'Várias etapas', 'Arquivos, bancos (em contêiner ou na rede) e MikroTik no mesmo job, em sequência.']] as const).map(([k, t, d]) => (
            <button key={k} type="button" role="radio" aria-checked={f.kind === k} disabled={!!job && f.kind !== k} onClick={() => setF({ ...f, kind: k })}
              className={`rounded-xl border p-4 text-left transition disabled:cursor-not-allowed disabled:opacity-50 ${f.kind === k ? 'border-primary ring-2 ring-primary/30' : 'border-border hover:border-primary/50'}`}>
              <b className="block text-sm">{t}</b><span className="mt-0.5 block text-xs text-muted">{d}</span>
            </button>
          ))}
        </div>
        {job && <p className="text-xs text-muted">O tipo do job não pode ser alterado depois de criado.</p>}
        {winAgent && <p className="text-xs text-muted">Agente Windows: pastas e arquivos (com cópia de sombra, inclusive os abertos), bancos de dados instalados na máquina (SQL Server, MySQL, MariaDB, PostgreSQL, MongoDB) e roteadores MikroTik.</p>}
      </>)}
      {sid === 'origem' && (isGroup ? <StepsEditor steps={steps} setSteps={(v) => { setSteps(v); setErr('') }} agentId={Number(f.agent_id)} agentName={agentName} /> : f.kind === 'files' ? (<>
        <PathList agentId={Number(f.agent_id)} label="Pastas e arquivos a salvar" items={f.paths} empty="Nada selecionado ainda." pickLabel="Selecionar pastas e arquivos…"
          typeLabel="digitar um caminho" placeholder={winAgent ? 'C:\\Dados' : '/srv/dados'} onPick={() => setTree('paths')}
          onChange={(paths) => setF((v) => ({ ...v, paths, excludes: v.excludes.filter((e) => !isExactPath(e) || paths.some((p) => e.startsWith(p === '/' ? '/' : p + '/'))) }))}
          except={f.excludes.filter(isExactPath)} onExceptChange={(ex) => setF((v) => ({ ...v, excludes: [...v.excludes.filter((p) => !isExactPath(p)), ...ex] }))}
          hint="Os caminhos são os do agente. Na árvore, desmarque uma subpasta dentro de uma pasta marcada para deixá-la de fora." />
        <PathList agentId={Number(f.agent_id)} label="Padrões de exclusão (opcional)" items={f.excludes.filter((p) => !isExactPath(p))} empty="Nenhum padrão: só fica de fora o que foi desmarcado na árvore."
          typeLabel="Adicionar um padrão (ex.: *.tmp)" placeholder="*.log  ou  cache/"
          onChange={(pats) => setF((v) => ({ ...v, excludes: [...pats, ...v.excludes.filter(isExactPath)] }))}
          hint={<>Valem em todas as pastas do backup. <code>*.log</code>: arquivos por nome · <code>cache/</code>: pastas com esse nome, em qualquer lugar · <code>*/www/tmp/</code>: pastas por caminho. O <code>*</code> vale para qualquer coisa.</>} />
        {tree === 'paths' && (
          <TreePicker title={`O que salvar em ${agentName}`} intro="Marque as pastas e os arquivos. Marcar uma pasta inclui tudo o que há dentro dela; desmarque uma subpasta para deixá-la de fora." agentId={Number(f.agent_id)}
            roots={['/']} initial={f.paths} initialExcludes={f.excludes.filter(isExactPath)} confirmLabel="Usar a seleção" onClose={() => setTree(null)}
            onConfirm={(paths, ex) => { setF((v) => ({ ...v, paths, excludes: [...v.excludes.filter((p) => !isExactPath(p)), ...ex] })); setTree(null) }} />
        )}
      </>) : f.kind === 'mikrotik' ? <MikrotikSection mt={mt} setMt={(m) => { setMt(m); setErr('') }} agentId={Number(f.agent_id)} jobId={job?.id} /> : <DbSection db={db} setDb={setDb} agentId={Number(f.agent_id)} job={job} win={winAgent} />)}
      {sid === 'agenda' && (<>
        <ScheduleEditor cron={f.cron} onChange={(cron) => setF((v) => ({ ...v, cron }))} />
        <Field label="Fuso horário">
          <select className={sel} value={f.timezone} onChange={(e) => setF({ ...f, timezone: e.target.value })}>
            {zones.map((z) => <option key={z} value={z}>{z.replace(/_/g, ' ')}</option>)}
          </select>
        </Field>
        <div>
          <span className="mb-1.5 block text-sm font-medium">Tipo de backup</span>
          <div role="radiogroup" aria-label="Tipo de backup" className="grid gap-3 sm:grid-cols-2">
            <button type="button" role="radio" aria-checked={!inc} onClick={() => setF({ ...f, backup_mode: 'full' })}
              className={`rounded-xl border p-4 text-left transition ${!inc ? 'border-primary ring-2 ring-primary/30' : 'border-border hover:border-primary/60'}`}>
              <b className="block text-sm">Completo (full)</b><span className="mt-0.5 block text-xs text-muted">Cada execução gera um arquivo com tudo. Restauração simples, a partir de um único arquivo.</span>
            </button>
            <button type="button" role="radio" aria-checked={inc} disabled={!filesLike} onClick={() => setF({ ...f, backup_mode: 'incremental' })}
              className={`rounded-xl border p-4 text-left transition disabled:cursor-not-allowed disabled:opacity-60 ${inc ? 'border-primary ring-2 ring-primary/30' : 'border-border hover:border-primary/60'}`}>
              <b className="block text-sm">Full + incrementais</b>
              <span className="mt-0.5 block text-xs text-muted">{isGroup ? 'Vale para as etapas de pastas e arquivos (bancos e roteadores são sempre completos): um completo por semana e, nos outros dias, só o que mudou.' : f.kind === 'database' ? 'Bancos de dados são sempre completos: o dump é feito inteiro a cada execução.' : f.kind === 'mikrotik' ? 'Roteadores são sempre salvos por inteiro (a configuração é pequena).' : 'Um completo por semana e, nos outros dias, só o que mudou. Menos espaço e envios mais rápidos.'}</span>
            </button>
          </div>
          {inc && (
            <div className="mt-3 space-y-2 rounded-xl border border-border bg-bg p-4 text-sm">
              <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
              <span className="font-medium">Dia do backup full</span>
              {runDays === 'monthly' ? <span className="text-xs text-muted">não se aplica à agenda por dias do mês</span> : (
              <div role="radiogroup" aria-label="Dia do backup full" className="flex flex-wrap gap-1.5">
                {WEEKDAYS.map((d, i) => {
                  const off = !runDays.includes(i) // o job não roda neste dia: o full nunca cairia nele (0.0.82)
                  return (
                    <button key={d} type="button" role="radio" aria-checked={f.full_weekday === i} aria-label={off ? `${d} (o job não roda neste dia)` : d} disabled={off}
                      title={off ? 'O job não roda neste dia' : undefined} onClick={() => { setF({ ...f, full_weekday: i }); setMoved(null) }}
                      className={`h-9 min-w-11 rounded-lg border px-2 text-sm font-medium transition disabled:cursor-not-allowed disabled:opacity-35 ${f.full_weekday === i ? 'border-primary bg-primary text-primary-contrast' : 'border-border bg-surface hover:border-primary/60 disabled:hover:border-border'}`}>
                      {d.slice(0, 3).replace(/^./, (c) => c.toUpperCase())}
                    </button>
                  )
                })}
              </div>)}
              </div>
              {fullMoved && <div className="rounded-lg border border-accent/40 bg-accent/10 px-3 py-2 text-xs" role="status">{fullMoved}</div>}
              {runDays === 'monthly' ? <p className="text-xs text-muted">Com a agenda por dias do mês, não há um dia da semana fixo: a execução faz o full quando o último full tiver 7 dias ou mais (e na primeira vez); nas outras, só o que mudou. Na restauração, o Coruja aplica o full e os incrementais seguintes, em ordem.</p> : (
              <p className="text-xs text-muted">
                {f.format === 'dir' ? <>Em pasta: {fullDay(f.full_weekday)} a pasta é copiada inteira; nos outros dias, só os arquivos novos ou alterados são copiados, e o que não mudou
                vira um link físico para o arquivo da pasta anterior (sem ocupar espaço de novo). Cada pasta continua completa: dá para abrir qualquer uma sozinha. Se a pasta completa do dia marcado não rodar, o próximo backup a faz (a última terá 7 dias ou mais). Só os dias em que o job roda podem ser o dia dela.</> : <>Full {fullDay(f.full_weekday)}; nos outros dias, só os arquivos novos ou alterados (e a lista do que foi apagado). Se o full do dia marcado não rodar,
                o próximo backup faz o full (o último full terá 7 dias ou mais); mudar as origens ou exclusões também. Só os dias em que o job roda podem ser o dia do full. Na restauração, o Coruja aplica o full e os incrementais da semana, em ordem.</>}
              </p>)}
            </div>
          )}
        </div>
        <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={f.enabled} onChange={(e) => setF({ ...f, enabled: e.target.checked })} /> Job ativo (roda sozinho na agenda)</label>
      </>)}
      {sid === 'storage' && (<>
        <div className={netAcc ? 'grid grid-cols-1 gap-3 sm:grid-cols-2' : ''}>
          <Field label={isGroup ? 'Storage padrão das etapas' : 'Storage'} hint={clouds.length === 0 ? 'Nenhum storage cadastrado. Cadastre um na página Storages.' : isGroup ? 'Vale para as etapas no padrão; no próximo passo, cada etapa pode ir para outro storage.' : undefined}>
            <select className={sel} value={f.cloud_account_id} onChange={(e) => {
              const id = Number(e.target.value)
              const c = clouds.find((x) => x.id === id)
              const cloudy = !!c && ['gdrive', 'onedrive', 'dropbox'].includes(c.type)
              setF({ ...f, cloud_account_id: id, cloud_folder: '', dest_access_id: c?.accesses?.length === 1 ? c.accesses[0].id : 0, dest_share: '', dest_base: '', cloud_direct: !!c && !cloudy && f.format === 'dir', format: cloudy ? 'tar' : f.format, keep: id ? (f.keep === 7 ? 0 : f.keep) : (f.keep || 3) })
            }}>
              <option value={0}>Nenhum: só a cópia local no agente</option>
              {clouds.map((c) => <option key={c.id} value={c.id}>{c.name} ({CLOUD_LABEL[c.type]})</option>)}
            </select>
          </Field>
          {netAcc && accesses.length > 1 && (
            <Field label="Acesso" hint="Usuário do equipamento com que o job grava.">
              <select className={sel} value={f.dest_access_id} onChange={(e) => setF({ ...f, dest_access_id: Number(e.target.value), dest_share: '', cloud_folder: '' })}>
                <option value={0}>Escolha o acesso…</option>
                {accesses.map((x) => <option key={x.id} value={x.id}>{x.label} ({x.summary})</option>)}
              </select>
            </Field>
          )}
          {netAcc && accesses.length === 1 && (
            <div className="text-sm">
              <span className="mb-1 block font-medium">Acesso</span>
              <div className="truncate rounded-lg border border-border bg-bg px-3 py-2" title={`${accesses[0].label} (${accesses[0].summary})`}><b>{accesses[0].label}</b> <span className="text-muted">({accesses[0].summary})</span></div>
            </div>
          )}
        </div>
        {netAcc && (dest?.type === 'sftp' || dest?.type === 'ftp' || !!f.dest_base) && (
          <Field label="Pasta base (opcional)" hint={dest?.type === 'sftp' ? 'Dentro da pasta do acesso (ou da pasta do usuário, se o acesso não tiver pasta); comece com / para caminho absoluto. A pasta do job fica dentro dela.' : dest?.type === 'ftp' ? 'Pasta dentro do servidor; a pasta do job fica dentro dela.' : `Pasta dentro do ${shareWord}, vinda do storage antigo; a pasta do job fica dentro dela.`}>
            <Input className="font-mono" value={f.dest_base} onChange={(e) => setF({ ...f, dest_base: e.target.value, cloud_folder: '' })} placeholder="backups" />
          </Field>
        )}
        {f.cloud_account_id !== 0 && (<>
          <div className={hasShare ? 'grid grid-cols-1 gap-3 sm:grid-cols-2' : ''}>
            {hasShare && dest && (
              <ShareField key={`${dest.id}-${accessId}`} kind={dest.type as 'smb' | 'nfs' | 's3'} agentId={Number(f.agent_id)} value={f.dest_share}
                disabledReason={!accessId ? 'Escolha o acesso primeiro.' : undefined}
                load={async () => (await api<{ shares?: string[] }>('GET', `/api/clouds/${dest.id}/shares?agent_id=${f.agent_id}&access_id=${accessId}`)).shares ?? []}
                onChange={(dest_share) => setF((v) => ({ ...v, dest_share, cloud_folder: v.dest_share === dest_share ? v.cloud_folder : '' }))} />
            )}
            <FolderField key={`${f.cloud_account_id}-${accessId}-${f.dest_share}-${f.dest_base}`} label={dest?.type === 'nfs' ? 'Pasta na exportação' : dest?.type === 'smb' ? 'Pasta no compartilhamento' : dest?.type === 's3' ? 'Pasta no bucket' : 'Pasta no storage'} hint="Automática = Coruja Backup/<agente>/<job>." value={f.cloud_folder} autoText="(automática)"
              disabledReason={hasShare && !f.dest_share.trim() ? `Escolha o ${shareWord} primeiro.` : netAcc && !accessId ? 'Escolha o acesso primeiro.' : undefined}
              onChange={(cloud_folder) => setF((v) => ({ ...v, cloud_folder }))}
              picker={{ title: `Pasta em ${dest?.name ?? 'storage'}`, rootLabel: dest?.name ?? 'Storage',
                intro: dest?.type === 'gdrive' ? 'Por segurança, o Google Drive só mostra ao Coruja Backup as pastas criadas por ele.'
                  : dest?.type === 'dropbox' ? 'No Dropbox, o Coruja Backup só enxerga a própria pasta, em Aplicativos.'
                  : destIsCloud ? 'Pastas da sua conta.' : `Pastas do storage, consultadas pelo agente ${agentName}.`,
                load: async (path) => (await api<{ folders: string[] }>('GET', `/api/clouds/${f.cloud_account_id}/folders?agent_id=${f.agent_id}&access_id=${accessId}&share=${encodeURIComponent(f.dest_share)}&base=${encodeURIComponent(f.dest_base)}&path=${encodeURIComponent(path)}`)).folders }} />
          </div>
          {dest && !destIsCloud && (
            <WriteTest key={`${dest.id}-${accessId}-${f.dest_share}-${f.dest_base}-${f.cloud_folder}-${f.agent_id}-${f.name}`}
              accountId={dest.id} storageName={dest.name} body={{ agent_id: Number(f.agent_id), access_id: accessId, share: f.dest_share, base: f.dest_base, folder: f.cloud_folder, job_name: f.name }}
              blocked={!Number(f.agent_id) ? 'Escolha o agente do job primeiro.' : netAcc && !accessId ? 'Escolha o acesso primeiro.' : hasShare && !f.dest_share.trim() ? `Escolha o ${shareWord} primeiro.` : !f.cloud_folder && !f.name.trim() ? 'Dê um nome ao job (a pasta automática usa o nome dele) ou escolha a pasta.' : ''} />
          )}
          {!destIsCloud && !asDir && (
            <div>
              <span className="mb-1.5 block text-sm font-medium">Como gravar</span>
              <div role="radiogroup" aria-label="Como gravar no storage" className="grid gap-2 sm:grid-cols-2">
                <button type="button" role="radio" aria-checked={!f.cloud_direct} onClick={() => setF({ ...f, cloud_direct: false, keep: f.keep || 3 })}
                  className={`rounded-xl border px-3 py-2.5 text-left transition ${!f.cloud_direct ? 'border-primary bg-primary/5 ring-1 ring-primary/30' : 'border-border hover:border-primary/50'}`}>
                  <b className="block text-sm">Gerar no agente e depois enviar</b><span className="mt-0.5 block text-xs text-muted">Cópias no agente (etapa Cópia local) restauram mais rápido.</span>
                </button>
                <button type="button" role="radio" aria-checked={f.cloud_direct} onClick={() => setF({ ...f, cloud_direct: true })}
                  className={`rounded-xl border px-3 py-2.5 text-left transition ${f.cloud_direct ? 'border-primary bg-primary/5 ring-1 ring-primary/30' : 'border-border hover:border-primary/50'}`}>
                  <b className="block text-sm">Gravar direto no storage</b><span className="mt-0.5 block text-xs text-muted">Sem arquivo no agente: ideal quando falta espaço.</span>
                </button>
              </div>
            </div>
          )}
          <div>
            <span className="mb-1.5 block text-sm font-medium">Por quanto tempo guardar no storage</span>
            <div role="radiogroup" aria-label="Retenção no storage" className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <Choice on={f.cloud_keep > 0 && !f.cloud_keep_days} onClick={() => setF({ ...f, cloud_keep: f.cloud_keep || 7, cloud_keep_days: 0 })}>
                As últimas <Count value={f.cloud_keep || 7} min={1} max={3650} onChange={(n) => setF({ ...f, cloud_keep: n, cloud_keep_days: 0 })} unit={chains ? 'semanas' : asDir ? 'pastas' : 'cópias'} />
              </Choice>
              <Choice on={!f.cloud_keep && f.cloud_keep_days > 0} onClick={() => setF({ ...f, cloud_keep: 0, cloud_keep_days: f.cloud_keep_days || 30 })}>
                Tudo dos últimos <Count value={f.cloud_keep_days || 30} min={1} max={3650} onChange={(n) => setF({ ...f, cloud_keep: 0, cloud_keep_days: n })} unit="dias" />
              </Choice>
              <Choice className="sm:col-span-2" on={f.cloud_keep > 0 && f.cloud_keep_days > 0} onClick={() => setF({ ...f, cloud_keep: f.cloud_keep || 7, cloud_keep_days: f.cloud_keep_days || 30 })}>
                No máximo <Count value={f.cloud_keep || 7} min={1} max={3650} onChange={(n) => setF({ ...f, cloud_keep: n, cloud_keep_days: f.cloud_keep_days || 30 })} unit={chains ? 'semanas' : asDir ? 'pastas' : 'cópias'} />
                {' '}e nenhuma com mais de <Count value={f.cloud_keep_days || 30} min={1} max={3650} onChange={(n) => setF({ ...f, cloud_keep: f.cloud_keep || 7, cloud_keep_days: n })} unit="dias" />
              </Choice>
            </div>
            <p className="mt-2 rounded-lg bg-bg px-3 py-2 text-sm"><b>Resumo:</b> {retentionText(f.cloud_keep, f.cloud_keep_days, dest?.name ?? 'storage', chains)} {chains ? 'A semana mais recente nunca é apagada.' : 'A cópia mais recente nunca é apagada.'} A limpeza só roda depois do envio conferido.</p>
          </div>
        </>)}
      </>)}
      {sid === 'etapas' && <StepStorages steps={steps} setSteps={setSteps} clouds={clouds} agentId={Number(f.agent_id)} agentName={agentName} defaultName={dest?.name ?? ''} unit={chains ? 'semanas' : 'cópias'} />}
      {sid === 'copias' && <CopiesEditor copies={copies} setCopies={setCopies} clouds={clouds} agentId={Number(f.agent_id)} agentName={agentName}
        primaryId={Number(f.cloud_account_id)} blocked={copiesBlocked} chains={chains} steps={isGroup ? copySteps : undefined} />}
      {sid === 'local' && (<>
        {filesLike && (
          <div>
            <span className="mb-1.5 block text-sm font-medium">Formato do backup</span>
            <div role="radiogroup" aria-label="Formato do backup" className="grid gap-3 sm:grid-cols-2">
              <button type="button" role="radio" aria-checked={!asDir} onClick={() => setF({ ...f, format: 'tar' })}
                className={`rounded-xl border p-4 text-left transition ${!asDir ? 'border-primary ring-2 ring-primary/30' : 'border-border hover:border-primary/60'}`}>
                <b className="block text-sm">Compactado (.tar.gz)</b><span className="mt-0.5 block text-xs text-muted">Um arquivo por execução, menor e fácil de mover. Vale para qualquer storage, inclusive as nuvens.</span>
              </button>
              <button type="button" role="radio" aria-checked={asDir} disabled={destIsCloud} onClick={() => setF({ ...f, format: 'dir', cloud_direct: !!dest || f.cloud_direct })}
                className={`rounded-xl border p-4 text-left transition disabled:cursor-not-allowed disabled:opacity-60 ${asDir ? 'border-primary ring-2 ring-primary/30' : 'border-border hover:border-primary/60'}`}>
                <b className="block text-sm">Pasta com os arquivos abertos</b>
                <span className="mt-0.5 block text-xs text-muted">{destIsCloud ? 'Nas nuvens, só o formato .tar.gz.' : 'Cada execução vira uma pasta com os arquivos como estão: dá para abrir e copiar sem o Coruja. Ocupa mais espaço (sem compactação).'}</span>
              </button>
            </div>
            {asDir && (
              <p className="mt-2 rounded-lg bg-bg px-3 py-2 text-xs text-muted">
                A pasta é gravada com nome provisório e só vale quando todos os arquivos foram conferidos. Dono, permissões e links simbólicos ficam também no catálogo dentro da pasta, e a restauração pelo Coruja os recria.
                {inc && (noLinks ? <b className="text-accent"> Este storage ({CLOUD_LABEL[dest!.type]}) não tem links físicos: cada pasta será uma cópia completa, ocupando o espaço inteiro a cada execução.</b>
                  : ' Nos incrementais, o que não mudou vira link físico para a pasta anterior.')}
              </p>
            )}
          </div>
        )}
        {direct ? (
          <div className="flex items-start gap-3 rounded-xl border border-primary/40 bg-primary/5 p-4 text-sm">
            <span className="mt-0.5 text-primary"><Icon name="destinos" /></span>
            <div><b>Gravação direta no storage.</b> Nada fica guardado no agente: {asDir ? `os arquivos são gravados em ${dest?.name} e cada um é conferido lá antes de valer.` : `o arquivo é gravado em ${dest?.name}, relido e conferido lá antes de valer.`}
              {f.kind === 'database' && ' O dump do banco ainda passa por uma pasta temporária do agente, apagada ao final.'}</div>
          </div>
        ) : (<>
        <LocalDirField key={f.agent_id} agentId={Number(f.agent_id)} agentName={agentName} agentVersion={agentVersion} value={f.dest_subdir}
          onChange={(dest_subdir) => setF((v) => ({ ...v, dest_subdir }))} onUnavailable={() => setNoWriteAgent(Number(f.agent_id))} />
        <div>
          <span className="mb-1.5 block text-sm font-medium">Cópias no agente</span>
          <div role="radiogroup" aria-label="Cópias no agente" className="space-y-2">
            <Choice on={f.keep > 0} onClick={() => f.keep === 0 && setF({ ...f, keep: 3 })}>
              Manter as últimas <Count value={f.keep || 3} min={1} max={365} onChange={(keep) => setF({ ...f, keep })} unit={chains ? 'semanas' : asDir ? 'pastas' : 'cópias'} /> no agente{chains && <span className="text-muted"> (cada semana: o full e os incrementais dela)</span>}
            </Choice>
            {f.cloud_account_id !== 0 && !asDir && (
              <Choice on={f.keep === 0} onClick={() => setF({ ...f, keep: 0 })}>Não guardar no agente: apagar a cópia local depois que o storage{useCopies ? ' e todas as cópias confirmarem' : ' confirmar'} o envio</Choice>
            )}
          </div>
        </div>
        </>)}
      </>)}
      {sid === 'revisao' && (<>
        <dl className="divide-y divide-border rounded-xl border border-border text-sm">
          {review.map(([k, v]) => (
            <div key={k} className="grid gap-1 px-4 py-2.5 sm:grid-cols-[10rem_1fr]">
              <dt className="text-muted">{k}</dt><dd className="break-words font-medium">{v}</dd>
            </div>
          ))}
        </dl>
        {isAdmin && (
          <fieldset className="space-y-3 rounded-xl border border-border p-4">
            <legend className="px-1 text-sm font-medium">Avisos de cada execução</legend>
            <div role="radiogroup" aria-label="Avisos de cada execução" className="grid gap-2 sm:grid-cols-2">
              {([[false, 'Avisar', 'Os destinatários marcados abaixo, cada um com o que recebe.'], [true, 'Não avisar', 'Sem aviso a cada execução (o job continua nos resumos dos responsáveis).']] as const).map(([k, t, d]) => (
                <button key={t} type="button" role="radio" aria-checked={notify.off === k} onClick={() => setNotify({ ...notify, off: k })}
                  className={`rounded-xl border px-3 py-2.5 text-left transition ${notify.off === k ? 'border-primary bg-primary/5 ring-1 ring-primary/30' : 'border-border hover:border-primary/50'}`}>
                  <b className="block text-sm">{t}</b><span className="mt-0.5 block text-xs text-muted">{d}</span>
                </button>
              ))}
            </div>
            {!notify.off && (<>
              <JobRecipients lists={lists.filter((c) => !c.team_id || c.team_id === agents.find((a) => a.id === f.agent_id)?.team_id)} value={notify.recipients} onChange={(recipients) => setNotify({ ...notify, recipients })} />
              {notify.recipients.length === 0 && <p className="rounded-lg border border-accent/40 bg-accent/10 px-3 py-2 text-sm">Nenhum destinatário marcado: <b>ninguém será avisado</b> das execuções deste job.</p>}
              {notify.recipients.some((r) => r.events.length === 0) && <p className="text-xs text-danger">Marque falhas, avisos e/ou sucessos para cada destinatário (sem nenhum, ele sai do job).</p>}
              <div className="flex flex-wrap gap-x-6 gap-y-2 text-sm">
                <label className="flex items-center gap-2"><input type="checkbox" checked={notify.attach_pdf} onChange={(e) => setNotify({ ...notify, attach_pdf: e.target.checked })} />Anexar o relatório em PDF</label>
                <label className="flex items-center gap-2"><input type="checkbox" checked={notify.attach_logs} onChange={(e) => setNotify({ ...notify, attach_logs: e.target.checked })} />Anexar o log da execução</label>
              </div>
            </>)}
            {f.agent_id && (
              <label className="flex items-start gap-2 text-sm">
                <input type="checkbox" className="mt-1" checked={notify.apply_agent} onChange={(e) => setNotify({ ...notify, apply_agent: e.target.checked })} />
                <span>Aplicar estes avisos a <b>todos os jobs do agente {agentName}</b><span className="block text-xs text-muted">Os outros jobs dele passam a avisar exatamente como este, ao salvar.</span></span>
              </label>
            )}
          </fieldset>
        )}
      </>)}
    </Wizard>
  )
}

// ---------------------------------------------------------------- jobs com várias etapas

type StepKind = 'files' | 'database' | 'mikrotik'
type StepId = 'ident' | 'origem' | 'agenda' | 'storage' | 'etapas' | 'copias' | 'local' | 'revisao'
/** Storage de uma etapa (0.0.58): o padrão do job, o próprio ou nenhum (só a cópia local). */
type StepStore = StoreLoc & { mode: 'default' | 'own' | 'none' }
const blankStore = (): StepStore => ({ mode: 'default', cloud_account_id: 0, cloud_folder: '', cloud_keep: 7, cloud_keep_days: 0, dest_access_id: 0, dest_share: '', dest_base: '' })
type StepState = { key: string; id?: number; label: string; kind: StepKind; paths: string[]; excludes: string[]; db: DbState; mt: ReturnType<typeof mtInitial>; job: Job | null; open: boolean; store: StepStore }

const STEP_KIND: Record<StepKind, { label: string; icon: IconName }> = {
  files: { label: 'Pastas e arquivos', icon: 'jobs' }, database: { label: 'Banco de dados', icon: 'destinos' }, mikrotik: { label: 'MikroTik', icon: 'agentes' },
}

function dbInitial(job: Job | null): DbState {
  return {
    engine: job?.db?.engine ?? 'mysql', mode: job?.db?.mode ?? 'docker', container: job?.db?.container ?? '', host: job?.db?.host ?? '', port: job?.db?.port ?? 0,
    user: job?.db?.user ?? '', password: '', auth_db: job?.db?.auth_db ?? '', databases: (job?.db?.databases ?? []).join('\n'), exclude_databases: (job?.db?.exclude_databases ?? []).join('\n'),
    ssl_skip_verify: job?.db?.ssl_skip_verify ?? false, restore_test: job?.db?.restore_test ?? 'full', restore_image: job?.db?.restore_image ?? '',
  }
}

function stepsInitial(children: Job[]): StepState[] {
  return children.map((c) => ({ key: `s${c.id}`, id: c.id, label: c.step_label || c.name, kind: c.kind as StepKind, paths: c.paths ?? [], excludes: c.excludes ?? [],
    db: dbInitial(c), mt: mtInitial(c.mikrotik), job: c, open: false,
    store: !c.own_storage ? blankStore() : !c.cloud_account_id ? { ...blankStore(), mode: 'none' }
      : { mode: 'own', cloud_account_id: c.cloud_account_id, cloud_folder: c.cloud_folder, cloud_keep: c.cloud_keep, cloud_keep_days: c.cloud_keep_days, dest_access_id: c.dest_access_id ?? 0, dest_share: c.dest_share ?? '', dest_base: c.dest_base ?? '' } }))
}

function stepSummary(s: StepState, win = false): string {
  if (s.kind === 'files') return s.paths.length ? s.paths.map((p) => showPath(p, win)).join(', ') : 'nada selecionado'
  if (s.kind === 'database') return `${ENGINE_LABEL[s.db.engine] ?? s.db.engine} · ${dbWhere(s.db)}`
  return `${s.mt.host || '?'}:${s.mt.port || 22}`
}

function stepsCheck(steps: StepState[]): string {
  if (steps.length === 0) return 'Inclua pelo menos uma etapa.'
  const seen = new Set<string>()
  for (const [i, s] of steps.entries()) {
    const n = `Etapa ${i + 1}${s.label.trim() ? ` (${s.label.trim()})` : ''}`
    if (!s.label.trim()) return `${n}: dê um nome à etapa.`
    if (seen.has(s.label.trim().toLowerCase())) return `Há duas etapas chamadas "${s.label.trim()}".`
    seen.add(s.label.trim().toLowerCase())
    if (s.kind === 'files' && s.paths.length === 0) return `${n}: selecione pelo menos uma pasta ou arquivo.`
    if (s.kind === 'database' && s.db.mode === 'docker' && !s.db.container.trim()) return `${n}: escolha o contêiner do banco.`
    if (s.kind === 'database' && s.db.mode === 'network' && !s.db.host.trim()) return `${n}: informe o endereço do servidor de banco.`
    if (s.kind === 'mikrotik') { const m = mtCheck(s.mt); if (m) return `${n}: ${m}` }
  }
  return ''
}

function stepsPayload(steps: StepState[], files: { backup_mode: string; full_weekday: number; format: string }) {
  return steps.map((s) => {
    const b: Record<string, unknown> = { label: s.label.trim(), kind: s.kind }
    if (s.id) b.id = s.id
    if (s.kind === 'files') Object.assign(b, { paths: s.paths, excludes: s.excludes, ...files })
    if (s.kind === 'database') b.db = dbPayload(s.db)
    if (s.kind === 'mikrotik') b.mikrotik = mtPayload(s.mt)
    return b
  })
}

/** Etapas de um job com várias etapas: cada uma com o seu editor (os mesmos dos jobs simples), em ordem. */
function StepsEditor({ steps, setSteps, agentId, agentName }: { steps: StepState[]; setSteps: (s: StepState[]) => void; agentId: number; agentName: string }) {
  const [tree, setTree] = useState<string | null>(null)
  const isExactPath = (p: string) => p.startsWith('/') && !/[*?]/.test(p)
  const upd = (key: string, p: Partial<StepState>) => setSteps(steps.map((s) => (s.key === key ? { ...s, ...p } : s)))
  const move = (i: number, d: number) => { const n = [...steps]; const [x] = n.splice(i, 1); n.splice(i + d, 0, x); setSteps(n) }
  function add(kind: StepKind) {
    const base = kind === 'files' ? 'Arquivos' : kind === 'database' ? 'Banco' : 'MikroTik'
    let label = base
    for (let n = 2; steps.some((s) => s.label.trim().toLowerCase() === label.toLowerCase()); n++) label = `${base} ${n}`
    setSteps([...steps.map((s) => ({ ...s, open: false })), { key: `n${Date.now()}`, label, kind, paths: [], excludes: [], db: dbInitial(null), mt: mtInitial(null), job: null, open: true, store: blankStore() }])
  }
  const cur = steps.find((s) => s.key === tree)
  const win = isWinAgent(agentId)
  return (
    <div className="space-y-3">
      {steps.length === 0 && <p className="rounded-xl border border-dashed border-border p-6 text-center text-sm text-muted">Nenhuma etapa ainda. Adicione abaixo o que este job salva.</p>}
      {steps.map((s, i) => (
        <div key={s.key} className={`rounded-xl border bg-surface ${s.open ? 'border-primary/60' : 'border-border'}`}>
          <div className="flex flex-wrap items-center gap-2 p-3">
            <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-primary/10 text-xs font-semibold text-primary">{i + 1}</span>
            <span className="text-muted"><Icon name={STEP_KIND[s.kind].icon} size={16} /></span>
            <span className="w-44 shrink-0 sm:w-52"><Input aria-label={`Nome da etapa ${i + 1}`} className="h-9" maxLength={40} value={s.label} onChange={(e) => upd(s.key, { label: e.target.value })} /></span>
            <span className="text-xs text-muted">{STEP_KIND[s.kind].label}</span>
            <span className="min-w-0 flex-1 truncate text-xs text-muted" title={stepSummary(s, win)}>{!s.open && stepSummary(s, win)}</span>
            <span className="flex items-center gap-0.5">
              <IconButton icon="subir" label="Mover para cima" disabled={i === 0} onClick={() => move(i, -1)} />
              <IconButton icon="descer" label="Mover para baixo" disabled={i === steps.length - 1} onClick={() => move(i, 1)} />
              <IconButton icon="editar" label={s.open ? 'Fechar' : 'Editar a etapa'} onClick={() => upd(s.key, { open: !s.open })} />
              <IconButton icon="excluir" tone="danger" label="Remover a etapa" onClick={async () => {
                if (s.id && !(await confirmar({ title: `Remover a etapa "${s.label}"?`, message: 'Ao salvar o job, o histórico desta etapa também é apagado. Os arquivos de backup já gerados não são apagados.', danger: true, confirmLabel: 'Remover' }))) return
                setSteps(steps.filter((x) => x.key !== s.key))
              }} />
            </span>
          </div>
          {s.open && (
            <div className="space-y-4 border-t border-border p-4">
              {s.kind === 'files' && (<>
                <PathList agentId={agentId} label="Pastas e arquivos a salvar" items={s.paths} empty="Nada selecionado ainda." pickLabel="Selecionar pastas e arquivos…"
                  typeLabel="digitar um caminho" placeholder={win ? 'C:\\Dados' : '/srv/dados'} onPick={() => setTree(s.key)}
                  onChange={(paths) => upd(s.key, { paths, excludes: s.excludes.filter((e) => !isExactPath(e) || paths.some((p) => e.startsWith(p === '/' ? '/' : p + '/'))) })}
                  except={s.excludes.filter(isExactPath)} onExceptChange={(ex) => upd(s.key, { excludes: [...s.excludes.filter((p) => !isExactPath(p)), ...ex] })}
                  hint="Os caminhos são os do agente. Na árvore, desmarque uma subpasta dentro de uma pasta marcada para deixá-la de fora." />
                <PathList agentId={agentId} label="Padrões de exclusão (opcional)" items={s.excludes.filter((p) => !isExactPath(p))} empty="Nenhum padrão."
                  typeLabel="Adicionar um padrão (ex.: *.tmp)" placeholder="*.log  ou  cache/"
                  onChange={(pats) => upd(s.key, { excludes: [...pats, ...s.excludes.filter(isExactPath)] })}
                  hint={<><code>*.log</code>: arquivos por nome · <code>cache/</code>: pastas com esse nome, em qualquer lugar.</>} />
              </>)}
              {s.kind === 'database' && <DbSection db={s.db} setDb={(db) => upd(s.key, { db })} agentId={agentId} job={s.job} win={win} />}
              {s.kind === 'mikrotik' && <MikrotikSection mt={s.mt} setMt={(mt) => upd(s.key, { mt })} agentId={agentId} jobId={s.job?.id} />}
            </div>
          )}
        </div>
      ))}
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-sm font-medium">Adicionar etapa:</span>
        {(Object.keys(STEP_KIND) as StepKind[]).map((k) => <Button key={k} type="button" variant="ghost" onClick={() => add(k)}><Icon name="mais" size={16} />{STEP_KIND[k].label}</Button>)}
      </div>
      <p className="text-xs text-muted">As etapas rodam em sequência, cada uma com o seu arquivo de backup e o seu histórico; a agenda, o storage e a retenção são os do job. Se uma etapa falhar, as outras continuam. Bancos em contêiner usam o acesso ao Docker do agente {agentName}; na rede, o agente precisa alcançar o servidor do banco.</p>
      {tree && cur && (
        <TreePicker title={`O que salvar em ${agentName} (${cur.label})`} intro="Marque as pastas e os arquivos. Marcar uma pasta inclui tudo o que há dentro dela; desmarque uma subpasta para deixá-la de fora." agentId={agentId}
          roots={['/']} initial={cur.paths} initialExcludes={cur.excludes.filter(isExactPath)} confirmLabel="Usar a seleção" onClose={() => setTree(null)}
          onConfirm={(paths, ex) => { upd(cur.key, { paths, excludes: [...cur.excludes.filter((p) => !isExactPath(p)), ...ex] }); setTree(null) }} />
      )}
    </div>
  )
}

/** dbWhere: onde está o banco, para os resumos. */
function dbWhere(d: { mode: string; container: string; host: string; port: number }): string {
  if (d.mode === 'docker') return `contêiner ${d.container || '?'}`
  if (d.mode === 'local') return `nesta máquina, instância ${d.host.trim() || 'padrão'}${d.port ? ` (porta ${d.port})` : ''}`
  return `${d.host || '?'}${d.port ? ':' + d.port : ''} (rede)`
}

function dbPayload(d: { [k: string]: any }) {
  const lines = (s: string) => s.split('\n').map((x) => x.trim()).filter(Boolean)
  return { engine: d.engine, mode: d.mode, container: d.container, host: d.host, port: Number(d.port) || 0, user: d.user, password: d.password, auth_db: d.auth_db,
    databases: lines(d.databases), exclude_databases: lines(d.exclude_databases), ssl_skip_verify: d.ssl_skip_verify, restore_test: d.restore_test, restore_image: d.restore_image }
}

type DbState = { engine: string; mode: string; container: string; host: string; port: number; user: string; password: string; auth_db: string; databases: string; exclude_databases: string; ssl_skip_verify: boolean; restore_test: string; restore_image: string }

function DbSection({ db, setDb, agentId, job, win }: { db: DbState; setDb: (d: DbState) => void; agentId: number; job: Job | null; win: boolean }) {
  const [containers, setContainers] = useState<ContainerInfo[] | null>(null)
  const [note, setNote] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const sel = 'w-full rounded-lg border border-border bg-surface px-3 py-2'
  const upd = (p: Partial<DbState>) => setDb({ ...db, ...p })
  // agente Windows (0.0.92): sem Docker; os bancos da máquina vão pelo modo rede em localhost, o SQL Server pelo modo local
  const modeFor = (engine: string) => (engine === 'sqlserver' ? 'local' : win ? 'network' : db.mode === 'local' ? 'docker' : db.mode)
  useEffect(() => {
    const m = modeFor(db.engine)
    if (m !== db.mode) setDb({ ...db, mode: m, host: m === 'network' && win && !db.host ? 'localhost' : m === 'local' ? '' : db.host, container: '' })
  }, [win, db.engine]) // eslint-disable-line react-hooks/exhaustive-deps
  const mssql = db.engine === 'sqlserver'
  const engines = Object.entries(ENGINE_LABEL).filter(([k]) => win || k !== 'sqlserver')

  async function loadContainers() {
    setErr(''); setBusy(true)
    try { const r = await api<{ containers: ContainerInfo[] }>('GET', `/api/agents/${agentId}/containers`); setContainers(r.containers) }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  async function test() {
    setErr(''); setNote(''); setBusy(true)
    try {
      const r = await api<{ databases: string[]; version: string; where: string; user: string; instances?: string[] }>('POST', `/api/agents/${agentId}/db-test`, { db: dbPayload(db), job_id: job?.id ?? 0 })
      const who = mssql && !r.user ? 'login do Windows, conta do agente' : `usuário ${r.user || '—'}`
      const inst = r.instances?.length ? ` Instâncias nesta máquina: ${r.instances.join(', ')}.` : ''
      setNote(`Conexão ok em ${r.where} (${who}, versão ${r.version}). Bancos que serão salvos: ${r.databases.join(', ') || 'nenhum'}.${inst}`)
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  const isDocker = db.mode === 'docker'
  return (
    <fieldset className="space-y-3 rounded-lg border border-border p-3">
      <legend className="px-1 text-sm font-medium">Banco de dados</legend>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="Tipo de banco">
          <select className={sel} value={db.engine} onChange={(e) => upd({ engine: e.target.value, port: 0 })}>
            {engines.map(([k, v]) => <option key={k} value={k}>{v}</option>)}
          </select>
        </Field>
        {mssql ? (
          <Field label="Como o agente acessa" hint="Backup nativo do SQL Server (cópia avulsa, sem mexer na sequência de backups que a instância já tenha), conferido pelo próprio SQL Server.">
            <div className="rounded-lg border border-border bg-bg px-3 py-2 text-sm text-muted">Instância nesta máquina</div>
          </Field>
        ) : win ? (
          <Field label="Como o agente acessa" hint="Usa os programas do banco instalados nesta máquina (mysqldump, pg_dump...), achados sozinhos nas pastas de instalação.">
            <div className="rounded-lg border border-border bg-bg px-3 py-2 text-sm text-muted">Pela rede (localhost para o banco desta máquina)</div>
          </Field>
        ) : (
          <Field label="Como o agente acessa" hint={isDocker ? 'Recomendado: executa o dump dentro do contêiner (usa as ferramentas na versão certa).' : 'Usa as ferramentas de cliente do agente; o servidor de banco precisa estar acessível pela rede.'}>
            <select className={sel} value={db.mode} onChange={(e) => upd({ mode: e.target.value })}>
              <option value="docker">Contêiner Docker (via docker.sock)</option>
              <option value="network">Rede (host e porta)</option>
            </select>
          </Field>
        )}
      </div>
      {mssql ? (
        <div className="grid gap-3 sm:grid-cols-3">
          <div className="sm:col-span-2"><Field label="Instância" hint="Vazio = a instância padrão (MSSQLSERVER). O Testar conexão mostra as instâncias desta máquina."><Input value={db.host} onChange={(e) => upd({ host: e.target.value })} placeholder="SQLEXPRESS" /></Field></div>
          <Field label="Porta TCP (opcional)" hint="Vazio = memória compartilhada (recomendado)."><Input type="number" min={0} max={65535} value={db.port || ''} onChange={(e) => upd({ port: Number(e.target.value) })} /></Field>
        </div>
      ) : isDocker ? (
        <Field label="Contêiner do banco" hint="Precisa do /var/run/docker.sock montado no agente.">
          <div className="flex gap-2">
            {containers ? (
              <select className={sel} value={db.container} onChange={(e) => { const c = containers.find((x) => x.name === e.target.value); upd({ container: e.target.value, engine: c?.engine || db.engine }) }}>
                <option value="">Selecione…</option>
                {containers.map((c) => <option key={c.name} value={c.name}>{c.name} — {c.image}{c.engine ? ` (${ENGINE_LABEL[c.engine]})` : ''}</option>)}
              </select>
            ) : <Input value={db.container} onChange={(e) => upd({ container: e.target.value })} placeholder="nome do contêiner" />}
            <Button type="button" variant="ghost" onClick={loadContainers} disabled={busy} className="whitespace-nowrap">Buscar no agente</Button>
          </div>
        </Field>
      ) : (
        <div className="grid gap-3 sm:grid-cols-3">
          <div className="sm:col-span-2"><Field label="Endereço do servidor de banco"><Input value={db.host} onChange={(e) => upd({ host: e.target.value })} placeholder="10.0.0.5 ou db.exemplo.com" /></Field></div>
          <Field label="Porta"><Input type="number" min={0} max={65535} value={db.port || ''} placeholder={String(ENGINE_PORT[db.engine])} onChange={(e) => upd({ port: Number(e.target.value) })} /></Field>
        </div>
      )}
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="Usuário" hint={mssql ? 'Vazio = login do Windows com a conta do agente (Sistema Local). Ou um login SQL (ex.: sa) com permissão de backup.' : isDocker ? 'Vazio = o usuário administrador configurado no próprio contêiner (ex.: root, postgres).' : undefined}><Input value={db.user} onChange={(e) => upd({ user: e.target.value })} autoComplete="off" /></Field>
        <Field label="Senha" hint={isDocker ? 'Vazia = usa a senha do ambiente do contêiner (MYSQL_ROOT_PASSWORD, POSTGRES_PASSWORD...).' : job?.db?.password_set ? 'Já cadastrada: deixe vazio para manter.' : undefined}>
          <Input type="password" autoComplete="new-password" value={db.password} placeholder={job?.db?.password_set ? '•••••••• (mantida)' : ''} onChange={(e) => upd({ password: e.target.value })} />
        </Field>
      </div>
      {db.engine === 'mongodb' && <Field label="Banco de autenticação" hint="Padrão: admin."><Input value={db.auth_db} onChange={(e) => upd({ auth_db: e.target.value })} placeholder="admin" /></Field>}
      {db.mode === 'network' && (db.engine === 'mysql' || db.engine === 'mariadb' || db.engine === 'postgres') && (
        <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={db.ssl_skip_verify} onChange={(e) => upd({ ssl_skip_verify: e.target.checked })} /> Exigir TLS sem validar o certificado (servidores com certificado autoassinado)</label>
      )}
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="Bancos a salvar" hint="Um por linha. Vazio = todos."><textarea className={`${sel} font-mono text-xs`} rows={3} value={db.databases} onChange={(e) => upd({ databases: e.target.value })} /></Field>
        <Field label="Bancos a ignorar" hint={mssql ? 'Um por linha. Já ignorados: master, model, msdb e tempdb (os de sistema podem ser escolhidos em "Bancos a salvar").' : 'Um por linha. Já ignorados: information_schema, performance_schema, sys (MySQL) e local, config (MongoDB).'}><textarea className={`${sel} font-mono text-xs`} rows={3} value={db.exclude_databases} onChange={(e) => upd({ exclude_databases: e.target.value })} /></Field>
      </div>
      <Field label="Teste de restauração" hint={db.restore_test === 'full' ? (win || mssql ? 'Restaura cada banco num banco temporário da própria instância (coruja_teste_…), compara o número de tabelas com a origem e o apaga. Precisa de espaço livre do tamanho do maior banco.' : 'Restaura o backup num servidor de banco descartável (sem rede, apagado em seguida) e compara o número de tabelas com a origem. Exige Docker no agente e usa alguns minutos e ~1 GiB de memória.') : db.restore_test === 'structural' ? (mssql ? 'O SQL Server confere o backup (RESTORE VERIFYONLY com CHECKSUM), sem restaurar.' : 'Confere a integridade do arquivo e a estrutura do dump, sem restaurar.') : 'Nenhuma conferência além do próprio dump.'}>
        <select className={sel} value={db.restore_test} onChange={(e) => upd({ restore_test: e.target.value })}>
          <option value="full">Restauração real (recomendado)</option>
          <option value="structural">Só estrutura</option>
          <option value="none">Nenhum</option>
        </select>
      </Field>
      {db.restore_test === 'full' && !win && !mssql && <Field label="Imagem do servidor de banco descartável (opcional)" hint="Vazio = a mesma imagem do contêiner de origem (ou a versão equivalente, no modo rede)."><Input value={db.restore_image} onChange={(e) => upd({ restore_image: e.target.value })} placeholder="mysql:8.0" /></Field>}
      <div className="flex items-center gap-3">
        <Button type="button" variant="ghost" onClick={test} disabled={busy || !agentId}>Testar conexão</Button>
        {busy && <span className="text-sm text-muted">Consultando o agente…</span>}
      </div>
      <ErrorBox message={err} />
      {note && <div className="rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-sm text-ok">{note}</div>}
    </fieldset>
  )
}

/** "Testar gravação": o agente do job grava, relê, renomeia e apaga um arquivo pequeno na pasta final do job, como num backup. */
function WriteTest({ accountId, storageName, body, blocked }: { accountId: number; storageName: string; body: Record<string, unknown>; blocked: string }) {
  const [res, setRes] = useState<{ detail: string; total?: number; free?: number } | null>(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  async function run() {
    setRes(null); setErr(''); setBusy(true)
    try { setRes(await api<{ detail: string; total?: number; free?: number }>('POST', `/api/clouds/${accountId}/write-test`, body)) }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  return (
    <div className="text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <Button type="button" variant="ghost" onClick={run} disabled={busy || !!blocked}>{busy ? 'Testando…' : 'Testar gravação'}</Button>
        <span className="text-xs text-muted">{blocked || `O agente grava, relê e apaga um arquivo pequeno na pasta do job em ${storageName}.`}</span>
      </div>
      {res && <div className="mt-2 rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-ok">Gravação aprovada: {res.detail}.{res.total ? ` Espaço livre: ${fmtBytes(res.free ?? 0)} de ${fmtBytes(res.total)}.` : ''}</div>}
      {err && <div className="mt-2 rounded-lg border border-danger/40 bg-danger/10 px-3 py-2 text-danger">Falhou: {err}</div>}
    </div>
  )
}

/** Storage de cada etapa de um job com várias etapas (0.0.58): o padrão do job, outro storage ou nenhum. Uma linha por
 *  etapa; os campos do storage só aparecem nas etapas com "Outro". */
function StepStorages({ steps, setSteps, clouds, agentId, agentName, defaultName, unit }: {
  steps: StepState[]; setSteps: (s: StepState[]) => void; clouds: CloudAccount[]; agentId: number; agentName: string; defaultName: string; unit: string
}) {
  const upd = (key: string, p: Partial<StepStore>) => setSteps(steps.map((s) => (s.key === key ? { ...s, store: { ...s.store, ...p } } : s)))
  const n = { default: 0, own: 0, none: 0 }
  steps.forEach((x) => n[x.store.mode]++)
  const def = defaultName || 'só no agente'
  const parts = [n.default && `${n.default} no padrão (${def})`, n.own && `${n.own} em outro storage`, n.none && `${n.none} só no agente`].filter(Boolean)
  const modes: [StepStore['mode'], string, string][] = [
    ['default', 'Padrão', `Grava no storage padrão do job (${def}), na mesma pasta e com a mesma retenção.`],
    ['own', 'Outro', 'Grava em outro storage, com pasta e retenção próprias.'],
    ['none', 'Nenhum', 'Não envia a storage nenhum: o backup fica só no agente (cópia local).'],
  ]
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
        <span className="text-muted">{steps.length} {steps.length === 1 ? 'etapa' : 'etapas'}: {parts.join(', ')}</span>
        {n.default < steps.length && (
          <Button variant="ghost" onClick={() => setSteps(steps.map((x) => ({ ...x, store: { ...x.store, mode: 'default' } })))}>Todas no padrão</Button>
        )}
      </div>
      <div className="divide-y divide-border rounded-xl border border-border">
        {steps.map((x) => (
          <div key={x.key} className="px-3 py-2.5">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
              <span className="text-muted"><Icon name={STEP_KIND[x.kind].icon} size={16} /></span>
              <div className="min-w-[10rem] flex-1">
                <b className="block truncate text-sm">{x.label.trim() || 'Etapa sem nome'}</b>
                <span className="block truncate text-xs text-muted">
                  {x.store.mode === 'default' ? `${STEP_KIND[x.kind].label} · ${def}` : x.store.mode === 'none' ? `${STEP_KIND[x.kind].label} · só no agente` : `${STEP_KIND[x.kind].label} · ${x.store.cloud_account_id ? copyLabel(x.store, clouds) : 'escolha o storage'}`}
                </span>
              </div>
              <div role="radiogroup" aria-label={`Storage da etapa ${x.label}`} className="flex w-full rounded-lg border border-border p-0.5 sm:inline-flex sm:w-auto sm:shrink-0">
                {modes.map(([k, l, t]) => (
                  <button key={k} type="button" role="radio" aria-checked={x.store.mode === k} title={t} onClick={() => upd(x.key, { mode: k })}
                    className={`flex-1 rounded-md px-3 py-1 text-sm transition sm:flex-none ${x.store.mode === k ? 'bg-primary font-medium text-primary-contrast' : 'text-muted hover:text-text'}`}>{l}</button>
                ))}
              </div>
            </div>
            {x.store.mode === 'own' && (
              <div className="mt-3 rounded-lg bg-bg/50 p-3">
                <StorageFields value={x.store} onChange={(p) => upd(x.key, p)} clouds={clouds} agentId={agentId} agentName={agentName} unit={unit} name={`etapa ${x.label}`} />
              </div>
            )}
          </div>
        ))}
      </div>
      <p className="text-xs text-muted">"Nenhum" deixa o backup da etapa só no agente: no passo <b>Cópia local</b>, mantenha pelo menos 1 cópia.</p>
    </div>
  )
}
