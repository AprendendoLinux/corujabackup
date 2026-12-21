import { FormEvent, useCallback, useEffect, useRef, useState } from 'react'
import { CLOUD_LABEL, CloudAccount, DestAccess, DeviceInfo, Team, User, api, ApiError, fmtBytes, fmtDate } from '../api'
import { newStorage } from './Teams'
import { Actions, Badge, Button, Card, CopyBox, ErrorBox, Field, IconButton, Input, Modal, Spinner } from '../ui'
import { confirmar } from '../Dialogs'
import { CLOUD_ICON } from '../icons'
import NetDestination, { ACCESS_TYPES, AccessForm, MeasureSpace, NET_TYPES, TestDestination } from './NetDestination'

// Catálogo de destinos. ok = disponível; soon = em construção (colorido); off = previsto (cinza).
type Prov = { id: string; label: string; hint: string; state: 'ok' | 'soon' | 'off' }
const PROVIDERS: { group: string; items: Prov[] }[] = [
  { group: 'Nuvem', items: [
    { id: 'gdrive', label: 'Google Drive', hint: 'Entre com a sua conta Google', state: 'ok' },
    { id: 'onedrive', label: 'OneDrive', hint: 'Microsoft pessoal ou corporativo', state: 'ok' },
    { id: 'dropbox', label: 'Dropbox', hint: 'Entre com a sua conta Dropbox', state: 'ok' },
    { id: 's3', label: 'Amazon S3', hint: 'AWS, Wasabi, B2, R2, MinIO…', state: 'ok' },
    { id: 'b2', label: 'Backblaze B2', hint: 'Armazenamento econômico', state: 'off' },
    { id: 'box', label: 'Box', hint: 'Armazenamento corporativo', state: 'off' },
    { id: 'mega', label: 'MEGA', hint: 'Armazenamento cifrado', state: 'off' },
    { id: 'pcloud', label: 'pCloud', hint: 'Armazenamento europeu', state: 'off' },
  ] },
  { group: 'Servidores e rede', items: [
    { id: 'sftp', label: 'SFTP', hint: 'Servidor por SSH', state: 'ok' },
    { id: 'ftp', label: 'FTP', hint: 'FTPS ou FTP simples', state: 'ok' },
    { id: 'smb', label: 'Pasta de rede', hint: 'SMB / CIFS (Windows, NAS)', state: 'ok' },
    { id: 'nfs', label: 'NFS', hint: 'Exportação NFSv3, sem montar nada', state: 'ok' },
    { id: 'local', label: 'Pasta local', hint: 'Disco do agente, iSCSI ou USB', state: 'ok' },
  ] },
]
type Filter = 'todos' | 'nuvem' | 'rede' | 'problema' | 'semuso'
const FILTERS: [Filter, string][] = [['todos', 'Todos'], ['nuvem', 'Nuvens'], ['rede', 'Rede'], ['problema', 'Com problema'], ['semuso', 'Sem uso']]

// Storages de rede cujo espaço o agente mede (0.0.63): o S3 não tem teto e o FTP não informa.
const SPACE_TYPES = ['nfs', 'sftp', 'smb', 'local']

/** Ocupação do storage: barra, percentual, usado, total e livre; nos de rede, um botão para medir na hora. */
function SpaceBar({ a, canMeasure, onMeasured, onPickAgent }: { a: CloudAccount; canMeasure: boolean; onMeasured: () => void; onPickAgent: () => void }) {
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const measurable = SPACE_TYPES.includes(a.type)
  async function measure() {
    // sem job, ninguém grava nele ainda: quem mede é um agente escolhido na hora (0.0.81)
    if (a.jobs === 0) { onPickAgent(); return }
    setBusy(true); setErr('')
    try { await api('POST', `/api/destinations/${a.id}/space`); onMeasured() } catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  // o erro aparece na própria linha (antes, ia para o topo da página, fora da vista); 0.0.81
  const errLine = err && (
    <div className="mt-1 text-xs text-danger" role="alert">
      {err}{canMeasure && <> · <button type="button" className="font-medium underline" onClick={() => { setErr(''); onPickAgent() }}>medir por outro agente</button></>}
    </div>
  )
  const btn = measurable && canMeasure && (
    <button type="button" onClick={measure} disabled={busy} className="inline-flex items-center gap-1 text-xs text-primary hover:underline disabled:opacity-60" title="Medir o espaço agora">
      {busy ? <Spinner /> : <span aria-hidden>↻</span>}{a.quota_total > 0 ? <span className="sr-only">Medir o espaço de {a.name} agora</span> : 'medir agora'}
    </button>
  )
  if (a.quota_total > 0) {
    const pct = Math.min(100, Math.round((a.quota_used / a.quota_total) * 100))
    const tone = pct > 90 ? 'bg-danger' : pct > 75 ? 'bg-accent' : 'bg-ok'
    return (
      <div title={`medido ${fmtDate(a.quota_checked_at)}`}>
        <div className="flex items-baseline justify-between gap-2 text-xs">
          <span><b className={`text-sm tabular-nums ${pct > 90 ? 'text-danger' : ''}`}>{pct}%</b> <span className="text-muted">ocupado</span></span>
          {btn}
        </div>
        <div className="mt-1 h-2 overflow-hidden rounded-full bg-border" role="meter" aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct} aria-label={`${a.name}: ${pct}% ocupado`}>
          <div className={`h-full rounded-full ${tone}`} style={{ width: `${Math.max(pct, 1)}%` }} />
        </div>
        <div className="mt-1 text-xs tabular-nums text-muted">{fmtBytes(a.quota_used)} de {fmtBytes(a.quota_total)} · {fmtBytes(Math.max(0, a.quota_total - a.quota_used))} livres</div>
        {errLine}
      </div>
    )
  }
  if (a.type === 's3') return <span className="text-xs text-muted">sem limite de espaço (o S3 cresce conforme o uso)</span>
  if (measurable) return <div><span className="flex items-center gap-2 text-xs text-muted">espaço ainda não medido {btn}</span>{errLine}</div>
  return <span className="text-xs text-muted">{a.type === 'ftp' ? 'o FTP não informa o espaço' : '—'}</span>
}

function Metric({ label, value, hint, tone, onClick }: { label: string; value: string; hint: string; tone?: 'ok' | 'danger'; onClick?: () => void }) {
  const cls = `rounded-xl border border-border bg-surface px-4 py-3 text-left ${onClick ? 'transition hover:border-primary' : ''}`
  const body = (<>
    <div className="text-xs text-muted">{label}</div>
    <div className={`text-xl font-semibold tabular-nums ${tone === 'danger' ? 'text-danger' : tone === 'ok' ? 'text-ok' : ''}`}>{value}</div>
    <div className="truncate text-xs text-muted">{hint}</div>
  </>)
  return onClick ? <button type="button" className={cls} onClick={onClick}>{body}</button> : <div className={cls}>{body}</div>
}

type Defs = { gdrive?: boolean; gdrive_web?: boolean; onedrive_web?: boolean; dropbox_web?: boolean; broker?: string }
const PROV_BY_ID = Object.fromEntries(PROVIDERS.flatMap((g) => g.items).map((p) => [p.id, p]))

function ProviderIcon({ id, size = 40 }: { id: string; size?: number }) {
  const I = CLOUD_ICON[id]
  return I ? I({ size }) : null
}

function ProviderGrid({ onPick }: { onPick: (id: string) => void }) {
  return (
    <div className="space-y-4">
      <p className="text-sm text-muted">Escolha onde guardar os backups.</p>
      {PROVIDERS.map((g) => (
        <section key={g.group} aria-label={g.group}>
          <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted">{g.group}</h3>
          <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3 md:grid-cols-4">
            {g.items.map((p) => {
              const on = p.state === 'ok'
              return (
                <button key={p.id} type="button" disabled={!on} aria-disabled={!on} onClick={() => on && onPick(p.id)}
                  title={on ? p.label : 'Em breve'}
                  className={`group relative flex flex-col items-center gap-1.5 rounded-xl border px-2.5 pb-3 pt-4 text-center transition ${on ? 'border-border bg-surface hover:-translate-y-0.5 hover:border-primary hover:shadow-md focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary' : 'cursor-not-allowed border-border/70 bg-bg'}`}>
                  <span className={on || p.state === 'soon' ? '' : 'opacity-60 grayscale'}><ProviderIcon id={p.id} size={40} /></span>
                  <span className={`text-sm font-semibold ${on ? '' : 'text-muted'}`}>{p.label}</span>
                  <span className="text-xs leading-snug text-muted">{p.hint}</span>
                  {!on && <span className="absolute right-2 top-2 rounded-full bg-border/60 px-2 py-0.5 text-[10px] font-medium uppercase tracking-wide text-muted">Em breve</span>}
                </button>
              )
            })}
          </div>
        </section>
      ))}
    </div>
  )
}

// Login por popup: abre a janela já no clique (senão o navegador bloqueia), pede o endereço ao Server, espera o código que
// a página de retorno entrega por postMessage (só aceita a origem do intermediário) e conclui no Server.
async function popupLogin(body: Record<string, unknown>, broker: string) {
  const pop = window.open('', 'coruja-oauth', 'width=520,height=700')
  if (!pop) throw new Error('O navegador bloqueou a janela. Libere pop-ups para este endereço e tente de novo.')
  try {
    const r = await api<{ url: string; state: string }>('POST', '/api/clouds/oauth/begin', { ...body, origin: window.location.origin })
    pop.location.href = r.url
    await new Promise<void>((resolve, reject) => {
      let settled = false
      let received = false // o código já chegou: a janela pode fechar, só falta o Server concluir
      const end = (fn: () => void) => { if (settled) return; settled = true; window.removeEventListener('message', onMsg); clearInterval(timer); fn() }
      const onMsg = (ev: MessageEvent) => {
        if (ev.origin !== broker || ev.data?.type !== 'coruja-oauth' || ev.data.state !== r.state) return
        if (received) return
        received = true
        clearInterval(timer)
        if (ev.data.error) return end(() => reject(new Error(ev.data.error === 'access_denied' ? 'Você não autorizou o acesso.' : `O provedor recusou: ${ev.data.error}`)))
        api('POST', '/api/clouds/oauth/finish', { state: r.state, code: ev.data.code, team_id: newStorage.team }).then(() => end(resolve), (x) => end(() => reject(x)))
      }
      window.addEventListener('message', onMsg)
      const timer = window.setInterval(() => { if (pop.closed) setTimeout(() => { if (!received) end(() => reject(new Error('A janela foi fechada antes de terminar.'))) }, 1500) }, 500)
    })
  } finally { try { pop.close() } catch { /* já fechou */ } }
}

export default function Clouds({ me }: { me: User }) {
  const [accounts, setAccounts] = useState<CloudAccount[]>([])
  const [err, setErr] = useState('')
  const [info, setInfo] = useState('')
  const [defs, setDefs] = useState<Defs>({})
  const [wizard, setWizard] = useState<{ id?: number; device?: DeviceInfo; name?: string; type?: string } | null>(null)
  const [testing, setTesting] = useState<{ account: CloudAccount; access?: DestAccess } | null>(null)
  const [measuring, setMeasuring] = useState<CloudAccount | null>(null)
  const [accessEdit, setAccessEdit] = useState<{ account: CloudAccount; access?: DestAccess } | null>(null)
  const isAdmin = me.role === 'admin'

  // equipes (0.0.87): o administrador vê de quais equipes é cada storage (team_ids vem só para ele)
  const [teams, setTeams] = useState<Team[]>([])
  useEffect(() => { api<{ teams: Team[] }>('GET', '/api/teams').then((r) => setTeams(r.teams)).catch(() => {}) }, [])
  // equipes (0.0.88): o operador também cadastra storages; o novo nasce numa equipe (escolhida antes do assistente)
  const canEdit = me.role !== 'viewer'
  const restricted = !isAdmin && me.all_teams === false
  const [pickTeam, setPickTeam] = useState(false)
  const [teamOf, setTeamOf] = useState<CloudAccount | null>(null)
  const startNew = () => {
    if (teams.length === 0 || (restricted && teams.length === 1)) { newStorage.team = restricted ? teams[0]?.id ?? 0 : 0; setWizard({}); return }
    newStorage.team = 0
    setPickTeam(true)
  }
  const teamNames = (ids?: number[]) => teams.filter((t) => (ids ?? []).includes(t.id)).map((t) => t.name)
  const load = useCallback(() => {
    api<{ accounts: CloudAccount[]; defaults?: Defs }>('GET', '/api/clouds').then((r) => { setAccounts(r.accounts); setDefs(r.defaults ?? {}); setErr('') }).catch((x) => setErr((x as ApiError).message))
  }, [])
  useEffect(() => { load() }, [load])

  async function act(fn: () => Promise<unknown>, ok?: string) {
    try { await fn(); setErr(''); if (ok) setInfo(ok); load() } catch (x) { setInfo(''); setErr((x as ApiError).message) }
  }
  async function test(a: CloudAccount) {
    try {
      const r = await api<{ ok: boolean; account?: string; error?: string }>('POST', `/api/clouds/${a.id}/test`)
      if (r.ok) { setErr(''); setInfo(`Conexão com "${a.name}" funcionando (${r.account}).`) } else { setInfo(''); setErr(r.error ?? 'Falha ao testar a conexão.') }
      load()
    } catch (x) { setErr((x as ApiError).message) }
  }
  async function reauth(a: CloudAccount) {
    if (a.popup) {
      try { await popupLogin({ account_id: a.id, type: a.type }, defs.broker ?? ''); setErr(''); setInfo(`"${a.name}" reautorizada.`); load() } catch (x) { setInfo(''); setErr((x as Error).message) }
      return
    }
    try { const r = await api<{ device: DeviceInfo }>('POST', `/api/clouds/${a.id}/reauthorize`); setWizard({ id: a.id, device: r.device, name: a.name }) } catch (x) { setErr((x as ApiError).message) }
  }

  const [q, setQ] = useState('')
  const [filter, setFilter] = useState<Filter>('todos')
  const [open, setOpen] = useState<Record<number, boolean>>({})
  const isCloud = (a: CloudAccount) => !NET_TYPES.includes(a.type) || a.type === 's3'
  const problem = (a: CloudAccount) => a.status !== 'connected' || !!a.last_error
  const term = q.trim().toLowerCase()
  const shown = accounts.filter((a) => {
    if (term && !`${a.name} ${CLOUD_LABEL[a.type]} ${a.account_label} ${(a.accesses ?? []).map((x) => x.label).join(' ')}`.toLowerCase().includes(term)) return false
    return filter === 'todos' || (filter === 'nuvem' && isCloud(a)) || (filter === 'rede' && !isCloud(a)) || (filter === 'problema' && problem(a)) || (filter === 'semuso' && a.jobs === 0)
  })
  // com problema primeiro; depois em uso; depois pelo nome
  const order = (l: CloudAccount[]) => [...l].sort((a, b) => Number(problem(b)) - Number(problem(a)) || Number(b.jobs > 0) - Number(a.jobs > 0) || a.name.localeCompare(b.name, 'pt-BR'))
  const groups: [string, CloudAccount[]][] = [['Nuvens', order(shown.filter(isCloud))], ['Servidores e rede', order(shown.filter((a) => !isCloud(a)))]]
  const used = accounts.reduce((n, a) => n + (a.quota_used || 0), 0)
  const total = accounts.reduce((n, a) => n + (a.quota_total || 0), 0)
  const nProblem = accounts.filter(problem).length
  const nJobs = accounts.reduce((n, a) => n + a.jobs, 0)
  const counts: Record<Filter, number> = { todos: accounts.length, nuvem: accounts.filter(isCloud).length, rede: accounts.filter((a) => !isCloud(a)).length, problema: nProblem, semuso: accounts.filter((a) => a.jobs === 0).length }

  const statusBadge = (a: CloudAccount) => a.status === 'connected' ? (a.last_error ? <Badge tone="danger">Erro</Badge> : <Badge tone="ok">Conectado</Badge>) : a.status === 'error' ? <Badge tone="danger">Erro</Badge> : <Badge tone="warn">Aguardando</Badge>

  function rowActions(a: CloudAccount) {
    return (
      <Actions>
        {me.role !== 'viewer' && a.status !== 'pending' && !NET_TYPES.includes(a.type) && <IconButton icon="testar" label={`Testar a conexão de ${a.name}`} onClick={() => test(a)} />}
        {canEdit && a.type === 'local' && <IconButton icon="testar" label={`Testar ${a.name}`} onClick={() => setTesting({ account: a })} />}
        {canEdit && !NET_TYPES.includes(a.type) && <IconButton icon="reautorizar" label={`Reautorizar ${a.name}`} onClick={() => reauth(a)} />}
        {isAdmin && teams.length > 0 && <IconButton icon="usuarios" label={`Equipe de ${a.name}`} onClick={() => setTeamOf(a)} />}
        {canEdit && <IconButton icon="excluir" tone="danger" label={`Excluir ${a.name}`} onClick={async () => await confirmar({ title: `Excluir o storage "${a.name}"?`, message: a.jobs > 0 ? `${a.jobs} job(s) usam este storage e vão precisar de outro. Os arquivos já enviados não são apagados.` : 'Os arquivos já enviados não são apagados.', danger: true }) && act(() => api('DELETE', `/api/clouds/${a.id}`))} />}
      </Actions>
    )
  }

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-start justify-between gap-3 sm:flex-nowrap">
        <div className="min-w-0 max-w-4xl">
          <h1 className="text-2xl font-semibold">Storages</h1>
          <p className="text-sm text-muted">Onde os backups são guardados. Nas nuvens, as credenciais ficam só no Server; nos storages de rede e no S3, quem acessa é o agente, com os acessos cadastrados aqui.</p>
        </div>
        {canEdit && <Button className="shrink-0" onClick={startNew}>+ Novo storage</Button>}
      </div>
      <ErrorBox message={err} />
      {info && <div className="rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-sm text-ok">{info}</div>}

      {accounts.length > 0 && (
        <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
          <Metric label="Storages" value={String(accounts.length)} hint={`${accounts.filter((a) => a.jobs > 0).length} em uso`} />
          <Metric label="Com problema" value={String(nProblem)} hint={nProblem ? 'precisam de atenção' : 'todos funcionando'} tone={nProblem ? 'danger' : 'ok'} onClick={nProblem ? () => setFilter('problema') : undefined} />
          <Metric label="Espaço ocupado" value={total ? `${Math.round((used / total) * 100)}%` : '—'} hint={total ? `${fmtBytes(used)} de ${fmtBytes(total)}` : 'nenhum storage informou o espaço'} />
          <Metric label="Jobs gravando" value={String(nJobs)} hint="somando todos os storages" />
        </div>
      )}

      {accounts.length > 0 && (
        <div className="flex flex-wrap items-center gap-2">
          <div className="min-w-0 flex-1 basis-56"><Input aria-label="Buscar storage" placeholder="Buscar por nome, conta, endereço ou acesso…" value={q} onChange={(e) => setQ(e.target.value)} /></div>
          <div role="tablist" aria-label="Filtrar storages" className="flex flex-wrap gap-1 rounded-xl border border-border bg-surface p-1">
            {FILTERS.map(([k, l]) => (
              <button key={k} type="button" role="tab" aria-selected={filter === k} onClick={() => setFilter(k)} disabled={k !== 'todos' && counts[k] === 0}
                className={`rounded-lg px-2.5 py-1 text-sm transition disabled:opacity-40 ${filter === k ? 'bg-primary text-primary-contrast' : 'text-muted hover:bg-bg hover:text-text'}`}>
                {l} <span className={filter === k ? 'opacity-80' : 'text-xs'}>{counts[k]}</span>
              </button>
            ))}
          </div>
        </div>
      )}

      {accounts.length === 0 && <Card><p className="text-center text-muted">Nenhum storage ainda. Clique em “Novo storage”.</p></Card>}
      {accounts.length > 0 && shown.length === 0 && <Card><p className="text-center text-muted">Nenhum storage com esse filtro{term ? ` e “${q.trim()}”` : ''}.</p></Card>}

      {groups.filter(([, l]) => l.length > 0).map(([title, list]) => (
        <section key={title} aria-label={title} className="space-y-2">
          <h2 className="text-xs font-semibold uppercase tracking-wide text-muted">{title} <span className="font-normal">· {list.length}</span></h2>
          <Card className="tabela-cards-caixa overflow-x-auto p-0">
            <table className="tabela-cards w-full text-sm">
              <thead>
                <tr className="border-b border-border text-left text-xs uppercase tracking-wide text-muted">
                  <th className="px-4 py-2.5 font-medium">Storage</th>
                  <th className="px-3 py-2.5 font-medium">Espaço e acessos</th>
                  <th className="px-3 py-2.5 text-right font-medium">Jobs</th>
                  <th className="px-3 py-2.5 font-medium">Situação</th>
                  <th className="px-3 py-2.5" data-label=""><span className="sr-only">Ações</span></th>
                </tr>
              </thead>
              <tbody>
                {list.map((a) => {
                  const accs = a.accesses ?? []
                  const hasAcc = ACCESS_TYPES.includes(a.type)
                  const isOpen = !!open[a.id]
                  return [
                    <tr key={a.id} className={`border-b border-border last:border-0 ${problem(a) ? 'bg-danger/5' : ''}`}>
                      <td className="px-4 py-2.5">
                        <div className="flex min-w-0 items-center gap-3">
                          <span className="shrink-0"><ProviderIcon id={a.type} size={28} /></span>
                          <div className="min-w-0">
                            <div className="flex min-w-0 items-center gap-2"><span className="truncate font-semibold">{a.name}</span><span className="sm:hidden">{statusBadge(a)}</span></div>
                            <div className="truncate text-xs text-muted" title={`${CLOUD_LABEL[a.type]}${a.account_label ? ` · ${a.account_label}` : ''}`}>{CLOUD_LABEL[a.type]}{a.account_label && ` · ${a.account_label}`}</div>
                            {teamNames(a.team_ids).length > 0 && <div className="truncate text-xs text-muted" title="A equipe deste storage (Usuários › Equipes)">👥 {teamNames(a.team_ids).join(', ')}</div>}
                            {a.last_error && <div className="mt-0.5 line-clamp-2 text-xs text-danger" title={a.last_error}>{a.last_error}</div>}
                          </div>
                        </div>
                      </td>
                      <td className="px-3 py-2.5" data-card="full">
                        <div className="min-w-[11rem] max-w-[22rem] space-y-1.5">
                          <SpaceBar a={a} canMeasure={me.role !== 'viewer'} onMeasured={load} onPickAgent={() => setMeasuring(a)} />
                          {hasAcc && (
                            <button type="button" className="flex w-full min-w-0 items-center gap-1 text-left text-sm text-primary hover:underline" aria-expanded={isOpen} onClick={() => setOpen({ ...open, [a.id]: !isOpen })}
                              title={accs.map((x) => `${x.label} · ${x.summary}`).join('\n')}>
                              <span className="min-w-0 truncate">{accs.length === 1 ? <>{accs[0].label} <span className="text-muted">· {accs[0].summary}</span></> : `${accs.length} acessos`}</span>
                              <span aria-hidden className="shrink-0">{isOpen ? '▾' : '▸'}</span>
                            </button>
                          )}
                        </div>
                      </td>
                      <td className="px-3 py-2.5 text-right tabular-nums">{a.jobs > 0 ? <b>{a.jobs}</b> : <span className="text-muted">0</span>}</td>
                      <td className="px-3 py-2.5" data-card="hide">{statusBadge(a)}</td>
                      <td className="px-3 py-2.5">{rowActions(a)}</td>
                    </tr>,
                    hasAcc && isOpen && (
                      <tr key={`${a.id}-acessos`} className="border-b border-border bg-bg/60 last:border-0">
                        <td colSpan={5} className="px-4 py-2">
                          <ul className="divide-y divide-border rounded-lg border border-border bg-surface">
                            {accs.length === 0 && <li className="px-3 py-2 text-sm text-muted">Nenhum acesso.</li>}
                            {accs.map((x) => (
                              <li key={x.id} className="flex flex-wrap items-center justify-between gap-2 px-3 py-1.5 text-sm">
                                <div className="min-w-0 flex-1 truncate" title={`${x.label} · ${x.summary} · ${x.jobs} job(s)`}>
                                  <span className="font-medium">{x.label}</span><span className="text-muted"> · {x.summary || '—'} · {x.jobs} job(s)</span>
                                </div>
                                {canEdit && (
                                  <Actions>
                                    <IconButton icon="testar" label={`Testar o acesso ${x.label}`} onClick={() => setTesting({ account: a, access: x })} />
                                    <IconButton icon="editar" label={`Editar o acesso ${x.label}`} onClick={() => setAccessEdit({ account: a, access: x })} />
                                    <IconButton icon="excluir" tone="danger" label={`Excluir o acesso ${x.label}`} onClick={async () => await confirmar({ title: `Excluir o acesso "${x.label}"?`, message: `Ele deixa de existir em ${a.name}. Jobs que o usam precisam trocar de acesso antes.`, danger: true }) && act(() => api('DELETE', `/api/destinations/${a.id}/accesses/${x.id}`), 'Acesso excluído.')} />
                                  </Actions>
                                )}
                              </li>
                            ))}
                            {canEdit && <li className="px-3 py-1.5"><button type="button" className="text-sm font-medium text-primary hover:underline" onClick={() => setAccessEdit({ account: a })}>+ Novo acesso</button></li>}
                          </ul>
                        </td>
                      </tr>
                    ),
                  ]
                })}
              </tbody>
            </table>
          </Card>
        </section>
      ))}

      {measuring && <Modal title={`Medir o espaço de "${measuring.name}"`} onClose={() => setMeasuring(null)}><MeasureSpace account={measuring} onDone={() => { setMeasuring(null); setInfo(`Espaço de ${measuring.name} medido.`); load() }} /></Modal>}
      {testing && <Modal title={`Testar "${testing.account.name}"${testing.access ? ` · ${testing.access.label}` : ''}`} onClose={() => setTesting(null)}><TestDestination account={testing.account} access={testing.access} /></Modal>}
      {accessEdit && <Modal title={accessEdit.access ? `Editar o acesso "${accessEdit.access.label}"` : `Novo acesso em "${accessEdit.account.name}"`} onClose={() => setAccessEdit(null)}>
        <AccessForm account={accessEdit.account} access={accessEdit.access} onSaved={() => { setAccessEdit(null); setInfo('Acesso salvo.'); load() }} />
      </Modal>}
      {pickTeam && <TeamChoice title="Equipe do storage novo" teams={teams} allowNone={!restricted} hint="Quem é da equipe vê e usa o storage. Um storage fica em uma equipe só."
        confirm="Continuar" onClose={() => setPickTeam(false)} onPick={async (t) => { newStorage.team = t; setPickTeam(false); setWizard({}) }} />}
      {teamOf && <TeamChoice title={`Equipe de ${teamOf.name}`} teams={teams} allowNone initial={teamOf.team_ids?.[0] ?? 0} hint="Quem é da equipe vê e usa o storage; nas outras equipes ele some. Um storage fica em uma equipe só."
        confirm="Salvar" onClose={() => setTeamOf(null)} onPick={async (t) => { await api('PUT', `/api/clouds/${teamOf.id}/team`, { team_id: t }); setTeamOf(null); load() }} />}
      {wizard && <Modal wide={(!wizard.type && !wizard.device) || wizard.type === 's3'} title={wizard.device ? 'Autorizar o acesso' : wizard.type ? `Conectar ${PROV_BY_ID[wizard.type]?.label ?? 'storage'}` : 'Novo storage'} onClose={() => { setWizard(null); load() }}>
        {wizard.device && wizard.id
          ? <Authorize id={wizard.id} name={wizard.name ?? ''} device={wizard.device} onDone={() => { setWizard(null); setInfo('Conta conectada com sucesso.'); load() }} />
          : !wizard.type ? <ProviderGrid onPick={(type) => setWizard({ type })} />
          : NET_TYPES.includes(wizard.type) ? (
            <div className="space-y-4">
              <button type="button" className="text-sm text-primary hover:underline" onClick={() => setWizard({})}>← Trocar o tipo de storage</button>
              <NetDestination type={wizard.type} onSaved={() => { setWizard(null); setInfo('Storage salvo.'); load() }} />
            </div>
          )
          : <NewAccount type={wizard.type} onBack={() => setWizard({})} defs={defs} onCreated={(id, device, name) => { setWizard({ id, device, name }); load() }} onConnected={() => { setWizard(null); setInfo('Conta conectada com sucesso.'); load() }} />}
      </Modal>}
    </div>
  )
}

function NewAccount({ type, onBack, onCreated, onConnected, defs }: { type: string; onBack: () => void; onCreated: (id: number, device: DeviceInfo, name: string) => void; onConnected: () => void; defs: Defs }) {
  const [f, setF] = useState({ type, name: '', client_id: '', client_secret: '', tenant: '' })
  const [mode, setMode] = useState<'auto' | 'code' | 'own'>('auto')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const gd = f.type === 'gdrive'
  const od0 = f.type === 'onedrive'
  const dbx = f.type === 'dropbox' // só existe pelo popup
  const web = dbx || (((gd && !!defs.gdrive_web) || (od0 && !!defs.onedrive_web)) && mode === 'auto') // botão único: popup do provedor
  const who = dbx ? 'o Dropbox' : od0 ? 'a Microsoft' : 'o Google' // com artigo: "com a Microsoft", "com o Google"
  const std = gd && !web && !!defs.gdrive && mode !== 'own' // aplicativo padrão com código de dispositivo
  const noCreds = web || std // nada de ID/segredo para preencher
  async function viaPopup() {
    await popupLogin({ name: f.name, type: f.type }, defs.broker ?? '')
    onConnected()
  }
  async function submit(e: FormEvent) {
    e.preventDefault(); setErr(''); setBusy(true)
    try {
      if (web) { await viaPopup(); return }
      const r = await api<{ id: number; device: DeviceInfo }>('POST', '/api/clouds', { ...(std ? { ...f, client_id: '', client_secret: '' } : f), team_id: newStorage.team })
      onCreated(r.id, r.device, f.name)
    } catch (x) { setErr((x as Error).message) } finally { setBusy(false) }
  }
  const sel = 'w-full rounded-lg border border-border bg-surface px-3 py-2'
  const od = f.type === 'onedrive'
  return (
    <form onSubmit={submit} className="space-y-4 text-sm">
      <div className="flex items-center gap-3 rounded-xl border border-border bg-bg px-4 py-3">
        <ProviderIcon id={type} size={40} />
        <div className="min-w-0 flex-1"><div className="font-semibold">{PROV_BY_ID[type]?.label}</div><div className="text-xs text-muted">{PROV_BY_ID[type]?.hint}</div></div>
        <button type="button" className="text-sm text-primary hover:underline" onClick={onBack}>← Trocar</button>
      </div>
      <Field label="Nome da conta" hint="Como aparece nos jobs. Ex.: Backups da empresa"><Input autoFocus value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} required /></Field>
      {web && (
        <div className="rounded-lg border border-border bg-bg p-3 text-muted">
          Uma janela {dbx ? 'do Dropbox' : od0 ? 'da Microsoft' : 'do Google'} vai abrir para você entrar e autorizar.{od0 ? '' : dbx ? ' O Coruja só enxerga a própria pasta dentro do seu Dropbox (Aplicativos › Coruja Backup).' : ' O Coruja só enxerga os arquivos que ele mesmo criar.'}{' '}
          {gd && defs.gdrive && <><button type="button" className="text-primary hover:underline" onClick={() => setMode('code')}>Prefiro usar um código</button>{' · '}</>}
          {!dbx && <button type="button" className="text-primary hover:underline" onClick={() => setMode('own')}>Usar o meu próprio aplicativo (avançado)</button>}
        </div>
      )}
      {std && (
        <div className="rounded-lg border border-border bg-bg p-3 text-muted">
          Vamos mostrar um <b>código</b> e um link do Google. Abra o link, digite o código e autorize a sua conta: não é preciso registrar aplicativo nem colar credenciais. O Coruja só enxerga os arquivos que ele mesmo criar.{' '}
          <button type="button" className="text-primary hover:underline" onClick={() => setMode('own')}>Usar o meu próprio aplicativo (avançado)</button>
        </div>
      )}
      {((gd && (defs.gdrive || defs.gdrive_web)) || (od0 && defs.onedrive_web)) && mode !== 'auto' && <button type="button" className="text-sm text-primary hover:underline" onClick={() => setMode('auto')}>← Voltar ao login com {who}</button>}
      {!noCreds && <Field label="Client ID (ID do aplicativo)"><Input className="font-mono" value={f.client_id} onChange={(e) => setF({ ...f, client_id: e.target.value })} required /></Field>}
      {noCreds ? null : od ? (
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label="Locatário (tenant)" hint="common = contas pessoais e corporativas. Ou o ID/domínio do seu locatário."><Input placeholder="common" value={f.tenant} onChange={(e) => setF({ ...f, tenant: e.target.value })} /></Field>
          <Field label="Client Secret (opcional)" hint="Só se o aplicativo for “confidencial”."><Input type="password" autoComplete="off" value={f.client_secret} onChange={(e) => setF({ ...f, client_secret: e.target.value })} /></Field>
        </div>
      ) : (
        <Field label="Client Secret"><Input type="password" autoComplete="off" value={f.client_secret} onChange={(e) => setF({ ...f, client_secret: e.target.value })} required /></Field>
      )}
      {!noCreds && <details className="rounded-lg border border-border bg-bg p-3">
        <summary className="cursor-pointer font-medium">Como obter o Client ID{od ? '' : ' e o Secret'}</summary>
        {od ? (
          <ol className="mt-2 list-decimal space-y-1 pl-5 text-muted">
            <li>No portal do Azure, abra <b>Microsoft Entra ID › Registros de aplicativo › Novo registro</b>.</li>
            <li>Tipos de conta: escolha o que combina com a sua conta (pessoal e/ou corporativa).</li>
            <li>Em <b>Autenticação</b>, ative <b>“Permitir fluxos de cliente público”</b> (necessário para o código de dispositivo).</li>
            <li>Em <b>Permissões de API</b> (Microsoft Graph, delegadas), adicione <b>Files.ReadWrite</b>, <b>User.Read</b> e <b>offline_access</b>.</li>
            <li>Copie o <b>ID do aplicativo (cliente)</b> para o campo acima.</li>
          </ol>
        ) : (
          <ol className="mt-2 list-decimal space-y-1 pl-5 text-muted">
            <li>No Google Cloud Console, crie um projeto e ative a <b>Google Drive API</b>.</li>
            <li>Em <b>Credenciais › Criar credenciais › ID do cliente OAuth</b>, escolha o tipo <b>“TVs e dispositivos de entrada limitada”</b>.</li>
            <li>Na tela de consentimento, adicione a sua conta como usuária de teste (ou publique o app).</li>
            <li>Copie o <b>ID do cliente</b> e a <b>chave secreta</b>. O acesso pedido é só <b>drive.file</b>: o Coruja Backup enxerga apenas os arquivos que ele mesmo cria.</li>
          </ol>
        )}
      </details>}
      <ErrorBox message={err} />
      <Button disabled={busy}>{web ? (busy ? `Aguardando ${who}…` : `Entrar com ${who}`) : 'Continuar'}</Button>
    </form>
  )
}

function Authorize({ id, name, device, onDone }: { id: number; name: string; device: DeviceInfo; onDone: () => void }) {
  const [status, setStatus] = useState('pending')
  const [err, setErr] = useState('')
  const done = useRef(false)
  useEffect(() => {
    const t = setInterval(async () => {
      if (done.current) return
      try {
        const r = await api<{ status: string; error?: string }>('POST', `/api/clouds/${id}/poll`)
        if (r.error) setErr(r.error); else setErr('')
        setStatus(r.status)
        if (r.status === 'connected') { done.current = true; onDone() }
        if (r.status === 'expired' || r.status === 'denied') done.current = true
      } catch (x) { setErr((x as ApiError).message) }
    }, Math.max(3, device.interval) * 1000)
    return () => clearInterval(t)
  }, [id, device.interval, onDone])
  return (
    <div className="space-y-4 text-sm">
      {status === 'expired' && <ErrorBox message="O código expirou. Feche esta janela e use “Reautorizar” na conta para gerar outro." />}
      {status === 'denied' && <ErrorBox message="O acesso foi negado na página do provedor." />}
      <p>Para conectar <b>{name}</b>, abra a página abaixo <b>em qualquer navegador</b>, entre com a conta que vai guardar os backups e digite o código:</p>
      <Field label="1. Abra"><CopyBox text={device.verification_uri} /></Field>
      <Field label="2. Digite o código"><div className="rounded-lg border border-border bg-bg p-4 text-center font-mono text-2xl tracking-widest">{device.user_code}</div></Field>
      <p className="text-muted">Esta janela confere sozinha a cada poucos segundos e fecha quando a autorização terminar. O código vale até {fmtDate(device.expires_at)}.</p>
      <ErrorBox message={err} />
    </div>
  )
}

/** TeamChoice (0.0.88): escolher uma equipe (a do storage novo, ou a troca de equipe pelo administrador). */
function TeamChoice({ title, teams, allowNone, initial = 0, hint, confirm, onClose, onPick }: {
  title: string; teams: Team[]; allowNone: boolean; initial?: number; hint: string; confirm: string; onClose: () => void; onPick: (team: number) => Promise<void>
}) {
  const [team, setTeam] = useState(initial)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const go = async () => {
    if (!allowNone && !team) return setErr('Escolha a equipe.')
    setBusy(true)
    try { await onPick(team) } catch (x) { setErr((x as ApiError).message); setBusy(false) }
  }
  return (
    <Modal title={title} onClose={onClose}>
      <div className="space-y-4">
        <p className="text-sm text-muted">{hint}</p>
        <Field label="Equipe">
          <select className="w-full rounded-lg border border-border bg-surface px-3 py-2" value={team} onChange={(e) => { setTeam(+e.target.value); setErr('') }}>
            <option value={0}>{allowNone ? 'Sem equipe' : 'Escolha…'}</option>
            {teams.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
          </select>
        </Field>
        <ErrorBox message={err} />
        <div className="flex justify-end gap-2">
          <Button variant="ghost" onClick={onClose}>Cancelar</Button>
          <Button onClick={go} disabled={busy}>{busy ? 'Salvando…' : confirm}</Button>
        </div>
      </div>
    </Modal>
  )
}
