// Usuários › OAuth / OpenID Connect: provedores de login federado (AD FS, Entra ID, Google, Keycloak ou outro), com
// modelos, teste de conexão, teste de login (mostra os grupos que o provedor manda) e permissões por grupo, usuário ou
// domínio do e-mail.
import { FormEvent, ReactNode, useCallback, useEffect, useState } from 'react'
import { ROLE_LABEL, Team, api, ApiError } from '../api'
import { MappingTeams } from './Teams'
import { Badge, Button, Card, CopyBox, ErrorBox, Field, IconButton, Input } from '../ui'
import { confirmar } from '../Dialogs'

type Role = 'admin' | 'operator' | 'viewer'
type Kind = 'adfs' | 'entra' | 'google' | 'keycloak' | 'generic'
type Mode = 'password' | 'redirect'
export type FedProvider = { id: number; name: string; kind: Kind; enabled: boolean; issuer: string; client_id: string; has_secret: boolean; scopes: string; username_claim: string; groups_claim: string; domains: string[]; login: Mode; login_domain: string; mappings: number; users: number }
type FedInfo = { base_url: string; callback: string; providers: FedProvider[] }
type Step = { name: string; ok: boolean; detail?: string }
type Mapping = { id: number; kind: 'group' | 'user' | 'domain'; value: string; role: Role; all_teams?: boolean; team_ids?: number[] }
type TestResult = { ok: boolean; error?: string; provider_id: number; subject?: string; username?: string; email?: string; email_verified?: boolean; name?: string; groups?: string[]; groups_claim?: string; groups_overage?: boolean; domain_ok?: boolean; role?: Role | ''; matched?: Mapping[]; claims?: Record<string, unknown> }

const ROLES: Role[] = ['admin', 'operator', 'viewer']
const sel = 'w-full rounded-lg border border-border bg-surface px-3 py-2'

export const KIND_LABEL: Record<Kind, string> = { adfs: 'AD FS (Windows Server)', entra: 'Microsoft Entra ID', google: 'Google', keycloak: 'Keycloak', generic: 'Outro (preencher à mão)' }
const MAP_KIND: Record<Mapping['kind'], string> = { group: 'Grupo', user: 'Usuário', domain: 'Domínio' }

// Form é o que a tela edita: os campos de ajuda (servidor, locatário, realm) montam o emissor.
type Form = {
  id: number; name: string; kind: Kind; enabled: boolean; client_id: string; client_secret: string; scopes: string; username_claim: string; groups_claim: string; domains: string; login: Mode; login_domain: string
  host: string; tenant: string; realm: string; issuer: string; manual: boolean
}

const TEMPLATE: Record<Kind, Partial<Form>> = {
  adfs: { name: 'Entrar com a conta da empresa', scopes: 'openid profile email allatclaims', username_claim: 'upn', groups_claim: 'group' },
  entra: { name: 'Entrar com Microsoft', scopes: 'openid profile email', username_claim: 'preferred_username', groups_claim: 'groups' },
  google: { name: 'Entrar com Google', scopes: 'openid profile email', username_claim: 'email', groups_claim: '' },
  keycloak: { name: 'Entrar com Keycloak', scopes: 'openid profile email', username_claim: 'preferred_username', groups_claim: 'groups' },
  generic: { name: 'Entrar com a conta da empresa', scopes: 'openid profile email', username_claim: 'preferred_username', groups_claim: 'groups' },
}

function issuerOf(f: Form): string {
  if (f.manual) return f.issuer.trim()
  const host = f.host.trim().replace(/^https?:\/\//, '').replace(/\/+$/, '')
  switch (f.kind) {
    case 'adfs': return host ? `https://${host.replace(/\/adfs$/i, '')}/adfs` : ''
    case 'entra': return f.tenant.trim() ? `https://login.microsoftonline.com/${f.tenant.trim()}/v2.0` : ''
    case 'google': return 'https://accounts.google.com'
    case 'keycloak': {
      const base = f.host.trim().replace(/\/+$/, '')
      return base && f.realm.trim() ? `${/^https?:\/\//.test(base) ? base : 'https://' + base}/realms/${f.realm.trim()}` : ''
    }
  }
  return f.issuer.trim()
}

// formOf volta da configuração gravada para os campos de ajuda (se o emissor tiver o formato do modelo).
function formOf(p: FedProvider): Form {
  const f: Form = { id: p.id, name: p.name, kind: p.kind, enabled: p.enabled, client_id: p.client_id, client_secret: '', scopes: p.scopes, username_claim: p.username_claim, groups_claim: p.groups_claim, domains: p.domains.join(', '), login: p.login, login_domain: p.login_domain, host: '', tenant: '', realm: '', issuer: p.issuer, manual: false }
  let m: RegExpMatchArray | null
  if (p.kind === 'adfs' && (m = p.issuer.match(/^https:\/\/([^/]+)\/adfs$/i))) f.host = m[1]
  else if (p.kind === 'entra' && (m = p.issuer.match(/^https:\/\/login\.microsoftonline\.com\/([^/]+)\/v2\.0$/))) f.tenant = m[1]
  else if (p.kind === 'keycloak' && (m = p.issuer.match(/^(https?:\/\/.+)\/realms\/([^/]+)$/))) { f.host = m[1]; f.realm = m[2] }
  else if (p.kind === 'google' && p.issuer === 'https://accounts.google.com') { /* fixo */ }
  else f.manual = true
  return f
}

function newForm(kind: Kind): Form {
  return { id: 0, name: '', kind, enabled: true, client_id: '', client_secret: '', scopes: '', username_claim: '', groups_claim: '', domains: '', login: kind === 'google' ? 'redirect' : 'password', login_domain: '', host: '', tenant: '', realm: '', issuer: '', manual: kind === 'generic', ...TEMPLATE[kind] } as Form
}

function bodyOf(f: Form) {
  return {
    id: f.id, name: f.name, kind: f.kind, enabled: f.enabled, issuer: issuerOf(f), client_id: f.client_id, client_secret: f.client_secret,
    scopes: f.scopes, username_claim: f.username_claim, groups_claim: f.groups_claim, domains: f.domains.split(/[,;\s]+/).filter(Boolean), login: f.login, login_domain: f.login_domain,
  }
}

function Steps({ steps, ok }: { steps: Step[]; ok: boolean }) {
  return (
    <ol className="space-y-1.5 rounded-lg border border-border p-3 text-sm" aria-label="Resultado do teste">
      {steps.map((s, i) => (
        <li key={i} className="flex items-start gap-2">
          <span className={`mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-xs font-bold ${s.ok ? 'bg-ok/15 text-ok' : 'bg-danger/15 text-danger'}`}>{s.ok ? '✓' : '✕'}</span>
          <span className="min-w-0"><b>{s.name}</b>{s.detail && <span className={`block break-words ${s.ok ? 'text-muted' : 'text-danger'}`}>{s.detail}</span>}</span>
        </li>
      ))}
      {ok && <li className="pt-1 font-medium text-ok">Configuração aprovada. Depois de salvar, use <b>Testar login</b> para ver os grupos que chegam.</li>}
    </ol>
  )
}

export default function Federation() {
  const [info, setInfo] = useState<FedInfo | null>(null)
  const [err, setErr] = useState('')
  const [adding, setAdding] = useState<Kind | null>(null)
  const [pick, setPick] = useState<Kind>('adfs')
  const [result, setResult] = useState<TestResult | null>(null)
  const load = useCallback(() => { api<FedInfo>('GET', '/api/fed').then(setInfo).catch((x) => setErr((x as ApiError).message)) }, [])
  useEffect(load, [load])
  // volta do "Testar login": #/usuarios?aba=oidc&teste=<token>
  useEffect(() => {
    const q = new URLSearchParams(window.location.hash.split('?')[1] ?? '')
    const tok = q.get('teste')
    if (!tok) return
    window.history.replaceState(null, '', '#/usuarios?aba=oidc')
    api<TestResult>('GET', `/api/fed/test-result/${encodeURIComponent(tok)}`).then(setResult).catch((x) => setErr((x as ApiError).message))
  }, [])
  if (!info) return err ? <ErrorBox message={err} /> : <p className="text-sm text-muted">Carregando…</p>
  return (
    <div className="space-y-6">
      <ErrorBox message={err} />
      <Card>
        <div className="space-y-3">
          <div>
            <h2 className="font-semibold">Login corporativo (OAuth / OpenID Connect)</h2>
            <p className="max-w-3xl text-sm text-muted">As pessoas entram com a conta da empresa (AD FS, Microsoft Entra ID, Keycloak…) ou do Google. No modo <b>usuário e senha</b>, a pessoa digita o login e a senha na própria tela do Coruja, que os manda ao provedor para conferir (nada fica gravado). No modo <b>botão</b>, ela entra pelo site do provedor (é o jeito do Google e de quem usa o MFA do provedor). O perfil vem das permissões, como no AD, e os usuários locais continuam entrando normalmente.</p>
          </div>
          {info.base_url ? (
            <div>
              <span className="mb-1 block text-sm font-medium">Endereço de retorno (cadastre no provedor; usado no modo botão)</span>
              <CopyBox text={info.callback} />
              <p className="mt-1 text-xs text-muted">Também chamado de <i>redirect URI</i> ou <i>URI de redirecionamento</i>. Sai do endereço público do sistema, em <a className="text-primary hover:underline" href="#/sistema">Administração › Sistema</a>.</p>
            </div>
          ) : (
            <div className="rounded-lg border border-accent/60 bg-accent/10 px-3 py-2 text-sm">
              <b>Falta o endereço público do sistema.</b> No modo botão, o provedor devolve a pessoa para o Coruja por ele: configure-o em <a className="font-medium text-primary hover:underline" href="#/sistema">Administração › Sistema</a> (ex.: https://backup.suaempresa.com.br). O modo usuário e senha funciona sem ele.
            </div>
          )}
        </div>
      </Card>

      {result && <TestPanel r={result} providers={info.providers} onClose={() => setResult(null)} onChanged={load} />}

      {info.providers.map((p) => <ProviderCard key={p.id} p={p} info={info} reload={load} onResult={setResult} />)}

      {adding ? (
        <Editor form={newForm(adding)} info={info} onCancel={() => setAdding(null)} onSaved={() => { setAdding(null); load() }} />
      ) : (
        <Card>
          <div className="space-y-3">
            <div>
              <h2 className="font-semibold">Adicionar provedor</h2>
              {info.providers.length === 0 && <p className="text-sm text-muted">Nenhum provedor ainda. Escolha um modelo para começar: os campos já vêm preenchidos com o que cada um costuma usar.</p>}
            </div>
            <div className="flex flex-wrap items-end gap-2">
              <div className="min-w-0 basis-64"><Field label="Modelo">
                <select className={sel} value={pick} onChange={(e) => setPick(e.target.value as Kind)}>
                  {(Object.keys(KIND_LABEL) as Kind[]).map((k) => <option key={k} value={k}>{KIND_LABEL[k]}</option>)}
                </select>
              </Field></div>
              <Button type="button" onClick={() => setAdding(pick)}>+ Adicionar</Button>
            </div>
          </div>
        </Card>
      )}
    </div>
  )
}

// ------------------------------------------------------------------ provedor (resumo recolhido)

function ProviderCard({ p, info, reload, onResult }: { p: FedProvider; info: FedInfo; reload: () => void; onResult: (r: TestResult) => void }) {
  const [editing, setEditing] = useState(false)
  const [trying, setTrying] = useState(false)
  const [steps, setSteps] = useState<{ steps: Step[]; ok: boolean } | null>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  if (editing) return <Editor form={formOf(p)} info={info} hasSecret={p.has_secret} onCancel={() => setEditing(false)} onSaved={() => { setEditing(false); reload() }} />
  async function test() {
    setBusy(true); setErr(''); setSteps(null)
    try { setSteps(await api<{ ok: boolean; steps: Step[] }>('POST', '/api/fed/test', { ...bodyOf(formOf(p)), client_secret: '' })) }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  async function remove() {
    const users = p.users > 0 ? ` Os ${p.users} usuário(s) que entram por ele ficam desativados (o histórico deles continua).` : ''
    if (!(await confirmar({ title: `Remover "${p.name}"?`, message: `O botão some da tela de login e as permissões dele são apagadas.${users}`, confirmLabel: 'Remover', danger: true }))) return
    try { await api('DELETE', `/api/fed/providers/${p.id}`); reload() } catch (x) { setErr((x as ApiError).message) }
  }
  const rows: [string, string][] = [
    ['Tipo', KIND_LABEL[p.kind]], ['Emissor', p.issuer], ['ID do cliente', p.client_id], ['Segredo', p.has_secret ? 'salvo (oculto)' : 'nenhum (cliente público)'],
    ['Como entra', p.login === 'password' ? 'usuário e senha na tela do Coruja' : 'botão (site do provedor)'],
    ['Grupos', p.groups_claim ? `declaração "${p.groups_claim}"` : 'não usa (permissões por usuário ou domínio)'], ['Usuário', `declaração "${p.username_claim}"`],
  ]
  if (p.login === 'password' && p.login_domain) rows.push(['Domínio', `quem digitar só o usuário vira usuario@${p.login_domain}`])
  if (p.domains.length) rows.push(['Domínios', p.domains.join(', ')])
  return (
    <Card>
      <div className="space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0">
            <h2 className="font-semibold">{p.name}</h2>
            <p className="text-sm text-muted">{KIND_LABEL[p.kind]} · {p.users} usuário(s) · configurado; use <b>Editar</b> para mudar.</p>
          </div>
          <span className={`rounded-full px-3 py-1 text-xs font-semibold ${p.enabled ? 'bg-ok/15 text-ok' : 'bg-border text-muted'}`}>{!p.enabled ? '○ Desligado' : p.login === 'password' ? '● Ligado · aceita login pela tela' : '● Ligado · botão na tela de login'}</span>
        </div>
        <dl className="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-2">
          {rows.map(([k, v]) => <div key={k} className="flex min-w-0 gap-2"><dt className="w-28 shrink-0 text-muted">{k}</dt><dd className="min-w-0 break-words font-medium">{v}</dd></div>)}
        </dl>
        {steps && <Steps steps={steps.steps} ok={steps.ok} />}
        <ErrorBox message={err} />
        {trying && <TryLogin p={p} onResult={(r) => { setTrying(false); onResult(r) }} onCancel={() => setTrying(false)} />}
        <div className="flex flex-wrap gap-2">
          <Button type="button" onClick={() => { setSteps(null); setEditing(true) }}>Editar</Button>
          <Button type="button" variant="ghost" onClick={test} disabled={busy}>{busy ? 'Testando…' : 'Testar conexão'}</Button>
          {p.login === 'password'
            ? <Button type="button" variant="ghost" onClick={() => setTrying(!trying)} title="Confere um usuário e senha no provedor e mostra o que ele mandou (sem abrir sessão)">Testar login</Button>
            : <Button type="button" variant="ghost" disabled={!info.base_url} title={info.base_url ? 'Faz um login de verdade no provedor e mostra o que ele mandou (sem abrir sessão)' : 'Configure antes o endereço público do sistema'}
              onClick={() => { window.location.href = `/auth/oidc/${p.id}/start?test=1` }}>Testar login</Button>}
          <Button type="button" variant="ghost" onClick={remove}>Remover</Button>
        </div>
        <Permissions p={p} onChanged={reload} />
      </div>
    </Card>
  )
}

// TryLogin é o "Testar login" do modo usuário e senha: a senha vai ao provedor e não é gravada.
function TryLogin({ p, onResult, onCancel }: { p: FedProvider; onResult: (r: TestResult) => void; onCancel: () => void }) {
  const [f, setF] = useState({ username: '', password: '' })
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  async function go(e: FormEvent) {
    e.preventDefault(); setBusy(true); setErr('')
    try {
      const r = await api<TestResult>('POST', `/api/fed/providers/${p.id}/test-login`, f)
      if (r.ok) onResult(r); else setErr(r.error ?? 'o teste falhou')
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  return (
    <form onSubmit={go} className="space-y-3 rounded-lg border border-border p-3">
      <p className="text-sm text-muted">Digite uma conta da empresa para ver o que {p.name} manda (grupos inclusive). Nenhuma sessão é aberta e a senha não é gravada.</p>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="Usuário" hint={p.login_domain ? `Sem domínio, vira usuario@${p.login_domain}.` : 'Como a pessoa digita na tela de login.'}><Input autoComplete="off" autoCapitalize="none" spellCheck={false} value={f.username} onChange={(e) => setF({ ...f, username: e.target.value })} required /></Field>
        <Field label="Senha"><Input type="password" autoComplete="new-password" value={f.password} onChange={(e) => setF({ ...f, password: e.target.value })} required /></Field>
      </div>
      <ErrorBox message={err} />
      <div className="flex flex-wrap gap-2">
        <Button disabled={busy}>{busy ? 'Testando…' : 'Testar'}</Button>
        <Button type="button" variant="ghost" onClick={onCancel} disabled={busy}>Cancelar</Button>
      </div>
    </form>
  )
}

// ------------------------------------------------------------------ edição

function Editor({ form, info, hasSecret, onCancel, onSaved }: { form: Form; info: FedInfo; hasSecret?: boolean; onCancel: () => void; onSaved: () => void }) {
  const [f, setF] = useState<Form>(form)
  const [steps, setSteps] = useState<{ steps: Step[]; ok: boolean } | null>(null)
  const [busy, setBusy] = useState<'' | 'test' | 'save'>('')
  const [err, setErr] = useState('')
  const [adv, setAdv] = useState(form.manual)
  const set = (p: Partial<Form>) => { setF({ ...f, ...p }); setSteps(null) }
  const k = f.kind
  async function test() {
    setBusy('test'); setErr(''); setSteps(null)
    try { setSteps(await api<{ ok: boolean; steps: Step[] }>('POST', '/api/fed/test', bodyOf(f))) }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  async function save(e: FormEvent) {
    e.preventDefault(); setErr('')
    if (!steps?.ok && !(await confirmar({ title: 'Salvar sem testar?', message: 'A configuração não foi testada (ou o teste falhou). Se estiver errada, o login pela empresa não funciona; os usuários locais continuam entrando.', confirmLabel: 'Salvar assim mesmo' }))) return
    setBusy('save')
    try {
      if (f.id) await api('PUT', `/api/fed/providers/${f.id}`, bodyOf(f))
      else await api('POST', '/api/fed/providers', bodyOf(f))
      onSaved()
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  const secretHint = hasSecret ? 'Segredo salvo. Deixe vazio para manter.' : 'Fica cifrado no banco; nunca é mostrado de novo.'
  return (
    <Card>
      <form onSubmit={save} className="space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0">
            <h2 className="font-semibold">{f.id ? `Editar "${form.name}"` : `Novo provedor · ${KIND_LABEL[k]}`}</h2>
            <Guide kind={k} mode={f.login} callback={info.callback} />
          </div>
          <label className="flex items-center gap-2 text-sm font-medium"><input type="checkbox" checked={f.enabled} onChange={(e) => set({ enabled: e.target.checked })} /> Ligado</label>
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          {k !== 'google' && (
            <Field label="Como as pessoas entram">
              <select className={sel} value={f.login} onChange={(e) => set({ login: e.target.value as Mode })}>
                <option value="password">Usuário e senha na tela do Coruja</option>
                <option value="redirect">Botão (pelo site do provedor, com MFA)</option>
              </select>
            </Field>
          )}
          <Field label={f.login === 'password' ? 'Nome do provedor' : 'Texto do botão'} hint={f.login === 'password' ? 'Aparece nas mensagens e na auditoria, ex.: "Clube Naval".' : 'Aparece na tela de login, ex.: "Entrar com a conta da empresa".'}><Input value={f.name} maxLength={60} onChange={(e) => set({ name: e.target.value })} required /></Field>
          {f.login === 'password' && <Field label="Domínio do login (opcional)" hint={`Completa quem digita só o usuário: maria → maria@${f.login_domain.replace(/^@/, '') || 'empresa.com.br'}. O AD FS e o Entra ID esperam o login completo.`}><Input value={f.login_domain} onChange={(e) => set({ login_domain: e.target.value })} placeholder="empresa.com.br" /></Field>}
          {!f.manual && k === 'adfs' && <Field label="Servidor do AD FS" hint="O nome público do serviço de federação, ex.: adfs.empresa.com.br"><Input value={f.host} onChange={(e) => set({ host: e.target.value })} placeholder="adfs.empresa.com.br" required /></Field>}
          {!f.manual && k === 'entra' && <Field label="ID do locatário (tenant)" hint="Em Entra ID › Visão geral. Pode ser o ID ou o domínio (empresa.onmicrosoft.com)."><Input value={f.tenant} onChange={(e) => set({ tenant: e.target.value })} placeholder="00000000-0000-0000-0000-000000000000" required /></Field>}
          {!f.manual && k === 'keycloak' && (
            <div className="grid grid-cols-[1fr_9rem] gap-2">
              <Field label="Endereço do Keycloak"><Input value={f.host} onChange={(e) => set({ host: e.target.value })} placeholder="https://sso.empresa.com.br" required /></Field>
              <Field label="Realm"><Input value={f.realm} onChange={(e) => set({ realm: e.target.value })} placeholder="empresa" required /></Field>
            </div>
          )}
          {f.manual && <Field label="Endereço do provedor (emissor)" hint="O endereço antes de /.well-known/openid-configuration."><Input value={f.issuer} onChange={(e) => set({ issuer: e.target.value })} placeholder="https://login.empresa.com.br" required /></Field>}
          <Field label={k === 'entra' ? 'ID do aplicativo (cliente)' : 'ID do cliente (client ID)'}><Input autoComplete="off" value={f.client_id} onChange={(e) => set({ client_id: e.target.value })} required /></Field>
          <Field label={k === 'entra' ? 'Valor do segredo do cliente' : 'Segredo do cliente (client secret)'} hint={secretHint}>
            <Input type="password" autoComplete="new-password" value={f.client_secret} placeholder={hasSecret ? '••••••••' : ''} onChange={(e) => set({ client_secret: e.target.value })} />
          </Field>
          {(k === 'google' || adv) && <Field label={k === 'google' ? 'Domínios do Google Workspace (opcional)' : 'Só e-mails destes domínios (opcional)'} hint="Separados por vírgula. Vazio = qualquer conta com permissão."><Input value={f.domains} onChange={(e) => set({ domains: e.target.value })} placeholder="empresa.com.br" /></Field>}
        </div>
        <button type="button" className="text-sm font-medium text-primary hover:underline" onClick={() => setAdv(!adv)}>{adv ? '▾ Ocultar opções avançadas' : '▸ Opções avançadas (escopos, declarações, emissor)'}</button>
        {adv && (
          <div className="grid gap-3 rounded-lg border border-border p-3 sm:grid-cols-2">
            <Field label="Escopos" hint='"openid" é incluído sempre.'><Input value={f.scopes} onChange={(e) => set({ scopes: e.target.value })} /></Field>
            <Field label="Declaração do login" hint="Vira o usuário no Coruja (ex.: preferred_username, upn, email)."><Input value={f.username_claim} onChange={(e) => set({ username_claim: e.target.value })} /></Field>
            <Field label="Declaração dos grupos" hint="Vazio = não usa grupos (permissões por usuário ou domínio)."><Input value={f.groups_claim} onChange={(e) => set({ groups_claim: e.target.value })} placeholder="groups" /></Field>
            <div>
              {k !== 'generic' && <label className="mb-1 flex items-center gap-2 text-sm"><input type="checkbox" checked={f.manual} onChange={(e) => set({ manual: e.target.checked, issuer: issuerOf(f) })} /> Informar o emissor à mão</label>}
              <p className="text-xs text-muted">Emissor: <span className="break-all font-mono">{issuerOf(f) || '—'}</span></p>
            </div>
          </div>
        )}
        {steps && <Steps steps={steps.steps} ok={steps.ok} />}
        <ErrorBox message={err} />
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant="ghost" onClick={test} disabled={busy !== ''}>{busy === 'test' ? 'Testando…' : 'Testar conexão'}</Button>
          <Button disabled={busy !== ''}>{busy === 'save' ? 'Salvando…' : 'Salvar'}</Button>
          <Button type="button" variant="ghost" onClick={onCancel} disabled={busy !== ''}>Cancelar</Button>
        </div>
      </form>
    </Card>
  )
}

// Guide resume o que cadastrar no provedor.
function Guide({ kind, mode, callback }: { kind: Kind; mode: Mode; callback: string }) {
  const cb = <b className="break-all font-mono">{callback || '(configure o endereço público)'}</b>
  if (mode === 'password' && kind !== 'google') {
    const pw: Record<Exclude<Kind, 'google'>, ReactNode> = {
      adfs: <>No AD FS: <b>Grupos de aplicativos › Adicionar › Aplicativo de servidor</b>. Copie o identificador do cliente, informe um endereço de retorno (o assistente exige; pode ser {cb}) e gere um segredo. O login com senha já vem liberado. Para mandar os grupos, adicione ao aplicativo a regra de declaração <b>Enviar atributos LDAP como declarações</b> com <i>Token-Groups - Nomes não qualificados</i> no tipo de saída <b>group</b>. Contas com MFA do AD FS só entram pelo modo botão.</>,
      entra: <>No Entra ID: <b>Registros de aplicativo › Novo registro</b>, crie um segredo em <b>Certificados e segredos</b> e conceda <b>openid, profile e email</b> com consentimento do administrador. O login com senha só funciona para contas sem MFA nem acesso condicional; para as outras, use o modo botão.</>,
      keycloak: <>No Keycloak: <b>Clients › Create client</b> (OpenID Connect), <b>Client authentication</b> ligado e <b>Direct access grants</b> marcado. Para mandar os grupos: em <b>Client scopes › (cliente)-dedicated › Add mapper › Group Membership</b>, nome da declaração <b>groups</b>.</>,
      generic: <>Cadastre um cliente OpenID Connect com o fluxo de senha (<i>password grant</i> / <i>direct access</i>) liberado e informe abaixo o emissor, o ID e o segredo.</>,
    }
    return <p className="mt-1 max-w-3xl text-sm text-muted">{pw[kind]}</p>
  }
  const text: Record<Kind, ReactNode> = {
    adfs: <>No AD FS: <b>Grupos de aplicativos › Adicionar › Aplicativo de servidor</b>. Copie o identificador do cliente, cadastre o endereço de retorno {cb} e gere um segredo. Para mandar os grupos, adicione ao aplicativo a regra de declaração <b>Enviar atributos LDAP como declarações</b> com <i>Token-Groups - Nomes não qualificados</i> no tipo de saída <b>group</b>.</>,
    entra: <>No Entra ID: <b>Registros de aplicativo › Novo registro</b>, plataforma <b>Web</b>, URI de redirecionamento {cb}. Em <b>Certificados e segredos</b>, crie um segredo. Para mandar os grupos: <b>Configuração de token › Adicionar declaração de grupos</b> (os grupos chegam pelo ID do objeto: use <b>Testar login</b> para vê-los).</>,
    google: <>No Google Cloud Console: <b>APIs e serviços › Credenciais › Criar ID do cliente OAuth</b>, tipo <b>Aplicativo da Web</b>, URI de redirecionamento autorizado {cb}. O Google não manda grupos: dê acesso por e-mail ou pelo domínio.</>,
    keycloak: <>No Keycloak: <b>Clients › Create client</b> (OpenID Connect), <b>Client authentication</b> ligado, <i>Valid redirect URIs</i> {cb}. Para mandar os grupos: em <b>Client scopes › (cliente)-dedicated › Add mapper › Group Membership</b>, nome da declaração <b>groups</b>.</>,
    generic: <>Cadastre um cliente OpenID Connect (fluxo de código de autorização) com o endereço de retorno {cb} e informe abaixo o emissor, o ID e o segredo.</>,
  }
  return <p className="mt-1 max-w-3xl text-sm text-muted">{text[kind]}</p>
}

// ------------------------------------------------------------------ permissões

function Permissions({ p, onChanged }: { p: FedProvider; onChanged: () => void }) {
  const [ms, setMs] = useState<Mapping[]>([])
  const [err, setErr] = useState('')
  const [n, setN] = useState<{ kind: Mapping['kind']; value: string; role: Role }>({ kind: p.groups_claim ? 'group' : 'domain', value: '', role: 'viewer' })
  const load = useCallback(() => { api<{ mappings: Mapping[] }>('GET', `/api/fed/providers/${p.id}/mappings`).then((r) => setMs(r.mappings)).catch((x) => setErr((x as ApiError).message)) }, [p.id])
  useEffect(load, [load, p.mappings])
  const [teams, setTeams] = useState<Team[]>([])
  useEffect(() => { api<{ teams: Team[] }>('GET', '/api/teams').then((r) => setTeams(r.teams)).catch(() => {}) }, [])
  async function act(fn: () => Promise<unknown>) { setErr(''); try { await fn(); load(); onChanged() } catch (x) { setErr((x as ApiError).message) } }
  const placeholder = { group: p.kind === 'entra' ? 'ID do grupo (ex.: 3f2a…)' : p.kind === 'keycloak' ? '/TI' : 'Nome do grupo', user: 'login ou e-mail', domain: 'empresa.com.br' }[n.kind]
  return (
    <div className="space-y-3 border-t border-border pt-4">
      <div>
        <h3 className="font-medium">Permissões</h3>
        <p className="text-sm text-muted">Quem pode entrar por este provedor, e com qual perfil. Vale o maior perfil entre as permissões que batem; quem não bater em nenhuma não entra. Usuário e domínio só valem com o e-mail confirmado pelo provedor. Mudar uma permissão desconecta quem entrou por ele.{teams.length > 0 && <> Cada permissão também diz que <b>equipes</b> a pessoa vê (clique nas equipes, embaixo do nome); com mais de uma, as equipes somam.</>}</p>
      </div>
      {ms.length === 0 ? <p className="rounded-lg border border-dashed border-border px-3 py-3 text-center text-sm text-muted">Ninguém ainda. Adicione abaixo, ou use <b>Testar login</b> e dê acesso direto aos grupos que aparecerem.</p> : (
        <ul className="divide-y divide-border rounded-lg border border-border">
          {ms.map((m) => (
            <li key={m.id} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
              <Badge tone="off">{MAP_KIND[m.kind]}</Badge>
              <span className="min-w-0 flex-1"><span className="block break-all font-mono">{m.value}</span><MappingTeams name={m.value} role={m.role} allTeams={m.all_teams} teamIds={m.team_ids} teams={teams} onSave={(all, ids) => api('PATCH', `/api/fed/providers/${p.id}/mappings/${m.id}`, { all_teams: all, team_ids: ids }).then(() => { load(); onChanged() })} /></span>
              <select aria-label={`Perfil de ${m.value}`} className="rounded-lg border border-border bg-surface px-2 py-1 text-sm" value={m.role} onChange={(e) => act(() => api('PATCH', `/api/fed/providers/${p.id}/mappings/${m.id}`, { role: e.target.value }))}>
                {ROLES.map((r) => <option key={r} value={r}>{ROLE_LABEL[r]}</option>)}
              </select>
              <IconButton icon="excluir" tone="danger" label={`Remover ${m.value}`} onClick={async () => { if (await confirmar({ title: 'Remover a permissão?', message: `${MAP_KIND[m.kind]} ${m.value} deixa de dar acesso.`, confirmLabel: 'Remover', danger: true })) act(() => api('DELETE', `/api/fed/providers/${p.id}/mappings/${m.id}`)) }} />
            </li>
          ))}
        </ul>
      )}
      <form className="grid gap-2 sm:grid-cols-[9rem_1fr_11rem_auto] sm:items-end" onSubmit={(e) => { e.preventDefault(); act(async () => { await api('POST', `/api/fed/providers/${p.id}/mappings`, n); setN({ ...n, value: '' }) }) }}>
        <Field label="Tipo"><select className={sel} value={n.kind} onChange={(e) => setN({ ...n, kind: e.target.value as Mapping['kind'] })}>
          {(['group', 'user', 'domain'] as const).map((k) => <option key={k} value={k}>{MAP_KIND[k]}</option>)}
        </select></Field>
        <Field label={n.kind === 'group' ? 'Grupo' : n.kind === 'user' ? 'Usuário' : 'Domínio do e-mail'}><Input value={n.value} onChange={(e) => setN({ ...n, value: e.target.value })} placeholder={placeholder} required /></Field>
        <Field label="Perfil"><select className={sel} value={n.role} onChange={(e) => setN({ ...n, role: e.target.value as Role })}>{ROLES.map((r) => <option key={r} value={r}>{ROLE_LABEL[r]}</option>)}</select></Field>
        <Button>Dar acesso</Button>
      </form>
      <ErrorBox message={err} />
    </div>
  )
}

// ------------------------------------------------------------------ resultado do "Testar login"

function TestPanel({ r, providers, onClose, onChanged }: { r: TestResult; providers: FedProvider[]; onClose: () => void; onChanged: () => void }) {
  const p = providers.find((x) => x.id === r.provider_id)
  const [err, setErr] = useState('')
  const [done, setDone] = useState<Record<string, Role>>({})
  const [claims, setClaims] = useState(false)
  async function grant(kind: Mapping['kind'], value: string, role: Role) {
    setErr('')
    try { await api('POST', `/api/fed/providers/${r.provider_id}/mappings`, { kind, value, role }); setDone({ ...done, [kind + ':' + value]: role }); onChanged() }
    catch (x) { setErr((x as ApiError).message) }
  }
  const Grant = ({ kind, value }: { kind: Mapping['kind']; value: string }) => {
    const d = done[kind + ':' + value]
    if (d) return <span className="text-xs font-medium text-ok">✓ {ROLE_LABEL[d]}</span>
    return (
      <span className="flex flex-wrap gap-1">
        {ROLES.map((role) => <button key={role} type="button" className="rounded-md border border-border px-2 py-0.5 text-xs hover:border-primary hover:text-primary" onClick={() => grant(kind, value, role)}>{ROLE_LABEL[role]}</button>)}
      </span>
    )
  }
  return (
    <Card>
      <div className="space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h2 className="font-semibold">Resultado do teste de login{p ? ` · ${p.name}` : ''}</h2>
            <p className="text-sm text-muted">O que o provedor mandou sobre a conta usada no teste. Nenhuma sessão foi aberta.</p>
          </div>
          <Button type="button" variant="ghost" onClick={onClose}>Fechar</Button>
        </div>
        {!r.ok ? <ErrorBox message={r.error ?? 'o teste falhou'} /> : (<>
          <div className={`rounded-lg border px-3 py-2 text-sm ${r.role ? 'border-ok/40 bg-ok/10 text-ok' : 'border-accent/60 bg-accent/10'}`}>
            {r.role ? <>Esta conta <b>entraria como {ROLE_LABEL[r.role]}</b>{r.matched?.length ? <> (por {r.matched.map((m) => `${MAP_KIND[m.kind].toLowerCase()} ${m.value}`).join(', ')})</> : null}.</>
              : r.domain_ok === false ? <><b>Esta conta não entraria:</b> o e-mail não é de um domínio liberado neste provedor.</>
              : <><b>Esta conta ainda não entraria:</b> nenhuma permissão bate. Dê acesso a um dos grupos abaixo, ao usuário ou ao domínio.</>}
          </div>
          <dl className="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-2">
            {([['Login no Coruja', r.username], ['Nome', r.name || '—'], ['E-mail', r.email ? `${r.email}${r.email_verified ? ' (confirmado)' : ' (não confirmado)'}` : '—'], ['Identificador (sub)', r.subject]] as const).map(([k, v]) => (
              <div key={k} className="flex min-w-0 gap-2"><dt className="w-36 shrink-0 text-muted">{k}</dt><dd className="min-w-0 break-all font-medium">{v}</dd></div>
            ))}
          </dl>
          <div className="space-y-2">
            <h3 className="font-medium">Grupos {r.groups_claim ? <span className="text-sm font-normal text-muted">(declaração "{r.groups_claim}")</span> : null}</h3>
            {r.groups_overage && <div className="rounded-lg border border-accent/60 bg-accent/10 px-3 py-2 text-sm">O Entra ID não mandou os grupos porque a conta está em grupos demais. No registro do aplicativo, em <b>Configuração de token</b>, escolha <b>Grupos atribuídos ao aplicativo</b>.</div>}
            {!r.groups_claim ? <p className="text-sm text-muted">Este provedor não está configurado para mandar grupos.</p>
              : (r.groups ?? []).length === 0 ? <p className="text-sm text-muted">Nenhum grupo chegou. Confira no provedor se a declaração "{r.groups_claim}" está liberada para este cliente.</p> : (
                <ul className="divide-y divide-border rounded-lg border border-border">
                  {(r.groups ?? []).map((g) => <li key={g} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-sm"><span className="min-w-0 break-all font-mono">{g}</span><Grant kind="group" value={g} /></li>)}
                </ul>
              )}
          </div>
          <div className="space-y-2">
            <h3 className="font-medium">Dar acesso direto</h3>
            <ul className="divide-y divide-border rounded-lg border border-border">
              {r.username && <li className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-sm"><span>Usuário <b className="font-mono">{r.username}</b></span><Grant kind="user" value={r.username} /></li>}
              {r.email && r.email_verified && <li className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-sm"><span>Todo o domínio <b className="font-mono">{r.email.split('@')[1]}</b></span><Grant kind="domain" value={r.email.split('@')[1]} /></li>}
            </ul>
          </div>
          <button type="button" className="text-sm font-medium text-primary hover:underline" onClick={() => setClaims(!claims)}>{claims ? '▾ Ocultar todas as declarações' : '▸ Ver todas as declarações recebidas'}</button>
          {claims && <pre className="scroll-fino max-h-80 overflow-auto rounded-lg border border-border bg-bg p-3 text-xs">{JSON.stringify(r.claims, null, 2)}</pre>}
        </>)}
        <ErrorBox message={err} />
      </div>
    </Card>
  )
}

