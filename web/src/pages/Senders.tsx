// Notificações › Remetentes: o servidor SMTP e o bot do Telegram do sistema, com teste de envio.
import React, { FormEvent, useEffect, useState } from 'react'
import { api, ApiError } from '../api'
import { Button, Card, ErrorBox, Field, IconButton, Input } from '../ui'
import { confirmar } from '../Dialogs'

export type TgRecipient = { id: string; name: string; chat_id: string }
export type SendersView = {
  mail: { configured: boolean; host: string; port: number; security: string; auth: string; user: string; has_password: boolean; from: string; from_name: string; reply_to: string; skip_verify: boolean }
  telegram: { configured: boolean; has_token: boolean; recipients: TgRecipient[] }
  email_2fa_users: number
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

function Result({ r }: { r: { ok: boolean; text: string } | null }) {
  if (!r) return null
  return <div className={`rounded-lg border px-3 py-2 text-sm ${r.ok ? 'border-ok/40 bg-ok/10 text-ok' : 'border-danger/40 bg-danger/10 text-danger'}`}>{r.text}</div>
}

export default function Senders({ view, reload }: { view: SendersView; reload: () => void }) {
  return (
    <div className="space-y-6">
      <MailSender v={view.mail} users2FA={view.email_2fa_users} reload={reload} />
      <TelegramBot v={view.telegram} reload={reload} />
    </div>
  )
}

// ------------------------------------------------------------------ e-mail

function MailSender({ v, users2FA, reload }: { v: SendersView['mail']; users2FA: number; reload: () => void }) {
  const init = () => ({ host: v.host, port: v.port, security: v.security, auth: v.auth, user: v.user, password: '', from: v.from, from_name: v.from_name || 'Coruja Backup', reply_to: v.reply_to, skip_verify: v.skip_verify })
  const [f, setF] = useState(init)
  const [testTo, setTestTo] = useState('')
  const [res, setRes] = useState<{ ok: boolean; text: string } | null>(null)
  const [tested, setTested] = useState(false)
  const [busy, setBusy] = useState<'' | 'test' | 'save'>('')
  const [err, setErr] = useState('')
  const [editing, setEditing] = useState(!v.configured)
  useEffect(() => { setF(init()) }, [v]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { if (!v.configured) setEditing(true) }, [v.configured])
  const set = (p: Partial<typeof f>) => { setF({ ...f, ...p }); setTested(false); setRes(null) }
  const body = () => ({ ...f, port: Number(f.port) || 0 })
  const portKnown = PORTS.some(([p]) => p === Number(f.port))
  async function test() {
    setErr(''); setRes(null); setBusy('test')
    try {
      const r = await api<{ ok: boolean; error?: string }>('POST', '/api/notify/senders/mail/test', { ...body(), test_to: testTo })
      setRes(r.ok ? { ok: true, text: `E-mail de teste enviado para ${testTo}. Confira a caixa de entrada (e o spam).` } : { ok: false, text: r.error ?? 'falhou' }); setTested(r.ok)
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  async function save(e: FormEvent) {
    e.preventDefault(); setErr('')
    if (!tested && !(await confirmar({ title: 'Salvar sem testar?', message: 'O envio não foi testado com estes dados. Se estiverem errados, os avisos e os códigos do 2FA por e-mail não chegam.', confirmLabel: 'Salvar assim mesmo' }))) return
    setBusy('save')
    try { await api('PUT', '/api/notify/senders/mail', body()); setRes({ ok: true, text: 'Remetente de e-mail salvo.' }); setEditing(false); reload() }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  async function remove() {
    const warn = users2FA > 0 ? ` ${users2FA} usuário(s) usam a verificação por e-mail e só vão conseguir entrar com os códigos de recuperação (ou depois que um administrador zerar o 2FA deles).` : ''
    if (!(await confirmar({ title: 'Remover o remetente de e-mail?', message: `Os avisos por e-mail param de ser enviados.${warn}`, confirmLabel: 'Remover', danger: true }))) return
    try { await api('DELETE', '/api/notify/senders/mail'); reload() } catch (x) { setErr((x as ApiError).message) }
  }
  const testBox = (
    <div className="flex flex-wrap items-end gap-2 rounded-lg border border-border p-3">
      <div className="min-w-0 flex-1 basis-56"><Field label="Testar: mandar um e-mail para"><Input type="email" value={testTo} onChange={(e) => { setTestTo(e.target.value); setRes(null) }} placeholder="voce@suaempresa.com.br" /></Field></div>
      <Button type="button" variant="ghost" onClick={test} disabled={busy !== '' || !testTo.trim()}>{busy === 'test' ? 'Enviando…' : 'Enviar e-mail de teste'}</Button>
    </div>
  )
  if (!editing) return (
    <Card>
      <div className="space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0">
            <h2 className="font-semibold">E-mail (SMTP)</h2>
            <p className="text-sm text-muted">Configurado. Os dados ficam ocultos; use <b>Editar</b> para mudar.</p>
          </div>
          <span className="rounded-full bg-ok/15 px-3 py-1 text-xs font-semibold text-ok">● Pronto para enviar</span>
        </div>
        <Summary rows={[
          ['Servidor', `${v.host}:${v.port} · ${SEC_LABEL[v.security] ?? v.security}${v.security !== 'none' && v.skip_verify ? ' · aceita certificado não confiável' : ''}`],
          ['Autenticação', v.auth === 'login' ? <>{v.user} · senha {v.has_password ? 'salva (oculta)' : 'não informada'}</> : 'sem autenticação'],
          ['Remetente', v.from_name ? `${v.from_name} <${v.from}>` : v.from],
          ['Responder para', v.reply_to || '—'],
        ]} />
        {testBox}
        <Result r={res} />
        <ErrorBox message={err} />
        <div className="flex flex-wrap items-center gap-2">
          <Button type="button" onClick={() => { setRes(null); setEditing(true) }}>Editar</Button>
          <Button type="button" variant="ghost" onClick={remove}>Remover</Button>
        </div>
      </div>
    </Card>
  )
  return (
    <Card>
      <form onSubmit={save} className="space-y-4">
        <div>
          <h2 className="font-semibold">E-mail (SMTP)</h2>
          <p className="text-sm text-muted">O servidor que envia todos os e-mails do sistema: avisos, relatórios e os códigos da verificação em duas etapas por e-mail.</p>
        </div>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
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
            <div className="sm:col-span-2"><Field label="Senha" hint={v.has_password ? 'Senha salva. Deixe vazio para manter (com o mesmo usuário).' : 'Fica cifrada no banco; nunca é mostrada de novo.'}><Input type="password" autoComplete="new-password" value={f.password} placeholder={v.has_password ? '••••••••' : ''} onChange={(e) => set({ password: e.target.value })} /></Field></div>
          </>)}
          <div className="sm:col-span-2"><Field label="E-mail do remetente (From)"><Input type="email" value={f.from} onChange={(e) => set({ from: e.target.value })} placeholder="backup@suaempresa.com.br" required /></Field></div>
          <Field label="Nome do remetente"><Input value={f.from_name} onChange={(e) => set({ from_name: e.target.value })} maxLength={100} /></Field>
          <Field label="Responder para (opcional)" hint="Reply-To"><Input type="email" value={f.reply_to} onChange={(e) => set({ reply_to: e.target.value })} placeholder="ti@suaempresa.com.br" /></Field>
        </div>
        {f.security !== 'none' && <label className="flex items-start gap-2 text-sm"><input type="checkbox" className="mt-1" checked={f.skip_verify} onChange={(e) => set({ skip_verify: e.target.checked })} /><span>Aceitar certificado não confiável <span className="text-muted">(servidor interno com certificado autoassinado)</span></span></label>}
        {f.security === 'none' && f.auth === 'login' && <div className="rounded-lg border border-danger/40 bg-danger/10 px-3 py-2 text-sm text-danger">Sem criptografia, a senha do SMTP trafega aberta na rede. Prefira STARTTLS ou SSL/TLS.</div>}
        {testBox}
        <Result r={res} />
        <ErrorBox message={err} />
        <div className="flex flex-wrap items-center gap-2">
          <Button disabled={busy !== ''}>{busy === 'save' ? 'Salvando…' : 'Salvar'}</Button>
          {v.configured && <Button type="button" variant="ghost" onClick={() => { setF(init()); setRes(null); setErr(''); setTested(false); setEditing(false) }} disabled={busy !== ''}>Cancelar</Button>}
        </div>
      </form>
    </Card>
  )
}

// ------------------------------------------------------------------ Telegram

type Row = TgRecipient & { key: string }

function TelegramBot({ v, reload }: { v: SendersView['telegram']; reload: () => void }) {
  const [token, setToken] = useState('')
  const [rows, setRows] = useState<Row[]>([])
  const [res, setRes] = useState<{ ok: boolean; text: string } | null>(null)
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')
  const [dirty, setDirty] = useState(false)
  const [editing, setEditing] = useState(!v.configured)
  const reset = () => { setRows(v.recipients.map((r) => ({ ...r, key: r.id }))); setDirty(false); setToken('') }
  useEffect(reset, [v]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { if (!v.configured) setEditing(true) }, [v.configured])
  const upd = (key: string, p: Partial<Row>) => { setRows(rows.map((r) => (r.key === key ? { ...r, ...p } : r))); setDirty(true); setRes(null) }
  async function save(e?: FormEvent) {
    e?.preventDefault(); setErr(''); setBusy('save')
    try {
      await api('PUT', '/api/notify/senders/telegram', { token, recipients: rows.map(({ id, name, chat_id }) => ({ id, name, chat_id })) })
      setRes({ ok: true, text: 'Bot e destinatários salvos.' }); setEditing(false); reload()
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  async function test(chat?: string, all?: boolean) {
    setErr(''); setRes(null); setBusy(chat ?? (all ? 'all' : 'token'))
    try {
      const r = await api<{ ok: boolean; bot?: string; error?: string; sent?: number }>('POST', '/api/notify/senders/telegram/test', { token, chat_id: chat ?? '', all: !!all })
      setRes(r.ok ? { ok: true, text: `Bot @${r.bot} respondeu${r.sent ? `; mensagem de teste enviada a ${r.sent} chat(s)` : ''}.` } : { ok: false, text: (r.bot ? `Bot @${r.bot}: ` : '') + (r.error ?? 'falhou') })
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  async function remove() {
    if (!(await confirmar({ title: 'Remover o bot do Telegram?', message: 'Os avisos pelo Telegram param de ser enviados. As listas de destinatários do Telegram ficam sem efeito.', confirmLabel: 'Remover', danger: true }))) return
    try { await api('DELETE', '/api/notify/senders/telegram'); reload() } catch (x) { setErr((x as ApiError).message) }
  }
  if (!editing) return (
    <Card>
      <div className="space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0">
            <h2 className="font-semibold">Bot do Telegram</h2>
            <p className="text-sm text-muted">Configurado. O token fica oculto; use <b>Editar</b> para trocar o token ou mudar os destinatários.</p>
          </div>
          <span className="rounded-full bg-ok/15 px-3 py-1 text-xs font-semibold text-ok">● Pronto para enviar</span>
        </div>
        <Summary rows={[['Token do bot', 'salvo (oculto)'], ['Destinatários', `${v.recipients.length}`]]} />
        {v.recipients.length > 0 && (
          <ul className="divide-y divide-border rounded-lg border border-border">
            {v.recipients.map((r) => (
              <li key={r.id} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-sm">
                <span className="min-w-0"><b>{r.name}</b> <span className="font-mono text-muted">{r.chat_id}</span></span>
                <Button type="button" variant="ghost" disabled={busy !== ''} onClick={() => test(r.chat_id)}>{busy === r.chat_id ? 'Enviando…' : 'Testar'}</Button>
              </li>
            ))}
          </ul>
        )}
        <Result r={res} />
        <ErrorBox message={err} />
        <div className="flex flex-wrap items-center gap-2">
          <Button type="button" onClick={() => { setRes(null); setEditing(true) }}>Editar</Button>
          <Button type="button" variant="ghost" onClick={() => test()} disabled={busy !== ''}>{busy === 'token' ? 'Testando…' : 'Testar o token'}</Button>
          {v.recipients.length > 1 && <Button type="button" variant="ghost" onClick={() => test(undefined, true)} disabled={busy !== ''}>{busy === 'all' ? 'Enviando…' : 'Testar todos'}</Button>}
          <Button type="button" variant="ghost" onClick={remove}>Remover</Button>
        </div>
      </div>
    </Card>
  )
  return (
    <Card>
      <form onSubmit={save} className="space-y-4">
        <div>
          <h2 className="font-semibold">Bot do Telegram</h2>
          <p className="max-w-3xl text-sm text-muted">Crie o bot com o <b>@BotFather</b> no Telegram e cole o token. Cada destinatário precisa mandar uma mensagem ao bot antes (ou, num grupo, adicionar o bot). Para descobrir o ID de alguém, peça que fale com o <b>@userinfobot</b>; grupos têm ID negativo (ex.: -1001234567890).</p>
        </div>
        <div className="flex flex-wrap items-end gap-2">
          <div className="min-w-0 flex-1 basis-64"><Field label="Token do bot" hint={v.has_token ? 'Token salvo. Deixe vazio para manter.' : 'Ex.: 123456789:AAH…'}><Input type="password" autoComplete="off" value={token} placeholder={v.has_token ? '••••••••' : ''} onChange={(e) => { setToken(e.target.value); setDirty(true); setRes(null) }} /></Field></div>
          <Button type="button" variant="ghost" onClick={() => test()} disabled={busy !== '' || (!token && !v.has_token)}>{busy === 'token' ? 'Testando…' : 'Testar o token'}</Button>
        </div>
        <div>
          <div className="mb-1.5 flex items-center justify-between gap-2">
            <span className="text-sm font-medium">Destinatários</span>
            <Button type="button" variant="ghost" onClick={() => { setRows([...rows, { key: Math.random().toString(36).slice(2), id: '', name: '', chat_id: '' }]); setDirty(true) }}>+ Destinatário</Button>
          </div>
          {rows.length === 0 ? <p className="rounded-lg border border-dashed border-border px-3 py-4 text-center text-sm text-muted">Nenhum destinatário. Adicione pessoas ou grupos que vão receber os avisos.</p> : (
            <ul className="space-y-2">
              {rows.map((r) => (
                <li key={r.key} className="grid gap-2 rounded-lg border border-border p-2 sm:grid-cols-[1fr_1fr_auto] sm:items-center">
                  <Input aria-label="Nome do destinatário" placeholder="Nome (ex.: Henrique, Grupo TI)" value={r.name} maxLength={60} onChange={(e) => upd(r.key, { name: e.target.value })} required />
                  <Input aria-label="ID do chat" className="font-mono" placeholder="ID (ex.: 87646403 ou -100123…)" value={r.chat_id} onChange={(e) => upd(r.key, { chat_id: e.target.value })} required />
                  <div className="flex justify-end gap-1">
                    <Button type="button" variant="ghost" disabled={busy !== '' || !r.chat_id.trim() || (!token && !v.has_token)} onClick={() => test(r.chat_id.trim())}>{busy === r.chat_id.trim() ? 'Enviando…' : 'Testar'}</Button>
                    <IconButton icon="excluir" tone="danger" label={`Remover ${r.name || 'destinatário'}`} onClick={() => { setRows(rows.filter((x) => x.key !== r.key)); setDirty(true) }} />
                  </div>
                </li>
              ))}
            </ul>
          )}
        </div>
        <Result r={res} />
        <ErrorBox message={err} />
        <div className="flex flex-wrap items-center gap-2">
          <Button disabled={busy !== '' || (!dirty && v.configured)}>{busy === 'save' ? 'Salvando…' : 'Salvar'}</Button>
          {v.configured && rows.length > 0 && <Button type="button" variant="ghost" disabled={busy !== '' || dirty} onClick={() => test(undefined, true)} title={dirty ? 'Salve antes de testar todos' : ''}>{busy === 'all' ? 'Enviando…' : 'Testar todos'}</Button>}
          {v.configured && <Button type="button" variant="ghost" onClick={() => { reset(); setRes(null); setErr(''); setEditing(false) }} disabled={busy !== ''}>Cancelar</Button>}
          {dirty && <span className="text-xs text-accent">Alterações não salvas</span>}
        </div>
      </form>
    </Card>
  )
}
