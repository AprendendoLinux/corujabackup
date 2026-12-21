// Usuários › Active Directory: conexão (com teste em etapas), permissões por perfil e navegação no diretório.
import { FormEvent, useCallback, useEffect, useState } from 'react'
import { ROLE_LABEL, Team, api, ApiError } from '../api'
import { MappingTeams } from './Teams'
import { Badge, Button, Card, ErrorBox, Field, IconButton, Input, Spinner } from '../ui'
import { confirmar } from '../Dialogs'

type Role = 'admin' | 'operator' | 'viewer'
type Cfg = { enabled: boolean; host: string; port: number; security: string; domain: string; base_dn: string; bind_user: string; has_password: boolean; skip_verify: boolean; configured: boolean }
type Step = { name: string; ok: boolean; detail: string }
type Entry = { guid: string; dn: string; name: string; kind: 'ou' | 'container' | 'group' | 'user'; detail?: string; disabled?: boolean }
type Mapping = { id: number; guid: string; kind: 'group' | 'user'; name: string; dn: string; role: Role; all_teams?: boolean; team_ids?: number[] }

const ROLES: Role[] = ['admin', 'operator', 'viewer']
const ROLE_HINT: Record<Role, string> = {
  admin: 'Acesso completo, inclusive usuários, segurança e configurações.',
  operator: 'Agentes, jobs, storages e restaurações; sem as configurações administrativas.',
  viewer: 'Só consulta: painel, jobs, histórico e relatórios, sem executar nada.',
}
const SECURITY: [string, string, number][] = [['ldaps', 'LDAPS (TLS, recomendado)', 636], ['starttls', 'StartTLS', 389], ['none', 'Sem criptografia', 389]]

export default function ActiveDirectory() {
  const [cfg, setCfg] = useState<Cfg | null>(null)
  const [mappings, setMappings] = useState<Mapping[]>([])
  const [err, setErr] = useState('')
  const loadCfg = useCallback(() => { api<Cfg>('GET', '/api/ad/config').then(setCfg).catch((x) => setErr((x as ApiError).message)) }, [])
  const loadMappings = useCallback(() => { api<{ mappings: Mapping[] }>('GET', '/api/ad/mappings').then((r) => setMappings(r.mappings)).catch((x) => setErr((x as ApiError).message)) }, [])
  useEffect(() => { loadCfg(); loadMappings() }, [loadCfg, loadMappings])
  if (!cfg) return err ? <ErrorBox message={err} /> : <p className="text-sm text-muted">Carregando…</p>
  return (
    <div className="space-y-6">
      <ErrorBox message={err} />
      <Connection cfg={cfg} onSaved={loadCfg} />
      {cfg.configured ? (<>
        <Permissions mappings={mappings} reload={loadMappings} />
        <Browser mappings={mappings} reload={loadMappings} />
      </>) : <Card><p className="text-sm text-muted">Depois de testar e salvar a conexão, aparecem aqui o diretório (OUs, grupos e usuários) e as permissões.</p></Card>}
    </div>
  )
}

// ------------------------------------------------------------------ conexão

function Connection({ cfg, onSaved }: { cfg: Cfg; onSaved: () => void }) {
  const [f, setF] = useState({ ...cfg, bind_password: '' })
  const [steps, setSteps] = useState<Step[] | null>(null)
  const [testOK, setTestOK] = useState(false)
  const [busy, setBusy] = useState<'' | 'test' | 'save'>('')
  const [err, setErr] = useState('')
  const [msg, setMsg] = useState('')
  // depois de salva, a conexão fica recolhida num resumo (sem campos abertos); "Editar" reabre o formulário
  const [editing, setEditing] = useState(!cfg.configured)
  useEffect(() => { setF({ ...cfg, bind_password: '' }) }, [cfg])
  const set = (p: Partial<typeof f>) => { setF({ ...f, ...p }); setSteps(null); setTestOK(false); setMsg('') }
  const body = () => ({ enabled: f.enabled, host: f.host, port: Number(f.port) || 0, security: f.security, domain: f.domain, bind_user: f.bind_user, bind_password: f.bind_password, skip_verify: f.skip_verify })
  async function test() {
    setErr(''); setSteps(null); setBusy('test')
    try { const r = await api<{ ok: boolean; steps: Step[] }>('POST', '/api/ad/test', body()); setSteps(r.steps); setTestOK(r.ok) }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  async function save(e: FormEvent) {
    e.preventDefault(); setErr(''); setMsg('')
    if (!testOK && !(await confirmar({ title: 'Salvar sem testar?', message: 'A conexão não foi testada com estes dados (ou o teste falhou). Se estiver errada, ninguém entra pelo AD até ser corrigida; os usuários locais continuam entrando.', confirmLabel: 'Salvar assim mesmo' }))) return
    if (cfg.enabled && !f.enabled && !(await confirmar({ title: 'Desligar o login pelo AD?', message: 'Quem entrou pelo AD é desconectado e não consegue entrar de novo até o login ser religado. As permissões ficam guardadas.', confirmLabel: 'Desligar', danger: true }))) return
    setBusy('save')
    try { await api('PUT', '/api/ad/config', body()); setMsg('Conexão salva.'); setEditing(false); onSaved() }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  const portDefault = SECURITY.find(([k]) => k === f.security)?.[2] ?? 389
  const cancel = () => { setF({ ...cfg, bind_password: '' }); setSteps(null); setTestOK(false); setErr(''); setMsg(''); setEditing(false) }
  const testResult = steps && (
    <ol className="space-y-1.5 rounded-lg border border-border p-3 text-sm" aria-label="Resultado do teste">
      {steps.map((s, i) => (
        <li key={i} className="flex items-start gap-2">
          <span className={`mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-xs font-bold ${s.ok ? 'bg-ok/15 text-ok' : 'bg-danger/15 text-danger'}`}>{s.ok ? '✓' : '✕'}</span>
          <span className="min-w-0"><b>{s.name}</b>{s.detail && <span className={`block break-words ${s.ok ? 'text-muted' : 'text-danger'}`}>{s.detail}</span>}</span>
        </li>
      ))}
      {testOK && <li className="pt-1 font-medium text-ok">Conexão aprovada.</li>}
    </ol>
  )
  if (!editing) {
    const sec = SECURITY.find(([k]) => k === cfg.security)?.[1] ?? cfg.security
    return (
      <Card>
        <div className="space-y-4">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="min-w-0">
              <h2 className="font-semibold">Conexão com o Active Directory</h2>
              <p className="text-sm text-muted">Configurada. Os dados ficam ocultos; use <b>Editar</b> para mudar.</p>
            </div>
            <span className={`rounded-full px-3 py-1 text-xs font-semibold ${cfg.enabled ? 'bg-ok/15 text-ok' : 'bg-border text-muted'}`}>{cfg.enabled ? '● Login pelo AD ligado' : '○ Login pelo AD desligado'}</span>
          </div>
          <dl className="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-2">
            {([['Servidor', `${cfg.host}:${cfg.port}`], ['Segurança', sec + (cfg.security !== 'none' && cfg.skip_verify ? ' · aceita certificado não confiável' : '')], ['Domínio', cfg.domain], ['Usuário de consulta', cfg.bind_user], ['Senha', cfg.has_password ? 'salva (oculta)' : 'não informada']] as const).map(([k, v]) => (
              <div key={k} className="flex min-w-0 gap-2"><dt className="w-36 shrink-0 text-muted">{k}</dt><dd className="min-w-0 break-words font-medium">{v}</dd></div>
            ))}
          </dl>
          {testResult}
          <ErrorBox message={err} />
          {msg && <div className="rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-sm text-ok">{msg}</div>}
          <div className="flex flex-wrap gap-2">
            <Button type="button" onClick={() => { setMsg(''); setSteps(null); setEditing(true) }}>Editar</Button>
            <Button type="button" variant="ghost" onClick={test} disabled={busy !== ''}>{busy === 'test' ? 'Testando…' : 'Testar conexão'}</Button>
          </div>
        </div>
      </Card>
    )
  }
  return (
    <Card>
      <form onSubmit={save} className="space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h2 className="font-semibold">Conexão com o Active Directory</h2>
            <p className="max-w-3xl text-sm text-muted">Os usuários entram com o login do Windows (<span className="font-mono">usuario</span>, <span className="font-mono">DOMINIO\usuario</span> ou <span className="font-mono">usuario@dominio</span>) e recebem o perfil das permissões abaixo. Os usuários locais continuam entrando, mesmo se o AD estiver fora do ar. A conexão também completa o <b>nome</b> e o <b>e-mail</b> de quem entra pelo login da empresa (AD FS, Entra ID) quando o provedor não manda esses dados, mesmo com o login pelo AD desligado.</p>
          </div>
          <label className="flex items-center gap-2 text-sm font-medium"><input type="checkbox" checked={f.enabled} onChange={(e) => set({ enabled: e.target.checked })} /> Permitir login pelo AD</label>
        </div>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <div className="sm:col-span-2"><Field label="Servidor (IP ou nome)" hint="De preferência o nome do controlador de domínio (o certificado é emitido para ele)."><Input value={f.host} onChange={(e) => set({ host: e.target.value })} placeholder="dc1.empresa.local" required /></Field></div>
          <Field label="Segurança">
            <select className="w-full rounded-lg border border-border bg-surface px-3 py-2" value={f.security}
              onChange={(e) => { const sec = SECURITY.find(([k]) => k === e.target.value)!; const wasDefault = !f.port || SECURITY.some(([, , p]) => p === Number(f.port)); set({ security: sec[0], port: wasDefault ? sec[2] : f.port }) }}>
              {SECURITY.map(([k, l]) => <option key={k} value={k}>{l}</option>)}
            </select>
          </Field>
          <Field label="Porta" hint={`Padrão: ${portDefault}`}><Input type="number" min={1} max={65535} value={f.port || ''} onChange={(e) => set({ port: Number(e.target.value) })} placeholder={String(portDefault)} /></Field>
          <div className="sm:col-span-2"><Field label="Domínio" hint="O nome DNS do domínio do AD. Usuários e grupos são procurados no domínio inteiro."><Input value={f.domain} onChange={(e) => set({ domain: e.target.value })} placeholder="empresa.local" required /></Field></div>
          <div><Field label="Usuário de consulta" hint="Uma conta comum do AD basta (só lê o diretório). Ex.: svc-coruja"><Input autoComplete="off" value={f.bind_user} onChange={(e) => set({ bind_user: e.target.value })} required /></Field></div>
          <div><Field label="Senha" hint={cfg.has_password ? 'Senha salva. Deixe vazio para manter.' : 'Fica cifrada no banco; nunca é mostrada de novo.'}><Input type="password" autoComplete="new-password" value={f.bind_password} onChange={(e) => set({ bind_password: e.target.value })} placeholder={cfg.has_password ? '••••••••' : ''} /></Field></div>
        </div>
        {f.security !== 'none' && <label className="flex items-start gap-2 text-sm"><input type="checkbox" className="mt-1" checked={f.skip_verify} onChange={(e) => set({ skip_verify: e.target.checked })} /><span>Aceitar certificado não confiável <span className="text-muted">(certificado da própria empresa ou autoassinado; a conexão continua cifrada, mas sem conferir quem é o servidor)</span></span></label>}
        {f.security === 'none' && <div className="rounded-lg border border-danger/40 bg-danger/10 px-3 py-2 text-sm text-danger">Sem criptografia, a senha da conta de consulta e a de quem faz login trafegam abertas na rede. Use só em testes; muitos ADs nem aceitam login assim.</div>}
        {testResult}
        <ErrorBox message={err} />
        {msg && <div className="rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-sm text-ok">{msg}</div>}
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant="ghost" onClick={test} disabled={busy !== ''}>{busy === 'test' ? 'Testando…' : 'Testar conexão'}</Button>
          <Button disabled={busy !== ''}>{busy === 'save' ? 'Salvando…' : 'Salvar'}</Button>
          {cfg.configured && <Button type="button" variant="ghost" onClick={cancel} disabled={busy !== ''}>Cancelar</Button>}
        </div>
      </form>
    </Card>
  )
}

// ------------------------------------------------------------------ permissões

function KindIcon({ kind }: { kind: Entry['kind'] }) {
  const common = { viewBox: '0 0 24 24', className: 'h-4 w-4 shrink-0', fill: 'none', stroke: 'currentColor', strokeWidth: 1.8, strokeLinecap: 'round' as const, strokeLinejoin: 'round' as const, 'aria-hidden': true }
  switch (kind) {
    case 'group': return <svg {...common} className="h-4 w-4 shrink-0 text-primary"><path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2" /><circle cx="9" cy="7" r="4" /><path d="M22 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75" /></svg>
    case 'user': return <svg {...common} className="h-4 w-4 shrink-0 text-muted"><circle cx="12" cy="8" r="4" /><path d="M4 21v-1a6 6 0 0 1 6-6h4a6 6 0 0 1 6 6v1" /></svg>
    default: return <svg viewBox="0 0 20 20" className="h-4 w-4 shrink-0 text-accent" fill="currentColor" aria-hidden="true"><path d="M2 5a2 2 0 0 1 2-2h3.6c.5 0 1 .2 1.4.6L10.4 5H16a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5z" /></svg>
  }
}

function Permissions({ mappings, reload }: { mappings: Mapping[]; reload: () => void }) {
  const [err, setErr] = useState('')
  const [teams, setTeams] = useState<Team[]>([])
  useEffect(() => { api<{ teams: Team[] }>('GET', '/api/teams').then((r) => setTeams(r.teams)).catch(() => {}) }, [])
  async function act(fn: () => Promise<unknown>) { try { await fn(); setErr(''); reload() } catch (x) { setErr((x as ApiError).message) } }
  return (
    <Card>
      <h2 className="font-semibold">Permissões</h2>
      <p className="mb-4 max-w-3xl text-sm text-muted">Grupos e usuários do AD que podem entrar, e com qual perfil. Quem estiver em mais de um recebe o maior perfil; grupos dentro de grupos também contam. Quem não estiver em nenhum não entra. Mudar uma permissão desconecta quem entrou pelo AD (o novo perfil vale no próximo login).{teams.length > 0 && <> Cada permissão também diz que <b>equipes</b> a pessoa vê (clique nas equipes, embaixo do nome); com mais de uma, as equipes somam.</>}</p>
      <ErrorBox message={err} />
      <div className="grid gap-4 lg:grid-cols-3">
        {ROLES.map((role) => {
          const list = mappings.filter((m) => m.role === role)
          return (
            <section key={role} className="min-w-0 rounded-xl border border-border p-3">
              <h3 className="font-medium">{ROLE_LABEL[role]}</h3>
              <p className="mb-2 text-xs text-muted">{ROLE_HINT[role]}</p>
              {list.length === 0 ? <p className="py-2 text-sm text-muted">Ninguém ainda. Use o diretório abaixo.</p> : (
                <ul className="space-y-1.5">
                  {list.map((m) => (
                    <li key={m.id} className="space-y-1.5 rounded-lg bg-bg px-2.5 py-2 text-sm">
                      <div className="flex min-w-0 items-start gap-2">
                        <span className="mt-0.5"><KindIcon kind={m.kind} /></span>
                        <span className="min-w-0 flex-1"><span className="block break-words font-medium">{m.name}</span><span className="block truncate text-xs text-muted" title={m.dn}>{m.kind === 'group' ? 'Grupo' : 'Usuário'} · {m.dn}</span></span>
                      </div>
                      <div className="flex items-center justify-end gap-1">
                      <span className="mr-auto min-w-0"><MappingTeams name={m.name} role={m.role} allTeams={m.all_teams} teamIds={m.team_ids} teams={teams} onSave={(all, ids) => api('PATCH', `/api/ad/mappings/${m.id}`, { all_teams: all, team_ids: ids }).then(reload)} /></span>
                      <select aria-label={`Perfil de ${m.name}`} className="rounded-md border border-border bg-surface px-1.5 py-1 text-xs" value={m.role} onChange={(e) => act(() => api('PATCH', `/api/ad/mappings/${m.id}`, { role: e.target.value }))}>
                        {ROLES.map((r) => <option key={r} value={r}>{ROLE_LABEL[r]}</option>)}
                      </select>
                      <IconButton icon="excluir" tone="danger" label={`Remover ${m.name}`} onClick={async () => await confirmar({ title: `Remover o acesso de ${m.name}?`, message: m.kind === 'group' ? 'Os membros desse grupo deixam de entrar (a menos que tenham outra permissão).' : 'Esse usuário deixa de entrar (a menos que esteja num grupo com permissão).', confirmLabel: 'Remover', danger: true }) && act(() => api('DELETE', `/api/ad/mappings/${m.id}`))} />
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </section>
          )
        })}
      </div>
      <CheckAccess />
    </Card>
  )
}

/** Confere que perfil um login receberia, sem a senha dele. */
function CheckAccess() {
  const [login, setLogin] = useState('')
  const [res, setRes] = useState<{ login: string; name: string; role: string; matched: Mapping[]; groups: number; disabled: boolean } | null>(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  async function check(e: FormEvent) {
    e.preventDefault(); setErr(''); setRes(null); setBusy(true)
    try { setRes(await api('POST', '/api/ad/check', { login })) } catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  return (
    <form onSubmit={check} className="mt-4 space-y-2 border-t border-border pt-4">
      <span className="block text-sm font-medium">Conferir o acesso de um usuário</span>
      <div className="flex max-w-xl gap-2">
        <Input value={login} onChange={(e) => { setLogin(e.target.value); setRes(null) }} placeholder="login do Windows (ex.: ana.souza)" aria-label="Login para conferir" />
        <Button variant="ghost" disabled={busy || login.trim().length < 2}>{busy ? 'Conferindo…' : 'Conferir'}</Button>
      </div>
      <ErrorBox message={err} />
      {res && (
        <div className={`rounded-lg border px-3 py-2 text-sm ${res.role && !res.disabled ? 'border-ok/40 bg-ok/10' : 'border-danger/40 bg-danger/10'}`}>
          <b>{res.name || res.login}</b> <span className="font-mono text-xs text-muted">{res.login}</span> · {res.groups} grupo(s) no AD
          {res.disabled ? <span className="block text-danger">A conta está desativada no AD: não entra.</span>
            : res.role ? <span className="block">Entra como <b>{ROLE_LABEL[res.role as Role]}</b>, por: {res.matched.map((m) => `${m.kind === 'group' ? 'grupo' : 'usuário'} ${m.name} (${ROLE_LABEL[m.role]})`).join('; ')}.</span>
            : <span className="block text-danger">Não está em nenhuma permissão: não entra.</span>}
        </div>
      )}
    </form>
  )
}

// ------------------------------------------------------------------ diretório

function Browser({ mappings, reload }: { mappings: Mapping[]; reload: () => void }) {
  const [q, setQ] = useState('')
  const [results, setResults] = useState<Entry[] | null>(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const roleOf = (guid: string) => mappings.find((m) => m.guid === guid)?.role
  async function search(e: FormEvent) {
    e.preventDefault(); setErr(''); setBusy(true)
    try { setResults((await api<{ entries: Entry[] }>('GET', `/api/ad/search?q=${encodeURIComponent(q)}`)).entries) } catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  async function grant(e: Entry, role: Role) {
    setErr('')
    try { await api('POST', '/api/ad/mappings', { guid: e.guid, role }); reload() } catch (x) { setErr((x as ApiError).message) }
  }
  return (
    <Card>
      <h2 className="font-semibold">Diretório</h2>
      <p className="mb-3 text-sm text-muted">Navegue pelas OUs ou busque pelo nome e dê acesso a grupos ou usuários. Dar acesso a grupos é o mais prático: quem entrar ou sair do grupo no AD ganha ou perde o acesso sozinho.</p>
      <form onSubmit={search} className="mb-3 flex max-w-xl gap-2">
        <Input value={q} onChange={(e) => { setQ(e.target.value); if (!e.target.value) setResults(null) }} placeholder="Buscar grupo ou usuário (nome, login ou e-mail)" aria-label="Buscar no diretório" />
        <Button variant="ghost" disabled={busy || q.trim().length < 2}>{busy ? 'Buscando…' : 'Buscar'}</Button>
      </form>
      <ErrorBox message={err} />
      {results ? (
        <div className="rounded-lg border border-border p-1.5">
          <div className="flex items-center justify-between px-2 py-1 text-xs text-muted"><span>{results.length} resultado(s){results.length === 50 && ' (mostrando os 50 primeiros: refine a busca)'}</span><button type="button" className="text-primary hover:underline" onClick={() => { setResults(null); setQ('') }}>Voltar à árvore</button></div>
          {results.length === 0 ? <p className="px-2 py-3 text-sm text-muted">Nada encontrado.</p> : results.map((e) => <Row key={e.guid} e={e} depth={0} role={roleOf(e.guid)} onGrant={grant} showPath />)}
        </div>
      ) : (
        <div className="scroll-fino max-h-[60vh] overflow-auto rounded-lg border border-border p-1.5" role="tree" aria-label="Diretório do AD">
          <Node dn="" depth={-1} roleOf={roleOf} onGrant={grant} />
        </div>
      )}
    </Card>
  )
}

/** Um nível da árvore, carregado quando é aberto. */
function Node({ dn, depth, roleOf, onGrant }: { dn: string; depth: number; roleOf: (g: string) => Role | undefined; onGrant: (e: Entry, r: Role) => void }) {
  const [entries, setEntries] = useState<Entry[] | null>(null)
  const [truncated, setTruncated] = useState(false)
  const [err, setErr] = useState('')
  useEffect(() => {
    api<{ entries: Entry[]; truncated: boolean }>('GET', `/api/ad/tree?dn=${encodeURIComponent(dn)}`)
      .then((r) => { setEntries(r.entries); setTruncated(r.truncated) }).catch((x) => setErr((x as ApiError).message))
  }, [dn])
  if (err) return <p className="px-2 py-1.5 text-sm text-danger" style={{ paddingLeft: (depth + 1) * 18 + 8 }}>{err}</p>
  if (!entries) return <p className="flex items-center gap-2 px-2 py-1.5 text-sm text-muted" style={{ paddingLeft: (depth + 1) * 18 + 8 }}><Spinner /> Carregando…</p>
  return (
    <>
      {entries.length === 0 && <p className="px-2 py-1.5 text-sm text-muted" style={{ paddingLeft: (depth + 1) * 18 + 8 }}>Vazio.</p>}
      {entries.map((e) => <Branch key={e.guid} e={e} depth={depth + 1} roleOf={roleOf} onGrant={onGrant} />)}
      {truncated && <p className="px-2 py-1.5 text-xs text-muted" style={{ paddingLeft: (depth + 1) * 18 + 8 }}>Há mais itens aqui do que a árvore mostra: use a busca.</p>}
    </>
  )
}

function Branch({ e, depth, roleOf, onGrant }: { e: Entry; depth: number; roleOf: (g: string) => Role | undefined; onGrant: (e: Entry, r: Role) => void }) {
  const [open, setOpen] = useState(false)
  const folder = e.kind === 'ou' || e.kind === 'container'
  return (
    <div role="treeitem" aria-expanded={folder ? open : undefined}>
      <Row e={e} depth={depth} role={roleOf(e.guid)} onGrant={onGrant} open={open} onToggle={folder ? () => setOpen(!open) : undefined} />
      {folder && open && <div role="group"><Node dn={e.dn} depth={depth} roleOf={roleOf} onGrant={onGrant} /></div>}
    </div>
  )
}

function Row({ e, depth, role, onGrant, open, onToggle, showPath }: { e: Entry; depth: number; role?: Role; onGrant: (e: Entry, r: Role) => void; open?: boolean; onToggle?: () => void; showPath?: boolean }) {
  const grantable = e.kind === 'group' || e.kind === 'user'
  return (
    <div className="group flex min-h-9 items-center gap-2 rounded-md px-2 py-1 text-sm hover:bg-bg" style={{ paddingLeft: depth * 18 + 8 }}>
      {onToggle ? (
        <button type="button" onClick={onToggle} aria-label={open ? `Recolher ${e.name}` : `Abrir ${e.name}`} className="flex min-w-0 flex-1 items-center gap-2 text-left">
          <span className={`inline-block w-3 shrink-0 text-muted transition ${open ? 'rotate-90' : ''}`}>▸</span><KindIcon kind={e.kind} /><span className="truncate font-medium">{e.name}</span>
          {e.detail && <span className="hidden truncate text-xs text-muted sm:inline">{e.detail}</span>}
        </button>
      ) : (
        <span className="flex min-w-0 flex-1 items-center gap-2">
          {!showPath && <span className="inline-block w-3 shrink-0" />}<KindIcon kind={e.kind} />
          <span className="min-w-0"><span className={`block truncate max-sm:whitespace-normal max-sm:break-words ${e.disabled ? 'text-muted line-through' : ''}`}>{e.name}</span>
            <span className="block truncate text-xs text-muted" title={showPath ? e.dn : undefined}>{[e.kind === 'user' ? e.detail : e.detail || 'Grupo', showPath ? e.dn : ''].filter(Boolean).join(' · ')}{e.disabled ? ' · desativado no AD' : ''}</span></span>
        </span>
      )}
      {grantable && (role
        ? <Badge tone="ok">{ROLE_LABEL[role]}</Badge>
        : <select aria-label={`Dar acesso a ${e.name}`} value="" className="shrink-0 rounded-md border border-border bg-surface px-1.5 py-1 text-xs text-primary" onChange={(ev) => ev.target.value && onGrant(e, ev.target.value as Role)}>
            <option value="">Dar acesso…</option>
            {ROLES.map((r) => <option key={r} value={r}>{ROLE_LABEL[r]}</option>)}
          </select>)}
    </div>
  )
}
