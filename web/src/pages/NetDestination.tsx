import { FormEvent, useEffect, useState } from 'react'
import { Agent, api, ApiError, CloudAccount, DestAccess, fmtBytes } from '../api'
import { Button, ErrorBox, Field, Input } from '../ui'
import { LocalDirField } from '../LocalDir'
import { FolderIcon } from '../Picker'
import { newStorage } from './Teams'

// Storage de rede (0.0.39) = o EQUIPAMENTO (NAS, servidor): tipo, endereço e porta. As credenciais ficam nos ACESSOS (um
// equipamento pode ter vários, um por usuário/permissão) e o compartilhamento e a pasta são escolhidos em cada job.

export const NET_TYPES = ['sftp', 'ftp', 'smb', 'nfs', 'local', 's3']
/** Tipos com acessos (a pasta local não tem). */
export const ACCESS_TYPES = ['sftp', 'ftp', 'smb', 'nfs', 's3']
const sel = 'w-full rounded-lg border border-border bg-surface px-3 py-2'

type Equip = {
  type: string; host: string; port: number; tls: string; skip_verify: boolean; verify: string; path: string
  // S3: provedor (AWS ou compatível), bucket, região, endereço /bucket/chave, classe de armazenamento, sem HTTPS
  provider: 'aws' | 'compat'; region: string; path_style: boolean; storage_class: string; http: boolean
}

// Regiões da AWS mais usadas (as outras podem ser digitadas).
const AWS_REGIONS: [string, string][] = [
  ['us-east-1', 'Leste dos EUA (Virgínia do Norte)'], ['us-east-2', 'Leste dos EUA (Ohio)'], ['us-west-2', 'Oeste dos EUA (Oregon)'],
  ['sa-east-1', 'América do Sul (São Paulo)'], ['us-west-1', 'Oeste dos EUA (Califórnia)'], ['ca-central-1', 'Canadá (Central)'],
  ['eu-west-1', 'Europa (Irlanda)'], ['eu-central-1', 'Europa (Frankfurt)'], ['eu-west-2', 'Europa (Londres)'], ['eu-south-2', 'Europa (Espanha)'],
  ['ap-southeast-1', 'Ásia-Pacífico (Singapura)'], ['ap-northeast-1', 'Ásia-Pacífico (Tóquio)'],
]
const S3_CLASSES: [string, string][] = [
  ['', 'Standard (padrão)'], ['INTELLIGENT_TIERING', 'Intelligent-Tiering (a AWS move sozinha o que não é lido)'],
  ['STANDARD_IA', 'Standard-IA (acesso pouco frequente: mais barato, cobra a leitura)'], ['ONEZONE_IA', 'One Zone-IA (uma zona só: ainda mais barato)'],
  ['GLACIER_IR', 'Glacier Instant Retrieval (o mais barato com leitura imediata)'],
]

/** A configuração do equipamento no formato da API. */
function equipPayload(f: Equip) {
  if (f.type === 's3') {
    const compat = f.provider === 'compat'
    return {
      type: 's3', host: compat ? f.host : '', port: compat ? f.port : 0, tls: compat && f.http ? 'none' : '', skip_verify: compat && f.skip_verify,
      verify: f.verify, region: compat ? f.region.trim() : '', path_style: compat && f.path_style, storage_class: f.storage_class,
    }
  }
  return { type: f.type, host: f.host, port: f.port, tls: f.tls, skip_verify: f.skip_verify, verify: f.verify, path: f.type === 'local' ? f.path : '' }
}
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

/** Versão mínima do agente por tipo de storage (o agente antigo não sabe falar com ele). */
export const MIN_AGENT: Record<string, string> = { s3: '0.0.45' }

/** a >= b, comparando 0.0.x (sufixos como -dev são ignorados; versão desconhecida passa). */
export function versionAtLeast(a: string, b: string) {
  const p = (v: string) => v.replace(/^v/, '').split('-')[0].split('.').map(Number)
  const x = p(a), y = p(b)
  if (x.length !== 3 || x.some(isNaN)) return true
  for (let i = 0; i < 3; i++) if (x[i] !== y[i]) return x[i] > y[i]
  return true
}

const agentOK = (a: Agent, min?: string) => a.online && (!min || versionAtLeast(a.agent_version ?? '', min))

export function AgentSelect({ agents, value, onChange, min }: { agents: Agent[]; value: number; onChange: (v: number) => void; min?: string }) {
  return (
    <select className={sel} value={value} onChange={(e) => onChange(Number(e.target.value))} aria-label="Agente que testa o storage">
      <option value={0}>Escolha um agente…</option>
      {agents.map((a) => {
        const old = !!min && !versionAtLeast(a.agent_version ?? '', min)
        return <option key={a.id} value={a.id} disabled={!a.online || old}>{a.name}{!a.online ? ' (offline)' : old ? ` (versão ${a.agent_version}: precisa da ${min} ou mais nova)` : ''}</option>
      })}
    </select>
  )
}

/** O agente escolhido por padrão: o primeiro online que suporta o storage. */
export function useDefaultAgent(agents: Agent[], min?: string): [number, (v: number) => void] {
  const [agent, setAgent] = useState(0)
  useEffect(() => { const on = agents.find((a) => agentOK(a, min)); if (on && !agent) setAgent(on.id) }, [agents, agent, min])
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
            <Field label={type === 's3' ? 'Access Key ID' : 'Usuário'} hint={type === 's3' ? 'Ex.: AKIA… (na AWS: IAM › Usuários › Credenciais de segurança)' : undefined}><Input className={type === 's3' ? 'font-mono' : ''} autoComplete="off" value={a.user} onChange={(e) => onChange({ user: e.target.value })} required /></Field>
            {!a.useKey && <Field label={type === 's3' ? 'Secret Access Key' : 'Senha'} hint={keep ?? (type === 's3' ? 'Fica cifrada no Server e só vai para o agente que envia.' : undefined)}><Input type="password" autoComplete="new-password" value={a.password} onChange={(e) => onChange({ password: e.target.value })} required={type === 's3' && !editing} /></Field>}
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
      {!!r.shares?.length && <div className="mt-1 text-text">{type === 'nfs' ? 'Exportações' : type === 's3' ? 'Buckets' : 'Compartilhamentos'}: {r.shares.map((s) => <code key={s} className="mr-1.5">{s}</code>)}</div>}
    </div>
  )
}

/** Como a pasta do SFTP aparece: absoluta como está; relativa a partir da pasta do usuário (~). */
export const sftpFolderLabel = (p: string) => (p === '' ? '~ (pasta inicial do usuário)' : p.startsWith('/') ? p : `~/${p}`)

/** A pasta acima: "" é a pasta inicial (o servidor não diz onde ela fica; use a raiz para sair dela). */
function parentOf(p: string) {
  if (p === '' || p === '/') return null
  const i = p.lastIndexOf('/')
  if (i < 0) return ''
  return i === 0 ? '/' : p.slice(0, i)
}
const childOf = (p: string, n: string) => (p === '' ? n : p === '/' ? `/${n}` : `${p}/${n}`)

/**
 * Pasta de um acesso SFTP (0.0.55; na 0.0.54 era do storage): depois do login aprovado, o agente navega pelas pastas do servidor com o acesso
 * informado; a pasta escolhida passa pelo teste de gravação (grava, renomeia, relê e apaga um arquivo) antes de salvar.
 */
function SftpFolder({ body, value, onChange, ok, onOK }: {
  body: Record<string, unknown>; value: string; onChange: (v: string) => void; ok: TestResult | null; onOK: (r: TestResult | null) => void
}) {
  const [list, setList] = useState<string[] | null>(null)
  const [typed, setTyped] = useState(value)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState('')
  const go = (p: string) => { onChange(p); setTyped(p) }
  useEffect(() => {
    let live = true
    setList(null); setErr('')
    api<{ folders?: string[] }>('POST', '/api/destinations/browse', { ...body, base: value })
      .then((r) => { if (live) setList(r.folders ?? []) })
      .catch((x) => { if (live) { setErr((x as ApiError).message); setList([]) } })
    return () => { live = false }
    // body muda de identidade a cada render; o que importa para a lista é a pasta
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value])
  async function writeTest() {
    setErr(''); onOK(null); setBusy('write')
    try { onOK(await api<TestResult>('POST', '/api/destinations/test', { ...body, base: value, write: true })) }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  const up = parentOf(value)
  const t = typed.trim()
  return (
    <fieldset className="rounded-lg border border-border p-3">
      <legend className="px-1 font-medium">Pasta deste acesso</legend>
      <p className="mb-3 text-muted">Onde este acesso grava os backups: cada job grava numa subpasta dela. Cada acesso tem a sua pasta. O teste de gravação usa o usuário deste acesso: se ele não puder gravar aqui, o acesso não é salvo.</p>
      <div className="flex flex-wrap items-center gap-2">
        <FolderIcon />
        <code className="min-w-0 flex-1 break-all" aria-label="Pasta escolhida">{sftpFolderLabel(value)}</code>
        <Button type="button" variant="ghost" disabled={up === null} onClick={() => up !== null && go(up)} title="Pasta acima">↑ Subir</Button>
        <Button type="button" variant="ghost" disabled={value === ''} onClick={() => go('')}>~ Inicial</Button>
        <Button type="button" variant="ghost" disabled={value === '/'} onClick={() => go('/')}>/ Raiz</Button>
      </div>
      <div className="mt-2 max-h-56 overflow-auto rounded-lg border border-border bg-surface p-1" aria-busy={list === null}>
        {list === null ? <p className="px-2 py-1.5 text-muted">Carregando as pastas…</p>
          : list.length === 0 ? <p className="px-2 py-1.5 text-muted">{err ? 'Não foi possível listar esta pasta.' : 'Nenhuma subpasta aqui (ou a pasta ainda não existe).'}</p>
          : <ul>{list.map((n) => (
            <li key={n}><button type="button" className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-bg" onClick={() => go(childOf(value, n))}><FolderIcon /><span className="truncate">{n}</span></button></li>
          ))}</ul>}
      </div>
      <div className="mt-2 flex gap-2">
        <Input className="font-mono" aria-label="Digitar o caminho" value={typed} placeholder="/srv/backups ou backups (dentro da pasta inicial)" onChange={(e) => setTyped(e.target.value)}
          onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); go(t) } }} />
        <Button type="button" variant="ghost" disabled={t === value} onClick={() => go(t)}>Abrir</Button>
      </div>
      <p className="mt-1 text-xs text-muted">Se a pasta digitada não existir, o teste de gravação a cria.</p>
      <div className="mt-3"><Button type="button" variant="ghost" onClick={writeTest} disabled={!!busy}>{busy ? 'Testando a gravação…' : 'Testar gravação nesta pasta'}</Button></div>
      {ok && <div className="mt-3 rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-ok">Gravação aprovada em <code>{sftpFolderLabel(value)}</code>: {ok.detail}.</div>}
      {err && <div className="mt-3"><ErrorBox message={err} /></div>}
    </fieldset>
  )
}

export default function NetDestination({ type, onSaved }: { type: string; onSaved: () => void }) {
  const agents = useAgents()
  const [name, setName] = useState('')
  const [agent, setAgent] = useDefaultAgent(agents, MIN_AGENT[type])
  const [f, setF] = useState<Equip>({ type, host: '', port: 0, tls: 'explicit', skip_verify: false, verify: type === 's3' ? 'parts' : 'full', path: '',
    provider: 'aws', region: '', path_style: true, storage_class: '', http: false })
  const isS3 = type === 's3'
  const [acc, setAcc] = useState<AccessCfg>(emptyAccess())
  const [tested, setTested] = useState<TestResult | null>(null)
  const [trusted, setTrusted] = useState(false)
  // SFTP: a pasta do primeiro acesso e o teste de gravação nela (qualquer mudança na pasta pede outro teste)
  const [folder, setFolder] = useState('')
  const [wrote, setWrote] = useState<TestResult | null>(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState('')
  const isLocal = type === 'local'
  // qualquer mudança na configuração invalida o teste (o rótulo não muda nada no acesso)
  const reset = () => { setTested(null); setTrusted(false); setFolder(''); setWrote(null) }
  const set = (p: Partial<Equip>) => { setF((v) => ({ ...v, ...p })); reset() }
  const setA = (p: Partial<AccessCfg>) => { setAcc((v) => ({ ...v, ...p })); if (Object.keys(p).some((k) => k !== 'label')) reset() }
  const defPort = type === 'sftp' ? 22 : type === 'smb' ? 445 : f.tls === 'implicit' ? 990 : 21
  const equip = () => equipPayload(f)
  const agentInfo = agents.find((a) => a.id === agent)

  async function test() {
    setErr(''); reset()
    if (!agent) { setErr('Escolha um agente online: é ele que vai acessar o storage.'); return }
    if (isLocal && !f.path) { setErr('Escolha a pasta do storage.'); return }
    setBusy('test')
    try { setTested(await api<TestResult>('POST', '/api/destinations/test', isLocal ? { agent_id: agent, config: equip() } : { agent_id: agent, config: equip(), access: accessPayload(type, acc) })) }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  async function save(e: FormEvent) {
    e.preventDefault(); setErr(''); setBusy('save')
    try {
      await api('POST', '/api/destinations', { team_id: newStorage.team, ...(isLocal ? { name, config: equip() } : { name, config: { ...equip(), host_key: tested?.host_key ?? '' }, label: acc.label, access: { ...accessPayload(type, acc), ...(type === 'sftp' ? { folder } : {}) } }) })
      onSaved()
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  const canSave = !!tested && !!name.trim() && (isLocal || !!acc.label.trim()) && (type !== 'sftp' || (trusted && !!wrote))

  const nameField = (
    <Field label={isLocal || isS3 ? 'Nome do storage' : 'Nome do equipamento'} hint={isLocal ? 'Como aparece nos jobs. Ex.: Disco USB' : isS3 ? 'Ex.: AWS da empresa. O bucket e a pasta são escolhidos em cada job.' : type === 'sftp' ? 'O servidor. Ex.: NAS da matriz. A pasta é de cada acesso: a do primeiro é escolhida abaixo, depois do teste.' : 'O NAS ou servidor. Ex.: NAS da matriz. Os compartilhamentos são escolhidos em cada job.'}><Input autoFocus value={name} onChange={(e) => setName(e.target.value)} required /></Field>
  )
  const verifyField = (
    <Field label="Conferência após o envio" hint={isS3 ? 'Reler baixa o arquivo de novo: na AWS isso é tráfego de saída, cobrado.' : 'Completa relê o arquivo (dobra o tráfego).'}>
      <select className={sel} value={f.verify} onChange={(e) => set({ verify: e.target.value })}>
        {isS3 && <option value="parts">Pelo S3: o serviço confere o SHA-256 de cada parte (recomendado)</option>}
        <option value="full">Completa: relê e compara o SHA-256</option>
        {!isS3 && <option value="size">Rápida: compara só o tamanho</option>}
      </select>
    </Field>
  )
  const accessBlock = !isLocal && (
    <fieldset className="rounded-lg border border-border p-3">
      <legend className="px-1 font-medium">{isS3 ? 'Chave de acesso' : 'Primeiro acesso'}</legend>
      <p className="mb-3 text-muted">{type === 'nfs' ? 'Quem grava nas exportações.' : isS3 ? 'Na AWS: IAM › Usuários › Credenciais de segurança. Para escolher o bucket numa lista, a chave precisa da permissão s3:ListAllMyBuckets; sem ela, você digita o nome no job.' : 'Um usuário do equipamento.'}{!isS3 && ' Depois você pode cadastrar outros acessos, cada um com as permissões do seu usuário.'}</p>
      <AccessFields type={type} value={acc} onChange={setA} />
    </fieldset>
  )
  const testBlock = (
    <div className="rounded-lg border border-border bg-bg p-3">
      {!isLocal && <Field label="Testar a partir do agente" hint={type === 'smb' ? 'Quem acessa o storage é o agente. O teste entra com o usuário e lista os compartilhamentos do equipamento.' : type === 'nfs' ? 'Quem acessa o storage é o agente. O teste lista as exportações do servidor.' : isS3 ? 'Quem acessa o S3 é o agente (0.0.45 ou mais novo). O teste confere a chave e lista os buckets.' : type === 'sftp' ? 'Quem acessa o storage é o agente. O teste entra com o usuário; depois você escolhe a pasta deste acesso e testa a gravação nela.' : 'Quem acessa o storage é o agente. O teste entra com o usuário e lista a pasta inicial.'}><AgentSelect agents={agents} value={agent} min={MIN_AGENT[type]} onChange={(v) => { setAgent(v); reset() }} /></Field>}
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
  )
  const folderBlock = type === 'sftp' && tested && trusted && (
    <SftpFolder body={{ agent_id: agent, config: { ...equip(), host_key: tested.host_key ?? '' }, access: { ...accessPayload(type, acc), folder: '' } }}
      value={folder} onChange={(v) => { setFolder(v); setWrote(null) }} ok={wrote} onOK={setWrote} />
  )
  const footer = (<>
    <ErrorBox message={err} />
    <div className="flex flex-wrap items-center gap-3">
      <Button disabled={!canSave || !!busy}>{busy === 'save' ? 'Salvando…' : 'Salvar storage'}</Button>
      {!tested && <p className="text-xs text-muted">O botão de salvar libera depois de um teste aprovado.</p>}
      {type === 'sftp' && tested && !trusted && <p className="text-xs text-muted">Confirme a impressão digital do servidor para escolher a pasta.</p>}
      {type === 'sftp' && trusted && !wrote && <p className="text-xs text-muted">Escolha a pasta e passe no teste de gravação para salvar.</p>}
    </div>
  </>)

  if (isS3) return (
    <form onSubmit={save} className="space-y-4 text-sm">
      <div className="grid gap-4 lg:grid-cols-2">
        <div className="space-y-3">
          {nameField}
          <Field label="Serviço">
            <select className={sel} value={f.provider} onChange={(e) => set({ provider: e.target.value as Equip['provider'], region: '' })}>
              <option value="aws">Amazon Web Services (AWS)</option>
              <option value="compat">Outro compatível com S3 (Wasabi, Backblaze B2, Cloudflare R2, MinIO…)</option>
            </select>
          </Field>
          {f.provider === 'aws' && <p className="rounded-lg border border-border bg-bg px-3 py-2 text-muted">O agente envia direto para o bucket, em partes conferidas pelo próprio S3. A região de cada bucket é descoberta sozinha.</p>}
          {f.provider === 'compat' && (<>
            <div className="grid grid-cols-[1fr_6.5rem] gap-3">
              <Field label="Endereço do serviço" hint="Sem https://. Ex.: s3.wasabisys.com"><Input value={f.host} onChange={(e) => set({ host: e.target.value })} placeholder="s3.wasabisys.com" required /></Field>
              <Field label="Porta"><Input type="number" min={1} max={65535} value={f.port || ''} placeholder={f.http ? '80' : '443'} onChange={(e) => set({ port: Number(e.target.value) })} /></Field>
            </div>
            <Field label="Região (opcional)" hint="Vazio = us-east-1. B2 e Wasabi: a região do endereço."><Input className="font-mono" value={f.region} onChange={(e) => set({ region: e.target.value.trim().toLowerCase() })} placeholder="us-east-1" /></Field>
            <div className="space-y-1.5">
              <label className="flex items-center gap-2"><input type="checkbox" checked={f.path_style} onChange={(e) => set({ path_style: e.target.checked })} /> Endereço no formato /bucket (MinIO e servidores próprios)</label>
              <label className="flex items-center gap-2"><input type="checkbox" checked={f.http} onChange={(e) => set({ http: e.target.checked })} /> Sem HTTPS (só numa rede local isolada)</label>
              {!f.http && <label className="flex items-center gap-2"><input type="checkbox" checked={f.skip_verify} onChange={(e) => set({ skip_verify: e.target.checked })} /> Aceitar certificado não confiável</label>}
            </div>
          </>)}
          <Field label="Classe de armazenamento" hint="Muda o preço por GB e o custo de leitura. Na dúvida, Standard.">
            <select className={sel} value={f.storage_class} onChange={(e) => set({ storage_class: e.target.value })}>{S3_CLASSES.map(([k, l]) => <option key={k} value={k}>{l}</option>)}</select>
          </Field>
          {verifyField}
        </div>
        <div className="space-y-3">
          {accessBlock}
          {testBlock}
        </div>
      </div>
      {footer}
    </form>
  )

  return (
    <form onSubmit={save} className="space-y-4 text-sm">
      {nameField}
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
      {verifyField}
      {accessBlock}
      {testBlock}
      {folderBlock}
      {footer}
    </form>
  )
}

/** Cadastro ou edição de um acesso de um storage já salvo. */
/** A pasta do acesso SFTP, lida do resumo ("usuário › pasta"): "~" = a pasta inicial; "~/x" = x; "/x" = /x. */
function folderOfSummary(summary: string) {
  const i = summary.indexOf(' › ')
  if (i < 0) return ''
  const f = summary.slice(i + 3)
  return f === '~' ? '' : f.startsWith('~/') ? f.slice(2) : f
}

export function AccessForm({ account, access, onSaved }: { account: CloudAccount; access?: DestAccess; onSaved: () => void }) {
  const type = account.type
  const isSftp = type === 'sftp'
  const agents = useAgents()
  const [agent, setAgent] = useDefaultAgent(agents, MIN_AGENT[type])
  const [a, setA0] = useState<AccessCfg>(() => {
    const x = emptyAccess()
    if (!access) return x
    x.label = access.label
    const who = access.summary.split(' › ')[0]
    if (type === 'nfs') { const m = /UID (\d+), GID (\d+)/.exec(who); if (m) { x.uid = m[1]; x.gid = m[2] } }
    else if (type === 's3') { /* a chave aparece mascarada: digite de novo para trocar */ }
    else { const u = who.replace(/ \(chave\)$/, ''); const i = u.indexOf('\\'); if (i >= 0 && type === 'smb') { x.domain = u.slice(0, i); x.user = u.slice(i + 1) } else x.user = u; x.useKey = who.endsWith(' (chave)') }
    return x
  })
  const initialFolder = access && isSftp ? folderOfSummary(access.summary) : ''
  const [folder, setFolder] = useState(initialFolder)
  const [picking, setPicking] = useState(!access) // na edição, a pasta só é navegada se pedir para trocar
  const [wrote, setWrote] = useState<TestResult | null>(null)
  const [credsChanged, setCredsChanged] = useState(!access)
  const [tested, setTested] = useState<TestResult | null>(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState('')
  const setA = (p: Partial<AccessCfg>) => { setA0((v) => ({ ...v, ...p })); if (Object.keys(p).some((k) => k !== 'label')) { setCredsChanged(true); setTested(null); setWrote(null) } }
  const folderChanged = isSftp && folder !== initialFolder

  async function test() {
    setErr(''); setTested(null); setWrote(null)
    if (!agent) { setErr('Escolha um agente online: é ele que vai acessar o storage.'); return }
    setBusy('test')
    try { setTested(await api<TestResult>('POST', '/api/destinations/test', { agent_id: agent, id: account.id, access_id: access?.id ?? 0, access: { ...accessPayload(type, a), folder: '' } })) }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  async function save(e: FormEvent) {
    e.preventDefault(); setErr(''); setBusy('save')
    try {
      // senha vazia mantém a atual: trocar só a pasta não pede a senha de novo
      const send = credsChanged || folderChanged
      const body = { label: a.label, access: send ? { ...accessPayload(type, a), ...(isSftp ? { folder } : {}) } : undefined }
      if (access) await api('PUT', `/api/destinations/${account.id}/accesses/${access.id}`, body)
      else await api('POST', `/api/destinations/${account.id}/accesses`, body)
      onSaved()
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  const needTest = credsChanged
  const showPicker = isSftp && (picking || credsChanged) && (!credsChanged || !!tested) && !!agent
  const canSave = !!a.label.trim() && (isSftp ? (!(credsChanged || folderChanged) || !!wrote) : (!needTest || !!tested))
  return (
    <form onSubmit={save} className="space-y-4 text-sm">
      <p className="text-muted">Acesso ao equipamento <b>{account.name}</b> ({account.account_label}).{access && access.jobs > 0 ? ` ${access.jobs} job(s) usam este acesso: credenciais e pasta novas valem para eles no próximo backup.` : ''}</p>
      <AccessFields type={type} value={a} onChange={setA} editing={!!access} />
      {(needTest || (isSftp && picking)) && (
        <div className="rounded-lg border border-border bg-bg p-3">
          <Field label={needTest ? 'Testar a partir do agente' : 'Agente que acessa o storage'} hint={isSftp ? 'O teste entra com este usuário; depois você escolhe a pasta deste acesso e testa a gravação nela.' : undefined}><AgentSelect agents={agents} value={agent} min={MIN_AGENT[type]} onChange={(v) => { setAgent(v); setTested(null); setWrote(null) }} /></Field>
          {needTest && <div className="mt-3"><Button type="button" variant="ghost" onClick={test} disabled={!!busy}>{busy === 'test' ? 'Testando…' : 'Testar acesso'}</Button></div>}
          {tested && <TestOK type={type} r={tested} />}
        </div>
      )}
      {isSftp && !picking && !credsChanged && (
        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-border p-3">
          <FolderIcon /><span>Pasta deste acesso:</span><code className="min-w-0 flex-1 break-all">{sftpFolderLabel(folder)}</code>
          <Button type="button" variant="ghost" onClick={() => setPicking(true)}>Trocar a pasta</Button>
        </div>
      )}
      {showPicker && (
        <SftpFolder key={agent} body={{ agent_id: agent, id: account.id, access_id: access?.id ?? 0, access: { ...accessPayload(type, a), folder: '' } }}
          value={folder} onChange={(v) => { setFolder(v); setWrote(null) }} ok={wrote} onOK={setWrote} />
      )}
      <ErrorBox message={err} />
      <Button disabled={!canSave || !!busy}>{busy === 'save' ? 'Salvando…' : 'Salvar acesso'}</Button>
      {needTest && !tested && <p className="text-xs text-muted">O botão de salvar libera depois de um teste aprovado.</p>}
      {isSftp && (credsChanged || folderChanged) && (!needTest || tested) && !wrote && <p className="text-xs text-muted">Passe no teste de gravação da pasta para salvar.</p>}
    </form>
  )
}

/** Teste de um storage já salvo: na pasta local e no SFTP, grava e relê (no SFTP, na pasta do acesso); nos outros, o acesso escolhido entra e lista os compartilhamentos. */
export function TestDestination({ account, access }: { account: CloudAccount; access?: DestAccess }) {
  const agents = useAgents()
  const [agent, setAgent] = useState(0)
  const [r, setR] = useState<TestResult | null>(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  async function run() {
    setR(null); setErr(''); setBusy(true)
    try { setR(await api<TestResult>('POST', '/api/destinations/test', { agent_id: agent, id: account.id, access_id: access?.id ?? 0, write: account.type === 'sftp' })) }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  return (
    <div className="space-y-3 text-sm">
      <p className="text-muted">Escolha o agente que vai acessar o storage ({account.account_label}{access ? ` · acesso ${access.label}` : ''}).</p>
      <AgentSelect agents={agents} value={agent} min={MIN_AGENT[account.type]} onChange={setAgent} />
      {r && <TestOK type={account.type} r={r} />}
      <ErrorBox message={err} />
      <Button onClick={run} disabled={busy || !agent}>{busy ? 'Testando…' : 'Testar'}</Button>
    </div>
  )
}

/** Mede o espaço de um storage pelo agente escolhido (0.0.81): para o storage que ainda não tem job, ou cujo agente que
 * grava nele não está conectado. No NFS e no SMB, o agente descobre a exportação/compartilhamento; se houver mais de um,
 * pergunta em qual medir. */
export function MeasureSpace({ account, onDone }: { account: CloudAccount; onDone: () => void }) {
  const agents = useAgents()
  const [agent, setAgent] = useDefaultAgent(agents, MIN_AGENT[account.type])
  const accs = account.accesses ?? []
  const [access, setAccess] = useState(accs[0]?.id ?? 0)
  const [shares, setShares] = useState<string[]>([])
  const [share, setShare] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const needsAccess = account.type !== 'local'
  const where = account.type === 'nfs' ? 'exportação' : 'compartilhamento'
  async function run() {
    setErr(''); setBusy(true)
    try {
      const r = await api<{ shares?: string[]; quota_total?: number }>('POST', `/api/destinations/${account.id}/space`, { agent_id: agent, access_id: access, share })
      if (r.shares?.length) { setShares(r.shares); setShare(r.shares[0]); return }
      onDone()
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  return (
    <div className="space-y-3 text-sm">
      <p className="text-muted">Este storage ainda não tem um job com agente conectado para medir o espaço. Escolha quem mede agora; depois que um job passar a usá-lo, a medição a cada 15 minutos segue sozinha.</p>
      <Field label="Agente que mede"><AgentSelect agents={agents} value={agent} min={MIN_AGENT[account.type]} onChange={(v) => { setAgent(v); setShares([]); setShare('') }} /></Field>
      {needsAccess && accs.length > 1 && (
        <Field label="Acesso">
          <select className={sel} value={access} onChange={(e) => { setAccess(Number(e.target.value)); setShares([]); setShare('') }} aria-label="Acesso usado na medição">
            {accs.map((x) => <option key={x.id} value={x.id}>{x.label}{x.summary ? ` · ${x.summary}` : ''}</option>)}
          </select>
        </Field>
      )}
      {needsAccess && accs.length === 0 && <ErrorBox message="Este storage não tem nenhum acesso. Cadastre um em “+ Novo acesso” antes de medir." />}
      {shares.length > 1 && (
        <Field label={`Em qual ${where} medir?`} hint={`O agente encontrou ${shares.length}. Cada ${where} pode ter um espaço diferente.`}>
          <select className={sel} value={share} onChange={(e) => setShare(e.target.value)} aria-label={`Escolha a ${where}`}>
            {shares.map((x) => <option key={x} value={x}>{x}</option>)}
          </select>
        </Field>
      )}
      <ErrorBox message={err} />
      <Button onClick={run} disabled={busy || !agent || (needsAccess && !access)}>{busy ? 'Medindo…' : 'Medir agora'}</Button>
    </div>
  )
}
