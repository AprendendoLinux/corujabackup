import { FormEvent, useEffect, useState } from 'react'
import { Agent, api, ApiError, CloudAccount, DestAccess, fmtBytes } from '../api'
import { Button, ErrorBox, Field, Input } from '../ui'
import { LocalDirField } from '../LocalDir'

// Storage de rede (0.0.39) = o EQUIPAMENTO (NAS, servidor): tipo, endereço e porta. As credenciais ficam nos ACESSOS (um
// equipamento pode ter vários, um por usuário/permissão) e o compartilhamento e a pasta são escolhidos em cada job.

export const NET_TYPES = ['sftp', 'ftp', 'smb', 'nfs', 'local']
/** Tipos com acessos (a pasta local não tem). */
export const ACCESS_TYPES = ['sftp', 'ftp', 'smb', 'nfs']
const sel = 'w-full rounded-lg border border-border bg-surface px-3 py-2'

type Equip = { type: string; host: string; port: number; tls: string; skip_verify: boolean; verify: string; path: string }
export type AccessCfg = { label: string; user: string; password: string; private_key: string; domain: string; uid: string; gid: string; useKey: boolean }
export const emptyAccess = (): AccessCfg => ({ label: '', user: '', password: '', private_key: '', domain: '', uid: '', gid: '', useKey: false })
type TestResult = { detail: string; host_key?: string; total?: number; free?: number; shares?: string[] }

export function useAgents() {
  const [agents, setAgents] = useState<Agent[]>([])
  useEffect(() => {
    api<{ agents: Agent[] }>('GET', '/api/agents').then((r) => setAgents((r.agents ?? []).filter((a) => !a.revoked_at))).catch(() => setAgents([]))
  }, [])
  return agents
}

export function AgentSelect({ agents, value, onChange }: { agents: Agent[]; value: number; onChange: (v: number) => void }) {
  return (
    <select className={sel} value={value} onChange={(e) => onChange(Number(e.target.value))} aria-label="Agente que testa o storage">
      <option value={0}>Escolha um agente…</option>
      {agents.map((a) => <option key={a.id} value={a.id} disabled={!a.online}>{a.name}{a.online ? '' : ' (offline)'}</option>)}
    </select>
  )
}

/** O agente online escolhido por padrão. */
function useDefaultAgent(agents: Agent[]): [number, (v: number) => void] {
  const [agent, setAgent] = useState(0)
  useEffect(() => { const on = agents.find((a) => a.online); if (on && !agent) setAgent(on.id) }, [agents, agent])
  return [agent, setAgent]
}

const num = (v: string) => (v.trim() === '' ? undefined : Number(v))

/** As credenciais no formato da API (só os campos do tipo). */
export function accessPayload(type: string, a: AccessCfg) {
  if (type === 'nfs') return { uid: num(a.uid), gid: num(a.gid) }
  return {
    user: a.user, password: a.useKey ? '' : a.password, private_key: type === 'sftp' && a.useKey ? a.private_key : '',
    domain: type === 'smb' ? a.domain : '',
  }
}

/** Campos de um acesso. editing: senha (ou chave) vazia mantém a atual. */
export function AccessFields({ type, value: a, onChange, editing }: { type: string; value: AccessCfg; onChange: (p: Partial<AccessCfg>) => void; editing?: boolean }) {
  const keep = editing ? 'Vazio = manter a atual' : undefined
  return (
    <div className="space-y-3">
      <Field label="Rótulo do acesso" hint="Para reconhecer nos jobs. Ex.: backup-ti, financeiro"><Input value={a.label} onChange={(e) => onChange({ label: e.target.value })} placeholder={type === 'nfs' ? 'padrão' : 'backup-ti'} required /></Field>
      {type === 'nfs' ? (
        <>
          <p className="text-muted">O NFS identifica quem grava por números (UID/GID). Vazio = 0 (root). Com <code>root_squash</code>, o padrão do servidor, o root vira “nobody”: informe o UID/GID do dono da pasta exportada ou use <code>all_squash,anonuid=…,anongid=…</code> na exportação.</p>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label="UID"><Input type="number" min={0} value={a.uid} placeholder="0" onChange={(e) => onChange({ uid: e.target.value })} /></Field>
            <Field label="GID"><Input type="number" min={0} value={a.gid} placeholder="0" onChange={(e) => onChange({ gid: e.target.value })} /></Field>
          </div>
        </>
      ) : (
        <>
          <div className="grid gap-3 sm:grid-cols-2">
            {type === 'smb' && <Field label="Domínio (opcional)"><Input value={a.domain} onChange={(e) => onChange({ domain: e.target.value })} /></Field>}
            <Field label="Usuário"><Input autoComplete="off" value={a.user} onChange={(e) => onChange({ user: e.target.value })} required /></Field>
            {!a.useKey && <Field label="Senha" hint={keep}><Input type="password" autoComplete="new-password" value={a.password} onChange={(e) => onChange({ password: e.target.value })} /></Field>}
          </div>
          {type === 'sftp' && (
            <>
              <label className="flex items-center gap-2"><input type="checkbox" checked={a.useKey} onChange={(e) => onChange({ useKey: e.target.checked })} /> Entrar com chave privada em vez de senha</label>
              {a.useKey && <Field label="Chave privada (sem frase-senha)" hint={keep ?? 'Conteúdo do arquivo, começando por -----BEGIN.'}><textarea className={`${sel} h-28 font-mono text-xs`} value={a.private_key} onChange={(e) => onChange({ private_key: e.target.value })} /></Field>}
            </>
          )}
        </>
      )}
    </div>
  )
}

/** Resultado aprovado de um teste, com os compartilhamentos/exportações que o acesso enxerga. */
export function TestOK({ type, r }: { type: string; r: TestResult }) {
  return (
    <div className="mt-3 rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-ok">
      Teste aprovado: {r.detail}.{r.total ? ` Espaço livre: ${fmtBytes(r.free ?? 0)} de ${fmtBytes(r.total)}.` : ''}
      {!!r.shares?.length && <div className="mt-1 text-text">{type === 'nfs' ? 'Exportações' : 'Compartilhamentos'}: {r.shares.map((s) => <code key={s} className="mr-1.5">{s}</code>)}</div>}
    </div>
  )
}

export default function NetDestination({ type, onSaved }: { type: string; onSaved: () => void }) {
  const agents = useAgents()
  const [name, setName] = useState('')
  const [agent, setAgent] = useDefaultAgent(agents)
  const [f, setF] = useState<Equip>({ type, host: '', port: 0, tls: 'explicit', skip_verify: false, verify: 'full', path: '' })
  const [acc, setAcc] = useState<AccessCfg>(emptyAccess())
  const [tested, setTested] = useState<TestResult | null>(null)
  const [trusted, setTrusted] = useState(false)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState('')
  const isLocal = type === 'local'
  // qualquer mudança na configuração invalida o teste (o rótulo não muda nada no acesso)
  const set = (p: Partial<Equip>) => { setF((v) => ({ ...v, ...p })); setTested(null); setTrusted(false) }
  const setA = (p: Partial<AccessCfg>) => { setAcc((v) => ({ ...v, ...p })); if (Object.keys(p).some((k) => k !== 'label')) { setTested(null); setTrusted(false) } }
  const defPort = type === 'sftp' ? 22 : type === 'smb' ? 445 : f.tls === 'implicit' ? 990 : 21
  const equip = () => ({ ...f, path: isLocal ? f.path : '' })
  const agentInfo = agents.find((a) => a.id === agent)

  async function test() {
    setErr(''); setTested(null); setTrusted(false)
    if (!agent) { setErr('Escolha um agente online: é ele que vai acessar o storage.'); return }
    if (isLocal && !f.path) { setErr('Escolha a pasta do storage.'); return }
    setBusy('test')
    try { setTested(await api<TestResult>('POST', '/api/destinations/test', isLocal ? { agent_id: agent, config: equip() } : { agent_id: agent, config: equip(), access: accessPayload(type, acc) })) }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  async function save(e: FormEvent) {
    e.preventDefault(); setErr(''); setBusy('save')
    try {
      await api('POST', '/api/destinations', isLocal ? { name, config: equip() } : { name, config: { ...equip(), host_key: tested?.host_key ?? '' }, label: acc.label, access: accessPayload(type, acc) })
      onSaved()
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  const canSave = !!tested && !!name.trim() && (isLocal || !!acc.label.trim()) && (type !== 'sftp' || trusted)

  return (
    <form onSubmit={save} className="space-y-4 text-sm">
      <Field label={isLocal ? 'Nome do storage' : 'Nome do equipamento'} hint={isLocal ? 'Como aparece nos jobs. Ex.: Disco USB' : 'O NAS ou servidor. Ex.: NAS da matriz. Os compartilhamentos são escolhidos em cada job.'}><Input autoFocus value={name} onChange={(e) => setName(e.target.value)} required /></Field>

      {isLocal && (
        <div className="space-y-3 rounded-lg border border-border bg-bg p-3">
          <p className="text-muted">Grava numa pasta da máquina do agente: outro disco, um volume iSCSI ou um HD USB já montados. O agente precisa do volume <code>- /:/host-rw</code> na stack (o padrão).</p>
          <Field label="Agente onde fica a pasta" hint="Os jobs que usarem este storage gravam nesta mesma pasta, na máquina do agente de cada job."><AgentSelect agents={agents} value={agent} onChange={(v) => { setAgent(v); set({ path: '' }) }} /></Field>
          {agentInfo && <LocalDirField storage key={agentInfo.id} agentId={agentInfo.id} agentName={agentInfo.name} agentVersion={agentInfo.agent_version} value={f.path} onChange={(v) => set({ path: v })} onUnavailable={() => {}} />}
        </div>
      )}
      {type === 'nfs' && (
        <div className="rounded-lg border border-border bg-bg p-3 text-muted">
          O agente acessa as exportações direto pela rede (NFSv3), <b>sem montar nada</b> na máquina dele. No servidor NFS, libere o IP do agente em <code>/etc/exports</code>,
          por exemplo <code>/srv/backups 10.0.0.5(rw,sync,no_subtree_check)</code>, e rode <code>exportfs -ra</code>.
        </div>
      )}
      {type === 'ftp' && (
        <Field label="Segurança" hint="FTPS cifra a senha e os arquivos. Sem TLS, tudo trafega em texto puro.">
          <select className={sel} value={f.tls} onChange={(e) => set({ tls: e.target.value, port: 0 })}>
            <option value="explicit">FTPS explícito (recomendado)</option>
            <option value="implicit">FTPS implícito (porta 990)</option>
            <option value="none">FTP sem criptografia</option>
          </select>
        </Field>
      )}
      {type === 'ftp' && f.tls === 'none' && <div className="rounded-lg border border-danger/40 bg-danger/10 px-3 py-2 text-danger">Atenção: sem TLS, quem estiver na rede consegue ler a senha e o conteúdo dos backups. Use só numa rede isolada e confiável.</div>}
      {!isLocal && (
        <div className="grid gap-3 sm:grid-cols-[1fr_9rem]">
          <Field label="Servidor" hint="Nome ou IP, como o agente o enxerga."><Input value={f.host} onChange={(e) => set({ host: e.target.value })} placeholder="nas.empresa.local" required /></Field>
          {type === 'nfs'
            ? <Field label="Porta do NFS" hint="Vazio = automática."><Input type="number" min={1} max={65535} value={f.port || ''} placeholder="automática" onChange={(e) => set({ port: Number(e.target.value) })} /></Field>
            : <Field label="Porta"><Input type="number" min={1} max={65535} value={f.port || ''} placeholder={String(defPort)} onChange={(e) => set({ port: Number(e.target.value) })} /></Field>}
        </div>
      )}
      {type === 'ftp' && f.tls !== 'none' && <label className="flex items-center gap-2"><input type="checkbox" checked={f.skip_verify} onChange={(e) => set({ skip_verify: e.target.checked })} /> Aceitar certificado autoassinado (não verifica a identidade do servidor)</label>}
      <Field label="Conferência após o envio" hint="Completa relê o arquivo (dobra o tráfego).">
        <select className={sel} value={f.verify} onChange={(e) => set({ verify: e.target.value })}>
          <option value="full">Completa: relê e compara o SHA-256</option>
          <option value="size">Rápida: compara só o tamanho</option>
        </select>
      </Field>

      {!isLocal && (
        <fieldset className="rounded-lg border border-border p-3">
          <legend className="px-1 font-medium">Primeiro acesso</legend>
          <p className="mb-3 text-muted">{type === 'nfs' ? 'Quem grava nas exportações.' : 'Um usuário do equipamento.'} Depois você pode cadastrar outros acessos, cada um com as permissões do seu usuário.</p>
          <AccessFields type={type} value={acc} onChange={setA} />
        </fieldset>
      )}

      <div className="rounded-lg border border-border bg-bg p-3">
        {!isLocal && <Field label="Testar a partir do agente" hint={type === 'smb' ? 'Quem acessa o storage é o agente. O teste entra com o usuário e lista os compartilhamentos do equipamento.' : type === 'nfs' ? 'Quem acessa o storage é o agente. O teste lista as exportações do servidor.' : 'Quem acessa o storage é o agente. O teste entra com o usuário e lista a pasta inicial.'}><AgentSelect agents={agents} value={agent} onChange={(v) => { setAgent(v); setTested(null) }} /></Field>}
        {isLocal && <p className="text-muted">O teste grava, relê e apaga um arquivo pequeno na pasta escolhida.</p>}
        {agents.length === 0 && <p className="mt-2 text-muted">Nenhum agente cadastrado ainda. Cadastre um em Agentes antes de criar um storage de rede.</p>}
        <div className="mt-3"><Button type="button" variant="ghost" onClick={test} disabled={!!busy}>{busy === 'test' ? 'Testando…' : 'Testar storage'}</Button></div>
        {tested && <TestOK type={type} r={tested} />}
        {tested?.host_key && (
          <label className="mt-3 flex items-start gap-2">
            <input type="checkbox" className="mt-1" checked={trusted} onChange={(e) => setTrusted(e.target.checked)} />
            <span>Confirmo a impressão digital deste servidor: <code className="break-all">{tested.host_key}</code>. Ela fica fixada: se mudar, o envio é recusado.</span>
          </label>
        )}
      </div>
      <ErrorBox message={err} />
      <Button disabled={!canSave || !!busy}>{busy === 'save' ? 'Salvando…' : 'Salvar storage'}</Button>
      {!tested && <p className="text-xs text-muted">O botão de salvar libera depois de um teste aprovado.</p>}
    </form>
  )
}

/** Cadastro ou edição de um acesso de um storage já salvo. */
export function AccessForm({ account, access, onSaved }: { account: CloudAccount; access?: DestAccess; onSaved: () => void }) {
  const type = account.type
  const agents = useAgents()
  const [agent, setAgent] = useDefaultAgent(agents)
  const [a, setA0] = useState<AccessCfg>(() => {
    const x = emptyAccess()
    if (!access) return x
    x.label = access.label
    if (type === 'nfs') { const m = /UID (\d+), GID (\d+)/.exec(access.summary); if (m) { x.uid = m[1]; x.gid = m[2] } }
    else { const u = access.summary.replace(/ \(chave\)$/, ''); const i = u.indexOf('\\'); if (i >= 0 && type === 'smb') { x.domain = u.slice(0, i); x.user = u.slice(i + 1) } else x.user = u; x.useKey = access.summary.endsWith(' (chave)') }
    return x
  })
  const [credsChanged, setCredsChanged] = useState(!access)
  const [tested, setTested] = useState<TestResult | null>(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState('')
  const setA = (p: Partial<AccessCfg>) => { setA0((v) => ({ ...v, ...p })); if (Object.keys(p).some((k) => k !== 'label')) { setCredsChanged(true); setTested(null) } }

  async function test() {
    setErr(''); setTested(null)
    if (!agent) { setErr('Escolha um agente online: é ele que vai acessar o storage.'); return }
    setBusy('test')
    try { setTested(await api<TestResult>('POST', '/api/destinations/test', { agent_id: agent, id: account.id, access_id: access?.id ?? 0, access: accessPayload(type, a) })) }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  async function save(e: FormEvent) {
    e.preventDefault(); setErr(''); setBusy('save')
    try {
      const body = { label: a.label, access: credsChanged ? accessPayload(type, a) : undefined }
      if (access) await api('PUT', `/api/destinations/${account.id}/accesses/${access.id}`, body)
      else await api('POST', `/api/destinations/${account.id}/accesses`, body)
      onSaved()
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  const needTest = credsChanged
  const canSave = !!a.label.trim() && (!needTest || !!tested)
  return (
    <form onSubmit={save} className="space-y-4 text-sm">
      <p className="text-muted">Acesso ao equipamento <b>{account.name}</b> ({account.account_label}).{access && access.jobs > 0 ? ` ${access.jobs} job(s) usam este acesso: credenciais novas valem para eles no próximo backup.` : ''}</p>
      <AccessFields type={type} value={a} onChange={setA} editing={!!access} />
      {needTest && (
        <div className="rounded-lg border border-border bg-bg p-3">
          <Field label="Testar a partir do agente"><AgentSelect agents={agents} value={agent} onChange={(v) => { setAgent(v); setTested(null) }} /></Field>
          <div className="mt-3"><Button type="button" variant="ghost" onClick={test} disabled={!!busy}>{busy === 'test' ? 'Testando…' : 'Testar acesso'}</Button></div>
          {tested && <TestOK type={type} r={tested} />}
        </div>
      )}
      <ErrorBox message={err} />
      <Button disabled={!canSave || !!busy}>{busy === 'save' ? 'Salvando…' : 'Salvar acesso'}</Button>
      {needTest && !tested && <p className="text-xs text-muted">O botão de salvar libera depois de um teste aprovado.</p>}
    </form>
  )
}

/** Teste de um storage já salvo: na pasta local, grava e relê; nos outros, o acesso escolhido entra e lista os compartilhamentos. */
export function TestDestination({ account, access }: { account: CloudAccount; access?: DestAccess }) {
  const agents = useAgents()
  const [agent, setAgent] = useState(0)
  const [r, setR] = useState<TestResult | null>(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  async function run() {
    setR(null); setErr(''); setBusy(true)
    try { setR(await api<TestResult>('POST', '/api/destinations/test', { agent_id: agent, id: account.id, access_id: access?.id ?? 0 })) }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  return (
    <div className="space-y-3 text-sm">
      <p className="text-muted">Escolha o agente que vai acessar o storage ({account.account_label}{access ? ` · acesso ${access.label}` : ''}).</p>
      <AgentSelect agents={agents} value={agent} onChange={setAgent} />
      {r && <TestOK type={account.type} r={r} />}
      <ErrorBox message={err} />
      <Button onClick={run} disabled={busy || !agent}>{busy ? 'Testando…' : 'Testar'}</Button>
    </div>
  )
}
