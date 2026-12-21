import { FormEvent, useEffect, useState } from 'react'
import QRCode from 'qrcode'
import { User, api, ApiError, flags, fmtDate, userName } from '../api'
import NameForm from '../NameForm'
import Avatar from '../Avatar'
import { confirmar } from '../Dialogs'
import { Badge, Button, Card, CopyBox, ErrorBox, Field, IconButton, Input } from '../ui'

export default function Account({ me, recoveryLeft, reload }: { me: User; recoveryLeft: number; reload: () => void }) {
  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-semibold">Minha conta</h1>
        <p className="text-sm text-muted">{userName(me)}{me.display_name && <> · <span className="font-mono">{me.username}</span></>}</p>
      </div>
      {flags.needs2FA && !me.totp_enabled && <div className="rounded-lg border border-accent/60 bg-accent/10 px-3 py-2 text-sm"><b>A política de segurança exige a verificação em duas etapas.</b> Ative o 2FA abaixo para continuar usando o sistema.</div>}
      <Photo me={me} reload={reload} />
      {me.source === 'ad' || me.source === 'oidc' ? (
        <Card>
          <h2 className="mb-1 font-semibold">Seus dados e senha</h2>
          {me.source === 'ad'
            ? <p className="text-sm text-muted">Você entra pelo Active Directory com <b className="font-mono">{me.username}</b>. Nome, e-mail, perfil e senha vêm do AD e são atualizados a cada login: para trocar a senha, use o Windows (Ctrl+Alt+Del) ou fale com o suporte de TI.</p>
            : <p className="text-sm text-muted">Você entra pelo login da empresa (OAuth / OpenID Connect) como <b className="font-mono">{me.username}</b>. Nome, e-mail e perfil vêm do provedor (o nome e o e-mail que ele não mandar vêm do AD, se a conexão estiver configurada) e são atualizados a cada login; a senha é a do provedor, nunca do Coruja.</p>}
          {me.email && <p className="mt-2 text-sm">E-mail: <b>{me.email}</b></p>}
        </Card>
      ) : (<>
        <Card>
          <h2 className="mb-1 font-semibold">Seus dados</h2>
          <p className="mb-3 text-sm text-muted">Aparece no menu lateral e na lista de usuários. Seu usuário de acesso continua <b className="font-mono">{me.username}</b>.</p>
          <NameForm user={me} url="/api/me" onDone={reload} />
          <Email me={me} reload={reload} />
        </Card>
        <Password />
      </>)}
      <TwoFA me={me} recoveryLeft={recoveryLeft} reload={() => { flags.needs2FA = false; reload() }} />
      <Sessions />
    </div>
  )
}

function Photo({ me, reload }: { me: User; reload: () => void }) {
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  async function send(e: React.ChangeEvent<HTMLInputElement>) {
    const f = e.target.files?.[0]; e.target.value = ''
    if (!f) return
    setErr(''); setBusy(true)
    try {
      const res = await fetch('/api/me/avatar', { method: 'POST', headers: { 'X-Coruja-CSRF': '1', 'Content-Type': f.type || 'application/octet-stream' }, body: f })
      if (!res.ok) throw new ApiError(res.status, (await res.json().catch(() => ({}))).error ?? 'Falha ao enviar a foto')
      reload()
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  async function drop() {
    if (!(await confirmar({ title: 'Remover a foto?', message: 'No lugar dela aparece a inicial do seu nome.', confirmLabel: 'Remover', danger: true }))) return
    try { await api('DELETE', '/api/me/avatar'); reload() } catch (x) { setErr((x as ApiError).message) }
  }
  return (
    <Card>
      <h2 className="mb-3 font-semibold">Foto</h2>
      <div className="flex flex-wrap items-center gap-5">
        <Avatar user={me} size={80} />
        <div className="space-y-2 text-sm">
          <div className="flex items-center gap-1">
            <label className={`inline-flex cursor-pointer items-center rounded-lg border border-border bg-surface px-3.5 py-2 font-medium hover:bg-bg ${busy ? 'opacity-60' : ''}`}>
              {busy ? 'Enviando…' : me.avatar_version ? 'Trocar foto' : 'Enviar foto'}
              <input type="file" accept="image/png,image/jpeg,image/gif,image/webp" className="sr-only" onChange={send} disabled={busy} />
            </label>
            {me.avatar_version && <IconButton icon="excluir" tone="danger" label="Remover a foto" onClick={drop} />}
          </div>
          <p className="text-xs text-muted">PNG, JPEG, GIF ou WebP, até 2 MB. A foto é recortada no centro e reduzida automaticamente.</p>
        </div>
      </div>
      {err && <div className="mt-3"><ErrorBox message={err} /></div>}
    </Card>
  )
}

function Password() {
  const [f, setF] = useState({ current: '', next: '', confirm: '' })
  const [msg, setMsg] = useState(''); const [err, setErr] = useState('')
  async function submit(e: FormEvent) {
    e.preventDefault(); setErr(''); setMsg('')
    if (f.next !== f.confirm) return setErr('As senhas não conferem.')
    try { await api('POST', '/api/me/password', { current: f.current, new: f.next }); setMsg('Senha alterada. As outras sessões foram encerradas.'); setF({ current: '', next: '', confirm: '' }) }
    catch (x) { setErr((x as ApiError).message) }
  }
  return (
    <Card>
      <h2 className="mb-3 font-semibold">Alterar senha</h2>
      <form onSubmit={submit} className="grid max-w-md gap-3">
        <Field label="Senha atual"><Input type="password" autoComplete="current-password" value={f.current} onChange={(e) => setF({ ...f, current: e.target.value })} required /></Field>
        <Field label="Nova senha" hint="Mínimo de 10 caracteres"><Input type="password" autoComplete="new-password" value={f.next} onChange={(e) => setF({ ...f, next: e.target.value })} required /></Field>
        <Field label="Confirme a nova senha"><Input type="password" autoComplete="new-password" value={f.confirm} onChange={(e) => setF({ ...f, confirm: e.target.value })} required /></Field>
        <ErrorBox message={err} />
        {msg && <div className="rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-sm text-ok">{msg}</div>}
        <Button className="w-fit">Alterar senha</Button>
      </form>
    </Card>
  )
}

type MfaOptions = { enabled: boolean; method: 'totp' | 'email'; email: string; email_available: boolean; email_editable: boolean }

function TwoFA({ me, recoveryLeft, reload }: { me: User; recoveryLeft: number; reload: () => void }) {
  const [opts, setOpts] = useState<MfaOptions | null>(null)
  const [mode, setMode] = useState<'' | 'totp' | 'email'>('')
  const [setup, setSetup] = useState<{ secret: string; uri: string } | null>(null)
  const [qr, setQr] = useState('')
  const [code, setCode] = useState('')
  const [email, setEmail] = useState('')
  const [sentTo, setSentTo] = useState('')
  const [codes, setCodes] = useState<string[] | null>(null)
  const [pw, setPw] = useState('')
  const [err, setErr] = useState('')
  const [info, setInfo] = useState('')
  const [off, setOff] = useState(false)
  const [busy, setBusy] = useState(false)
  const loadOpts = () => api<MfaOptions>('GET', '/api/me/2fa/options').then((o) => { setOpts(o); setEmail(o.email) }).catch((x) => setErr((x as ApiError).message))
  useEffect(() => { loadOpts() }, [me.totp_enabled]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { if (setup) QRCode.toDataURL(setup.uri, { margin: 1, width: 192 }).then(setQr) }, [setup])
  const reset = () => { setMode(''); setSetup(null); setCode(''); setSentTo(''); setErr(''); setInfo('') }

  async function beginTotp() { reset(); setMode('totp'); try { setSetup(await api('POST', '/api/me/2fa/begin')) } catch (x) { setErr((x as ApiError).message) } }
  async function enableTotp(e: FormEvent) {
    e.preventDefault(); setErr('')
    try { const r = await api<{ recovery_codes: string[] }>('POST', '/api/me/2fa/enable', { code }); setCodes(r.recovery_codes); reset(); reload() }
    catch (x) { setErr((x as ApiError).message) }
  }
  async function sendCode(purpose: 'enable' | 'disable') {
    setErr(''); setInfo(''); setBusy(true)
    try { const r = await api<{ email_hint: string }>('POST', '/api/me/2fa/email/code', { purpose, email: purpose === 'enable' ? email : '' }); setSentTo(r.email_hint); setInfo(`Código enviado para ${r.email_hint}. Ele vale por 10 minutos.`) }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  async function enableEmail(e: FormEvent) {
    e.preventDefault(); setErr('')
    try { const r = await api<{ recovery_codes: string[] }>('POST', '/api/me/2fa/email/enable', { code }); setCodes(r.recovery_codes); reset(); reload() }
    catch (x) { setErr((x as ApiError).message) }
  }
  async function disable(e: FormEvent) {
    e.preventDefault(); setErr('')
    try { await api('POST', '/api/me/2fa/disable', { password: pw, code }); setOff(false); setPw(''); reset(); reload() } catch (x) { setErr((x as ApiError).message) }
  }
  const viaEmail = me.totp_enabled && me.mfa_method === 'email'
  const choice = 'rounded-xl border p-4 text-left transition disabled:cursor-not-allowed disabled:opacity-60'

  return (
    <Card>
      <div className="mb-2 flex flex-wrap items-center gap-2"><h2 className="font-semibold">Verificação em duas etapas (2FA)</h2>{me.totp_enabled ? <Badge tone="ok">Ativa · {viaEmail ? 'por e-mail' : 'aplicativo'}</Badge> : <Badge tone="off">Desligada</Badge>}</div>
      <p className="mb-3 text-sm text-muted">Além da senha, um código de 6 dígitos a cada login: do aplicativo autenticador (Google Authenticator, Authy, 1Password…) ou enviado por e-mail. Recomendado para administradores.</p>
      <ErrorBox message={err} />
      {info && <div className="mb-3 rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-sm text-ok">{info}</div>}

      {codes && (
        <div className="my-3 space-y-2 rounded-lg border border-accent/50 bg-accent/10 p-3 text-sm">
          <b>Códigos de recuperação</b> — guarde em local seguro. Cada um funciona uma vez e eles não serão mostrados de novo. Servem se você perder o aplicativo ou o e-mail não chegar.
          <CopyBox text={codes.join('\n')} />
        </div>
      )}

      {!me.totp_enabled && !mode && opts && (
        <div role="radiogroup" aria-label="Método do 2FA" className="grid max-w-2xl gap-3 sm:grid-cols-2">
          <button type="button" className={`${choice} border-border hover:border-primary/60`} onClick={beginTotp}>
            <b className="block text-sm">Aplicativo autenticador</b><span className="mt-0.5 block text-xs text-muted">Funciona sem internet no celular. O mais seguro.</span>
          </button>
          <button type="button" className={`${choice} border-border hover:border-primary/60`} disabled={!opts.email_available} onClick={() => { reset(); setMode('email') }}>
            <b className="block text-sm">Código por e-mail</b><span className="mt-0.5 block text-xs text-muted">{opts.email_available ? 'O código chega no seu e-mail a cada login.' : 'Disponível quando o administrador configurar o envio de e-mail (Notificações › Remetentes).'}</span>
          </button>
        </div>
      )}

      {mode === 'totp' && setup && (
        <form onSubmit={enableTotp} className="grid max-w-md gap-3 text-sm">
          <p>1. Escaneie o QR code no aplicativo (ou digite a chave manualmente).</p>
          {qr && <img src={qr} alt="QR code do 2FA" width={192} height={192} className="rounded-lg border border-border bg-white p-1" />}
          <code className="break-all rounded bg-bg px-2 py-1 text-xs">{setup.secret}</code>
          <Field label="2. Digite o código de 6 dígitos"><Input inputMode="numeric" autoComplete="one-time-code" maxLength={6} value={code} onChange={(e) => setCode(e.target.value)} required /></Field>
          <div className="flex gap-2"><Button>Confirmar e ativar</Button><Button type="button" variant="ghost" onClick={reset}>Cancelar</Button></div>
        </form>
      )}
      {mode === 'email' && opts && (
        <form onSubmit={enableEmail} className="grid max-w-md gap-3 text-sm">
          <Field label="1. Seu e-mail" hint={opts.email_editable ? 'O código de cada login vai para ele. Confirmamos com um código agora.' : 'Vem do Active Directory.'}>
            <div className="flex gap-2">
              <Input type="email" value={email} readOnly={!opts.email_editable} onChange={(e) => { setEmail(e.target.value); setSentTo('') }} placeholder="voce@suaempresa.com.br" required />
              <Button type="button" variant="ghost" className="whitespace-nowrap" disabled={busy || !email.trim()} onClick={() => sendCode('enable')}>{busy ? 'Enviando…' : sentTo ? 'Reenviar' : 'Enviar código'}</Button>
            </div>
          </Field>
          {!opts.email_editable && !email && <p className="text-danger">Sua conta do AD não tem e-mail cadastrado: peça ao suporte de TI para preencher o e-mail no AD, ou use o aplicativo autenticador.</p>}
          {sentTo && <Field label="2. Digite o código que chegou"><Input inputMode="numeric" autoComplete="one-time-code" maxLength={6} value={code} onChange={(e) => setCode(e.target.value)} required /></Field>}
          <div className="flex gap-2">{sentTo && <Button>Confirmar e ativar</Button>}<Button type="button" variant="ghost" onClick={reset}>Cancelar</Button></div>
        </form>
      )}
      {me.totp_enabled && !off && (
        <div className="flex flex-wrap items-center gap-4 text-sm">
          <span className="text-muted">{viaEmail && `Códigos enviados para ${me.email}. `}{recoveryLeft} código(s) de recuperação restante(s)</span>
          <Button variant="ghost" onClick={() => { reset(); setOff(true) }}>Desativar 2FA</Button>
        </div>
      )}
      {me.totp_enabled && !off && <TrustedDevices />}
      {off && (
        <form onSubmit={disable} className="grid max-w-md gap-3">
          {me.source !== 'oidc' && <Field label={me.source === 'ad' ? 'Senha do Windows (AD)' : 'Senha'}><Input type="password" value={pw} onChange={(e) => setPw(e.target.value)} required /></Field>}
          <Field label={viaEmail ? 'Código enviado por e-mail (ou de recuperação)' : 'Código do aplicativo (ou de recuperação)'}>
            <div className="flex gap-2">
              <Input value={code} onChange={(e) => setCode(e.target.value)} required />
              {viaEmail && <Button type="button" variant="ghost" className="whitespace-nowrap" disabled={busy} onClick={() => sendCode('disable')}>{busy ? 'Enviando…' : 'Enviar código'}</Button>}
            </div>
          </Field>
          <div className="flex gap-2"><Button variant="danger">Desativar</Button><Button type="button" variant="ghost" onClick={() => setOff(false)}>Cancelar</Button></div>
        </form>
      )}
    </Card>
  )
}

/** E-mail do usuário local (o do AD vem do AD). */
function Email({ me, reload }: { me: User; reload: () => void }) {
  const [v, setV] = useState(me.email ?? '')
  const [err, setErr] = useState('')
  const [ok, setOk] = useState(false)
  const locked = me.totp_enabled && me.mfa_method === 'email'
  async function save(e: FormEvent) {
    e.preventDefault(); setErr(''); setOk(false)
    try { await api('PUT', '/api/me/email', { email: v }); setOk(true); reload() } catch (x) { setErr((x as ApiError).message) }
  }
  return (
    <form onSubmit={save} className="mt-4 grid max-w-md gap-2 border-t border-border pt-4">
      <Field label="E-mail" hint={locked ? 'Os códigos do 2FA vão para ele: desative a verificação por e-mail para trocar.' : 'Usado na verificação em duas etapas por e-mail.'}>
        <div className="flex gap-2"><Input type="email" value={v} disabled={locked} onChange={(e) => { setV(e.target.value); setOk(false) }} placeholder="voce@suaempresa.com.br" /><Button variant="ghost" disabled={locked || v === (me.email ?? '')}>Salvar</Button></div>
      </Field>
      <ErrorBox message={err} />
      {ok && <p className="text-sm text-ok">E-mail salvo.</p>}
    </form>
  )
}

type Sess = { id: string; created_at: string; last_seen_at: string; ip: string; user_agent: string; current: boolean }

function Sessions() {
  const [list, setList] = useState<Sess[]>([])
  const [err, setErr] = useState('')
  const load = () => api<{ sessions: Sess[] }>('GET', '/api/me/sessions').then((r) => setList(r.sessions)).catch((x) => setErr((x as ApiError).message))
  useEffect(() => { load() }, [])
  const act = (fn: () => Promise<unknown>) => fn().then(() => { setErr(''); load() }).catch((x) => setErr((x as ApiError).message))
  return (
    <Card>
      <div className="mb-2 flex items-center justify-between"><h2 className="font-semibold">Sessões ativas</h2>
        {list.length > 1 && <Button variant="ghost" onClick={() => act(() => api('POST', '/api/me/sessions/revoke-others'))}>Encerrar as outras</Button>}</div>
      <ErrorBox message={err} />
      <ul className="divide-y divide-border text-sm">
        {list.map((s) => (
          <li key={s.id} className="flex flex-wrap items-center justify-between gap-2 py-2">
            <span><b>{s.ip}</b> {s.current && <Badge tone="ok">esta sessão</Badge>}<div className="max-w-md truncate text-xs text-muted">{s.user_agent} · último uso {fmtDate(s.last_seen_at)}</div></span>
            {!s.current && <IconButton icon="sair" tone="danger" label="Encerrar a sessão" onClick={() => act(() => api('DELETE', `/api/me/sessions/${s.id}`))} />}
          </li>
        ))}
      </ul>
    </Card>
  )
}

/** Dispositivos confiáveis do 2FA (0.0.89): onde o código não é pedido por 30 dias; esquecer todos volta a pedir. */
function TrustedDevices() {
  const [d, setD] = useState<{ count: number; this_browser: boolean; days: number } | null>(null)
  const [err, setErr] = useState('')
  const load = () => { api<{ count: number; this_browser: boolean; days: number }>('GET', '/api/me/trusted-devices').then(setD).catch((x) => setErr((x as ApiError).message)) }
  useEffect(load, [])
  if (!d) return err ? <ErrorBox message={err} /> : null
  return (
    <div className="mt-4 flex flex-wrap items-center gap-3 border-t border-border pt-4 text-sm">
      <span className="min-w-0 flex-1 text-muted">
        <b className="text-text">Dispositivos confiáveis:</b>{' '}
        {d.count === 0 ? <>nenhum. Ao digitar o código no login, marque <i>Confiar neste dispositivo por {d.days} dias</i> para não precisar dele toda vez.</>
          : <>{d.count} navegador(es) sem pedir o código por até {d.days} dias{d.this_browser ? ', incluindo este' : ''}. Trocar a senha ou mexer no 2FA esquece todos.</>}
      </span>
      {d.count > 0 && <Button variant="ghost" onClick={async () => {
        if (!(await confirmar({ title: 'Esquecer os dispositivos confiáveis?', message: 'O próximo login em qualquer navegador, inclusive neste, volta a pedir o código.', confirmLabel: 'Esquecer todos' }))) return
        try { await api('DELETE', '/api/me/trusted-devices'); load() } catch (x) { setErr((x as ApiError).message) }
      }}>Esquecer todos</Button>}
      <ErrorBox message={err} />
    </div>
  )
}
