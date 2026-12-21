// Notificações › Remetentes: os servidores SMTP e os bots do Telegram do sistema (vários; um de cada é o padrão), com
// teste de envio. Cada destinatário escolhe por qual remetente recebe (0.0.83).
import React, { FormEvent, useState } from 'react'
import { api, ApiError } from '../api'
import { Badge, Button, Card, ErrorBox, Field, Input } from '../ui'
import { confirmar } from '../Dialogs'
import { TeamChip, TeamPick, firstTeam, useNotifyTeams } from './NotifyTeams'

export type MailView = { configured: boolean; host: string; port: number; security: string; auth: string; user: string; has_password: boolean; from: string; from_name: string; reply_to: string; skip_verify: boolean }
export type SenderItem = { id: number; name: string; is_default: boolean; used_by: string[]; mail?: MailView; has_token?: boolean; team_id?: number }

export type SendersView = {
  mail: MailView
  telegram: { configured: boolean; has_token: boolean }
  email_2fa_users: number
  mail_senders: SenderItem[]
  telegram_senders: SenderItem[]
  system_default?: { mail: boolean; telegram: boolean } // 0.0.90: se o padrão do sistema existe (a equipe sem remetente próprio usa ele)
}

const sel = 'w-full rounded-lg border border-border bg-surface px-3 py-2'
const PORTS: [number, string, string][] = [[587, 'starttls', '587 (STARTTLS)'], [465, 'ssl', '465 (SSL/TLS)'], [25, 'none', '25 (sem criptografia ou STARTTLS)']]

// Summary mostra uma configuração salva recolhida (sem campos abertos nem segredos), em pares rótulo/valor.
function Summary({ rows }: { rows: [string, React.ReactNode][] }) {
  return (
    <dl className="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-2">
      {rows.map(([k, val]) => <div key={k} className="flex min-w-0 gap-2"><dt className="w-36 shrink-0 text-muted">{k}</dt><dd className="min-w-0 break-words font-medium">{val}</dd></div>)}
    </dl>
  )
}

const SEC_LABEL: Record<string, string> = { starttls: 'STARTTLS', ssl: 'SSL/TLS', none: 'sem criptografia' }

type Res = { ok: boolean; text: string } | null
function Result({ r }: { r: Res }) {
  if (!r) return null
  return <div className={`rounded-lg border px-3 py-2 text-sm ${r.ok ? 'border-ok/40 bg-ok/10 text-ok' : 'border-danger/40 bg-danger/10 text-danger'}`}>{r.text}</div>
}

// mailBody: os campos do SMTP que a API aceita (o servidor recusa campos desconhecidos).
function mailBody(v: MailView) {
  return { host: v.host, port: v.port, security: v.security, auth: v.auth, user: v.user, password: '', from: v.from, from_name: v.from_name, reply_to: v.reply_to, skip_verify: v.skip_verify }
}

// senderLabel é o nome de um remetente para os seletores e avisos ("Padrão (SMTP principal)"). Desde a 0.0.90, o padrão
// de um destinatário de equipe é o da equipe; sem ele, o do sistema.
export function senderLabel(list: SenderItem[], id: number, team = 0): string {
  const d = list.find((x) => x.is_default && (x.team_id ?? 0) === team) ?? (team ? list.find((x) => x.is_default && !x.team_id) : undefined)
  const def = d ? `Padrão (${d.name})` : team ? 'Padrão do sistema' : 'Padrão'
  if (id === 0) return def
  return list.find((x) => x.id === id)?.name ?? def
}

function UsedBy({ s, kind }: { s: SenderItem; kind: 'mail' | 'telegram' }) {
  const what = kind === 'mail' ? 'e-mail' : 'Telegram'
  if (s.used_by.length === 0) return <p className="text-xs text-muted">{s.is_default ? `Nenhum destinatário com ${what} no momento.` : 'Nenhum destinatário escolheu este remetente ainda.'}</p>
  return <p className="text-xs text-muted">Envia para: <span className="text-text">{s.used_by.join(', ')}</span></p>
}

export default function Senders({ view, reload }: { view: SendersView; reload: () => void }) {
  const { isAdmin } = useNotifyTeams()
  return (
    <div className="space-y-8">
      {!isAdmin && (
        <div className="rounded-lg border border-border bg-bg px-4 py-3 text-sm text-muted">
          Os remetentes da sua equipe. Sem um próprio, os avisos da equipe saem pelo <b className="text-text">padrão do sistema</b>
          {' '}(e-mail: {view.system_default?.mail ? 'configurado' : 'não configurado'}; Telegram: {view.system_default?.telegram ? 'configurado' : 'não configurado'}), mantido pelo administrador.
          Cadastre um próprio para os avisos saírem pelo SMTP ou pelo bot da equipe.
        </div>
      )}
      <SenderSection kind="mail" title="E-mail (SMTP)" items={view.mail_senders} reload={reload} users2FA={view.email_2fa_users}
        help={!isAdmin ? <>Os servidores que enviam os e-mails da sua equipe. O <b>padrão da equipe</b> manda para os destinatários dela sem remetente escolhido. Para um cliente receber pelo SMTP dele, cadastre outro aqui e escolha-o no destinatário.</> : <>Os servidores que enviam os e-mails do sistema. O <b>padrão</b> manda para os destinatários sem remetente escolhido e envia os códigos da verificação em duas etapas por e-mail. Para um cliente receber pelo SMTP dele, cadastre outro aqui e escolha-o no destinatário.</>} />
      <SenderSection kind="telegram" title="Bots do Telegram" items={view.telegram_senders} reload={reload} users2FA={0}
        help={<>Crie cada bot com o <b>@BotFather</b> no Telegram e cole o token aqui. O <b>padrão</b> manda para os destinatários sem bot escolhido. Quem recebe fica em <b>Destinatários</b>; cada pessoa precisa mandar uma mensagem (<code>/start</code>) ao bot que vai falar com ela, e, num grupo, o bot precisa estar no grupo.</>} />
    </div>
  )
}

function SenderSection({ kind, title, help, items, users2FA, reload }: { kind: 'mail' | 'telegram'; title: string; help: React.ReactNode; items: SenderItem[]; users2FA: number; reload: () => void }) {
  const [adding, setAdding] = useState(false)
  const [msg, setMsg] = useState('')
  // o operador sem remetente próprio usa o do sistema: o formulário só abre quando ele pede (0.0.90)
  const { isAdmin } = useNotifyTeams()
  const empty = items.length === 0 && isAdmin
  // o padrão só sai depois de outro da mesma equipe virar o padrão (0.0.90: cada equipe tem o dela)
  const sameTeam = (s: SenderItem) => items.filter((x) => (x.team_id ?? 0) === (s.team_id ?? 0)).length
  const done = (text: string) => { setAdding(false); setMsg(text); reload() }
  return (
    <section className="space-y-3">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div className="min-w-0 max-w-3xl">
          <h2 className="text-lg font-semibold">{title}</h2>
          <p className="text-sm text-muted">{help}</p>
        </div>
        {items.length === 0 && !isAdmin && !adding && <span className="text-sm text-muted">Sem {kind === 'mail' ? 'servidor SMTP' : 'bot'} próprio: usa o padrão do sistema.</span>}
        {!empty && !adding && <Button onClick={() => { setMsg(''); setAdding(true) }}>{kind === 'mail' ? '+ Novo servidor SMTP' : '+ Novo bot'}</Button>}
      </div>
      {msg && <div className="rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-sm text-ok">{msg}</div>}
      {(adding || empty) && (kind === 'mail'
        ? <MailForm item={null} first={empty} onCancel={empty ? undefined : () => setAdding(false)} onDone={done} />
        : <BotForm item={null} first={empty} onCancel={empty ? undefined : () => setAdding(false)} onDone={done} />)}
      {items.map((s) => kind === 'mail'
        ? <MailCard key={s.id} s={s} many={sameTeam(s) > 1} users2FA={s.team_id ? 0 : users2FA} reload={reload} />
        : <BotCard key={s.id} s={s} many={sameTeam(s) > 1} reload={reload} />)}
    </section>
  )
}

// senderActions: tornar padrão e excluir (o servidor recusa excluir um remetente em uso, dizendo quem o usa).
function senderActions(kind: 'mail' | 'telegram', s: SenderItem, reload: () => void, setErr: (e: string) => void, extraWarn = '') {
  async function makeDefault() {
    setErr('')
    try { await api('POST', `/api/notify/senders/${kind}/${s.id}/default`); reload() } catch (x) { setErr((x as ApiError).message) }
  }
  async function remove() {
    const what = kind === 'mail' ? 'o remetente de e-mail' : 'o bot'
    const last = s.is_default ? (kind === 'mail' ? ` Os avisos por e-mail param de ser enviados.${extraWarn}` : ' Os avisos pelo Telegram param de ser enviados.') : ''
    if (!(await confirmar({ title: `Excluir ${what} "${s.name}"?`, message: `Esta ação não pode ser desfeita.${last}`, confirmLabel: 'Excluir', danger: true }))) return
    setErr('')
    try { await api('DELETE', `/api/notify/senders/${kind}/${s.id}`); reload() } catch (x) { setErr((x as ApiError).message) }
  }
  return { makeDefault, remove }
}

function CardHead({ s, ready }: { s: SenderItem; ready: boolean }) {
  return (
    <div className="flex flex-wrap items-start justify-between gap-3">
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <h3 className="font-semibold">{s.name}</h3>
        {s.is_default && <Badge tone="ok">{s.team_id ? 'Padrão da equipe' : 'Padrão'}</Badge>}
        <TeamChip id={s.team_id} />
      </div>
      {ready ? <span className="rounded-full bg-ok/15 px-3 py-1 text-xs font-semibold text-ok">● Pronto para enviar</span>
        : <span className="rounded-full bg-danger/15 px-3 py-1 text-xs font-semibold text-danger">● Incompleto</span>}
    </div>
  )
}

// ------------------------------------------------------------------ e-mail

function MailCard({ s, many, users2FA, reload }: { s: SenderItem; many: boolean; users2FA: number; reload: () => void }) {
  const [editing, setEditing] = useState(false)
  const [testTo, setTestTo] = useState('')
  const [res, setRes] = useState<Res>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const warn2FA = users2FA > 0 ? ` ${users2FA} usuário(s) usam a verificação por e-mail e só vão conseguir entrar com os códigos de recuperação (ou depois que um administrador zerar o 2FA deles).` : ''
  const { makeDefault, remove } = senderActions('mail', s, reload, setErr, warn2FA)
  const v = s.mail
  if (editing || !v) return <MailForm item={s} first={false} onCancel={v ? () => setEditing(false) : undefined} onDone={() => { setEditing(false); reload() }} />
  async function test() {
    if (!v) return
    setErr(''); setRes(null); setBusy(true)
    try {
      const r = await api<{ ok: boolean; error?: string }>('POST', '/api/notify/senders/mail/test', { ...mailBody(v), id: s.id, test_to: testTo })
      setRes(r.ok ? { ok: true, text: `E-mail de teste enviado para ${testTo} por "${s.name}". Confira a caixa de entrada (e o spam).` } : { ok: false, text: r.error ?? 'falhou' })
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  return (
    <Card>
      <div className="space-y-4">
        <CardHead s={s} ready />
        <Summary rows={[
          ['Servidor', `${v.host}:${v.port} · ${SEC_LABEL[v.security] ?? v.security}${v.security !== 'none' && v.skip_verify ? ' · aceita certificado não confiável' : ''}`],
          ['Autenticação', v.auth === 'login' ? <>{v.user} · senha {v.has_password ? 'salva (oculta)' : 'não informada'}</> : 'sem autenticação'],
          ['Remetente', v.from_name ? `${v.from_name} <${v.from}>` : v.from],
          ['Responder para', v.reply_to || '—'],
        ]} />
        <UsedBy s={s} kind="mail" />
        <div className="flex flex-wrap items-end gap-2 rounded-lg border border-border p-3">
          <div className="min-w-0 flex-1 basis-56"><Field label="Testar: mandar um e-mail para"><Input type="email" value={testTo} onChange={(e) => { setTestTo(e.target.value); setRes(null) }} placeholder="voce@suaempresa.com.br" /></Field></div>
          <Button type="button" variant="ghost" onClick={test} disabled={busy || !testTo.trim()}>{busy ? 'Enviando…' : 'Enviar e-mail de teste'}</Button>
        </div>
        <Result r={res} />
        <ErrorBox message={err} />
        <div className="flex flex-wrap items-center gap-2">
          <Button type="button" onClick={() => { setRes(null); setErr(''); setEditing(true) }}>Editar</Button>
          {!s.is_default && <Button type="button" variant="ghost" onClick={makeDefault}>Tornar padrão</Button>}
          {(!s.is_default || !many) && <Button type="button" variant="ghost" onClick={remove}>Excluir</Button>}
        </div>
      </div>
    </Card>
  )
}

function MailForm({ item, first, onCancel, onDone }: { item: SenderItem | null; first: boolean; onCancel?: () => void; onDone: (msg: string) => void }) {
  const v = item?.mail
  const [f, setF] = useState(() => ({
    name: item?.name ?? (first ? 'SMTP principal' : ''), host: v?.host ?? '', port: v?.port ?? 587, security: v?.security ?? 'starttls', auth: v?.auth ?? 'login', user: v?.user ?? '', password: '',
    from: v?.from ?? '', from_name: v?.from_name || 'Coruja Backup', reply_to: v?.reply_to ?? '', skip_verify: v?.skip_verify ?? false,
  }))
  const [testTo, setTestTo] = useState('')
  const [res, setRes] = useState<Res>(null)
  const [tested, setTested] = useState(false)
  const [busy, setBusy] = useState<'' | 'test' | 'save'>('')
  const [err, setErr] = useState('')
  const set = (p: Partial<typeof f>) => { setF({ ...f, ...p }); setTested(false); setRes(null) }
  const body = () => ({ ...f, port: Number(f.port) || 0 })
  const ctx = useNotifyTeams()
  const [team, setTeam] = useState(() => firstTeam(ctx))
  const portKnown = PORTS.some(([p]) => p === Number(f.port))
  async function test() {
    setErr(''); setRes(null); setBusy('test')
    try {
      const r = await api<{ ok: boolean; error?: string }>('POST', '/api/notify/senders/mail/test', { ...body(), id: item?.id ?? -1, test_to: testTo })
      setRes(r.ok ? { ok: true, text: `E-mail de teste enviado para ${testTo}. Confira a caixa de entrada (e o spam).` } : { ok: false, text: r.error ?? 'falhou' }); setTested(r.ok)
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  async function save(e: FormEvent) {
    e.preventDefault(); setErr('')
    if (!tested && !(await confirmar({ title: 'Salvar sem testar?', message: 'O envio não foi testado com estes dados. Se estiverem errados, os avisos (e, no remetente padrão, os códigos do 2FA por e-mail) não chegam.', confirmLabel: 'Salvar assim mesmo' }))) return
    setBusy('save')
    try {
      if (item) await api('PUT', `/api/notify/senders/mail/${item.id}`, body())
      else await api('POST', '/api/notify/senders/mail/new', { ...body(), team_id: team })
      onDone(item ? `Remetente "${f.name}" salvo.` : `Remetente "${f.name}" cadastrado.${first ? '' : ' Escolha-o nos destinatários que devem receber por ele.'}`)
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  return (
    <Card>
      <form onSubmit={save} className="space-y-4">
        <h3 className="font-semibold">{item ? `Editar "${item.name}"` : first ? 'Configurar o envio de e-mail' : 'Novo servidor SMTP'}</h3>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <div className="sm:col-span-2"><Field label="Nome do remetente" hint="Para identificar no Coruja. Ex.: SMTP principal, SMTP do Cliente A."><Input value={f.name} onChange={(e) => set({ name: e.target.value })} maxLength={100} required /></Field></div>
          {!item && <div className="sm:col-span-2"><TeamPick value={team} onChange={setTeam} what="o remetente (e os destinatários dela mandam por ele)" /></div>}
          <div className="sm:col-span-2"><Field label="Servidor SMTP (nome ou IP)"><Input value={f.host} onChange={(e) => set({ host: e.target.value })} placeholder="smtp.suaempresa.com.br" required /></Field></div>
          <Field label="Porta">
            <select className={sel} value={portKnown ? String(f.port) : 'outra'} onChange={(e) => { const p = PORTS.find(([n]) => String(n) === e.target.value); set(p ? { port: p[0], security: p[1] } : { port: 2525 }) }}>
              {PORTS.map(([p, , l]) => <option key={p} value={p}>{l}</option>)}
              <option value="outra">Outra…</option>
            </select>
          </Field>
          {portKnown ? (
            <Field label="Segurança">
              <select className={sel} value={f.security} onChange={(e) => set({ security: e.target.value })}>
                <option value="starttls">STARTTLS</option><option value="ssl">SSL/TLS</option><option value="none">Sem criptografia</option>
              </select>
            </Field>
          ) : (
            <div className="grid grid-cols-2 gap-2">
              <Field label="Número da porta"><Input type="number" min={1} max={65535} value={f.port} onChange={(e) => set({ port: Number(e.target.value) })} /></Field>
              <Field label="Segurança"><select className={sel} value={f.security} onChange={(e) => set({ security: e.target.value })}><option value="starttls">STARTTLS</option><option value="ssl">SSL/TLS</option><option value="none">Nenhuma</option></select></Field>
            </div>
          )}
          <Field label="Autenticação">
            <select className={sel} value={f.auth} onChange={(e) => set({ auth: e.target.value })}>
              <option value="login">Usuário e senha</option><option value="none">Sem autenticação (relay interno)</option>
            </select>
          </Field>
          {f.auth === 'login' && (<>
            <Field label="Usuário"><Input autoComplete="off" value={f.user} onChange={(e) => set({ user: e.target.value })} required /></Field>
            <div className="sm:col-span-2"><Field label="Senha" hint={v?.has_password ? 'Senha salva. Deixe vazio para manter (com o mesmo usuário).' : 'Fica cifrada no banco; nunca é mostrada de novo.'}><Input type="password" autoComplete="new-password" value={f.password} placeholder={v?.has_password ? '••••••••' : ''} onChange={(e) => set({ password: e.target.value })} /></Field></div>
          </>)}
          <div className="sm:col-span-2"><Field label="E-mail do remetente (From)"><Input type="email" value={f.from} onChange={(e) => set({ from: e.target.value })} placeholder="backup@suaempresa.com.br" required /></Field></div>
          <Field label="Nome exibido no e-mail"><Input value={f.from_name} onChange={(e) => set({ from_name: e.target.value })} maxLength={100} /></Field>
          <Field label="Responder para (opcional)" hint="Reply-To"><Input type="email" value={f.reply_to} onChange={(e) => set({ reply_to: e.target.value })} placeholder="ti@suaempresa.com.br" /></Field>
        </div>
        {f.security !== 'none' && <label className="flex items-start gap-2 text-sm"><input type="checkbox" className="mt-1" checked={f.skip_verify} onChange={(e) => set({ skip_verify: e.target.checked })} /><span>Aceitar certificado não confiável <span className="text-muted">(servidor interno com certificado autoassinado)</span></span></label>}
        {f.security === 'none' && f.auth === 'login' && <div className="rounded-lg border border-danger/40 bg-danger/10 px-3 py-2 text-sm text-danger">Sem criptografia, a senha do SMTP trafega aberta na rede. Prefira STARTTLS ou SSL/TLS.</div>}
        <div className="flex flex-wrap items-end gap-2 rounded-lg border border-border p-3">
          <div className="min-w-0 flex-1 basis-56"><Field label="Testar: mandar um e-mail para"><Input type="email" value={testTo} onChange={(e) => { setTestTo(e.target.value); setRes(null) }} placeholder="voce@suaempresa.com.br" /></Field></div>
          <Button type="button" variant="ghost" onClick={test} disabled={busy !== '' || !testTo.trim()}>{busy === 'test' ? 'Enviando…' : 'Enviar e-mail de teste'}</Button>
        </div>
        <Result r={res} />
        <ErrorBox message={err} />
        <div className="flex flex-wrap items-center gap-2">
          <Button disabled={busy !== ''}>{busy === 'save' ? 'Salvando…' : 'Salvar'}</Button>
          {onCancel && <Button type="button" variant="ghost" onClick={onCancel} disabled={busy !== ''}>Cancelar</Button>}
        </div>
      </form>
    </Card>
  )
}

// ------------------------------------------------------------------ Telegram

function BotCard({ s, many, reload }: { s: SenderItem; many: boolean; reload: () => void }) {
  const [editing, setEditing] = useState(false)
  const [res, setRes] = useState<Res>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const { makeDefault, remove } = senderActions('telegram', s, reload, setErr)
  if (editing) return <BotForm item={s} first={false} onCancel={() => setEditing(false)} onDone={() => { setEditing(false); reload() }} />
  async function test() {
    setErr(''); setRes(null); setBusy(true)
    try {
      const r = await api<{ ok: boolean; bot?: string; error?: string }>('POST', '/api/notify/senders/telegram/test', { id: s.id })
      setRes(r.ok ? { ok: true, text: `Bot @${r.bot} respondeu.` } : { ok: false, text: (r.bot ? `Bot @${r.bot}: ` : '') + (r.error ?? 'falhou') })
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  return (
    <Card>
      <div className="space-y-4">
        <CardHead s={s} ready={!!s.has_token} />
        <Summary rows={[['Token do bot', s.has_token ? 'salvo (oculto)' : 'não informado']]} />
        <UsedBy s={s} kind="telegram" />
        <Result r={res} />
        <ErrorBox message={err} />
        <div className="flex flex-wrap items-center gap-2">
          <Button type="button" onClick={() => { setRes(null); setErr(''); setEditing(true) }}>Editar</Button>
          <Button type="button" variant="ghost" onClick={test} disabled={busy}>{busy ? 'Testando…' : 'Testar o token'}</Button>
          {!s.is_default && <Button type="button" variant="ghost" onClick={makeDefault}>Tornar padrão</Button>}
          {(!s.is_default || !many) && <Button type="button" variant="ghost" onClick={remove}>Excluir</Button>}
        </div>
      </div>
    </Card>
  )
}

function BotForm({ item, first, onCancel, onDone }: { item: SenderItem | null; first: boolean; onCancel?: () => void; onDone: (msg: string) => void }) {
  const [name, setName] = useState(item?.name ?? (first ? 'Bot principal' : ''))
  const [token, setToken] = useState('')
  const [res, setRes] = useState<Res>(null)
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')
  const hasToken = !!item?.has_token
  const ctx = useNotifyTeams()
  const [team, setTeam] = useState(() => firstTeam(ctx))
  async function save(e: FormEvent) {
    e.preventDefault(); setErr(''); setBusy('save')
    try {
      if (item) await api('PUT', `/api/notify/senders/telegram/${item.id}`, { name, token })
      else await api('POST', '/api/notify/senders/telegram/new', { name, token, team_id: team })
      onDone(item ? `Bot "${name}" salvo.` : `Bot "${name}" cadastrado.${first ? '' : ' Escolha-o nos destinatários que devem receber por ele (cada pessoa precisa mandar /start a este bot).'}`)
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  async function test() {
    setErr(''); setRes(null); setBusy('token')
    try {
      const r = await api<{ ok: boolean; bot?: string; error?: string }>('POST', '/api/notify/senders/telegram/test', { token, id: item?.id ?? -1 })
      setRes(r.ok ? { ok: true, text: `Bot @${r.bot} respondeu.` } : { ok: false, text: (r.bot ? `Bot @${r.bot}: ` : '') + (r.error ?? 'falhou') })
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  return (
    <Card>
      <form onSubmit={save} className="space-y-4">
        <h3 className="font-semibold">{item ? `Editar "${item.name}"` : first ? 'Configurar o bot do Telegram' : 'Novo bot'}</h3>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label="Nome do bot" hint="Para identificar no Coruja. Ex.: Bot principal, Bot do Cliente A."><Input value={name} onChange={(e) => setName(e.target.value)} maxLength={100} required /></Field>
          {!item && <div className="sm:col-span-2"><TeamPick value={team} onChange={setTeam} what="o bot (e os destinatários dela mandam por ele)" /></div>}
          <div className="flex flex-wrap items-end gap-2">
            <div className="min-w-0 flex-1 basis-48"><Field label="Token do bot" hint={hasToken ? 'Token salvo. Deixe vazio para manter.' : 'Ex.: 123456789:AAH…'}><Input type="password" autoComplete="off" value={token} placeholder={hasToken ? '••••••••' : ''} onChange={(e) => { setToken(e.target.value); setRes(null) }} /></Field></div>
            <Button type="button" variant="ghost" onClick={test} disabled={busy !== '' || (!token && !hasToken)}>{busy === 'token' ? 'Testando…' : 'Testar o token'}</Button>
          </div>
        </div>
        <Result r={res} />
        <ErrorBox message={err} />
        <div className="flex flex-wrap items-center gap-2">
          <Button disabled={busy !== '' || (!token && !hasToken)}>{busy === 'save' ? 'Salvando…' : 'Salvar'}</Button>
          {onCancel && <Button type="button" variant="ghost" onClick={onCancel} disabled={busy !== ''}>Cancelar</Button>}
        </div>
      </form>
    </Card>
  )
}
