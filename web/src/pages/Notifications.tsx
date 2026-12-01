import { FormEvent, useCallback, useEffect, useState } from 'react'
import { Channel, NotifLog, api, ApiError, fmtDate } from '../api'
import { Actions, Badge, Button, Card, ErrorBox, Field, IconButton, Input, Modal, Tabs } from '../ui'
import { confirmar } from '../Dialogs'
import Senders, { SendersView } from './Senders'
import Strategy from './Strategy'

type Tab = 'remetentes' | 'canais' | 'estrategia' | 'historico'

export default function Notifications() {
  const [tab, setTab] = useState<Tab>('remetentes')
  const [senders, setSenders] = useState<SendersView | null>(null)
  const [channels, setChannels] = useState<Channel[]>([])
  const [log, setLog] = useState<NotifLog[]>([])
  const [err, setErr] = useState('')
  const [info, setInfo] = useState('')

  const load = useCallback(() => {
    api<{ channels: Channel[] }>('GET', '/api/notifications/channels').then((r) => setChannels(r.channels)).catch((x) => setErr((x as ApiError).message))
    api<{ notifications: NotifLog[] }>('GET', '/api/notifications/log?limit=100').then((r) => setLog(r.notifications)).catch(() => {})
  }, [])
  useEffect(() => { load(); const t = setInterval(load, 15000); return () => clearInterval(t) }, [load])
  // os remetentes não entram na atualização automática: ela apagaria o que a pessoa está digitando nos formulários
  const loadSenders = useCallback(() => { api<SendersView>('GET', '/api/notify/senders').then(setSenders).catch((x) => setErr((x as ApiError).message)) }, [])
  useEffect(() => { loadSenders() }, [loadSenders])
  async function act(fn: () => Promise<unknown>, ok?: string) {
    try { await fn(); setErr(''); if (ok) setInfo(ok); load() } catch (x) { setInfo(''); setErr((x as ApiError).message) }
  }

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-semibold">Notificações e relatórios</h1>
        <p className="text-sm text-muted">Quem envia (remetentes), para quem (destinatários) e como avisar sobre os backups (estratégia): a cada job, resumo consolidado e agente offline.</p>
      </div>
      <ErrorBox message={err} />
      {info && <div className="rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-sm text-ok">{info}</div>}
      <Tabs label="Seções de notificações" value={tab} onChange={setTab} items={[['remetentes', 'Remetentes'], ['canais', 'Destinatários'], ['estrategia', 'Estratégia'], ['historico', 'Histórico de envios']]} />
      {tab === 'remetentes' && (senders ? <Senders view={senders} reload={loadSenders} /> : <p className="text-sm text-muted">Carregando…</p>)}
      {tab === 'canais' && <Channels channels={channels} senders={senders} act={act} reload={load} setErr={setErr} setInfo={setInfo} />}
      {tab === 'estrategia' && <Strategy channels={channels} />}
      {tab === 'historico' && <History log={log} />}
      <p className="text-xs text-muted">O endereço usado no link “Ver o log completo” das mensagens fica em <a className="text-primary hover:underline" href="#/sistema">Sistema</a>.</p>
    </div>
  )
}

function Channels({ channels, senders, act, reload, setErr, setInfo }: { channels: Channel[]; senders: SendersView | null; act: (f: () => Promise<unknown>, ok?: string) => void; reload: () => void; setErr: (s: string) => void; setInfo: (s: string) => void }) {
  const [edit, setEdit] = useState<Channel | 'new' | null>(null)
  const [testing, setTesting] = useState(0)
  const recName = (id: string) => senders?.telegram.recipients.find((r) => r.id === id)?.name ?? 'destinatário removido'
  async function test(c: Channel) {
    setTesting(c.id); setErr(''); setInfo('')
    try {
      const r = await api<{ ok: boolean; error?: string }>('POST', `/api/notifications/channels/${c.id}/test`)
      if (r.ok) setInfo(`Teste enviado para "${c.name}". Confira a caixa de entrada/o Telegram (vai um relatório de exemplo com PDF).`); else setErr(r.error ?? 'Falha no teste')
    } catch (x) { setErr((x as ApiError).message) } finally { setTesting(0) }
  }
  const noSender = senders && !senders.mail.configured && !senders.telegram.configured
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-2xl text-sm text-muted">Listas de quem recebe os avisos: e-mails ou destinatários do bot do Telegram. Os servidores de envio ficam em <b>Remetentes</b>.</p>
        <Button onClick={() => setEdit('new')} disabled={!!noSender} title={noSender ? 'Configure um remetente primeiro' : ''}>+ Nova lista</Button>
      </div>
      <div className="grid gap-4 md:grid-cols-2">
        {channels.length === 0 && <Card className="md:col-span-2"><p className="text-center text-muted">{noSender ? 'Configure o e-mail ou o bot do Telegram em Remetentes e depois crie as listas.' : 'Nenhuma lista ainda. Crie uma lista de e-mails ou de destinatários do Telegram.'}</p></Card>}
        {channels.map((c) => (
          <Card key={c.id}>
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0">
                <div className="font-semibold">{c.type === 'email' ? '✉️' : '✈️'} {c.name}</div>
                <div className="break-words text-sm text-muted">
                  {c.type === 'email' ? (c.email?.to ?? []).join(', ') : c.telegram?.own_bot ? `${c.telegram.chat_ids?.length ?? 0} chat(s), com um bot próprio` : (c.telegram?.recipients ?? []).map(recName).join(', ')}
                </div>
                {(c.email?.own_server || c.telegram?.own_bot) && <div className="mt-1 text-xs text-accent">Usa um {c.email?.own_server ? `servidor SMTP próprio (${c.email.own_server})` : 'bot próprio'}, de antes dos remetentes. Edite a lista para passar a usar o remetente central.</div>}
              </div>
              {c.enabled ? <Badge tone="ok">Ativa</Badge> : <Badge tone="off">Desativada</Badge>}
            </div>
            <div className="mt-3 flex items-center justify-between gap-2 text-sm">
              <span className="text-muted">{testing === c.id ? 'Enviando o teste…' : ''}</span>
              <Actions>
                <IconButton icon="enviar" label="Enviar teste" disabled={testing === c.id} onClick={() => test(c)} />
                <IconButton icon="editar" label="Editar" onClick={() => setEdit(c)} />
                <IconButton icon="ligar" label={c.enabled ? 'Desativar' : 'Ativar'} onClick={() => act(() => api('PATCH', `/api/notifications/channels/${c.id}`, { enabled: !c.enabled }))} />
                <IconButton icon="excluir" tone="danger" label="Excluir" onClick={async () => await confirmar({ title: `Excluir a lista "${c.name}"?`, message: 'A estratégia e os jobs que a usam deixam de enviar para ela.', danger: true }) && act(() => api('DELETE', `/api/notifications/channels/${c.id}`))} />
              </Actions>
            </div>
          </Card>
        ))}
      </div>
      {edit && <Modal title={edit === 'new' ? 'Nova lista de destinatários' : `Editar "${edit.name}"`} onClose={() => setEdit(null)}><ChannelForm ch={edit === 'new' ? null : edit} senders={senders} onDone={() => { setEdit(null); reload() }} /></Modal>}
    </div>
  )
}

function ChannelForm({ ch, senders, onDone }: { ch: Channel | null; senders: SendersView | null; onDone: () => void }) {
  const canMail = !!senders?.mail.configured, canTg = !!senders?.telegram.configured
  const [type, setType] = useState<'email' | 'telegram'>(ch?.type ?? (canMail || !canTg ? 'email' : 'telegram'))
  const [name, setName] = useState(ch?.name ?? '')
  const [to, setTo] = useState((ch?.email?.to ?? []).join('\n'))
  const [recs, setRecs] = useState<string[]>(ch?.telegram?.recipients ?? [])
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const lines = (s: string) => s.split(/[\n,;]+/).map((x) => x.trim()).filter(Boolean)
  async function submit(e: FormEvent) {
    e.preventDefault(); setErr(''); setBusy(true)
    const body: Record<string, unknown> = { name, type }
    if (type === 'email') body.email = { to: lines(to) }
    else body.telegram = { recipients: recs }
    try { ch ? await api('PATCH', `/api/notifications/channels/${ch.id}`, body) : await api('POST', '/api/notifications/channels', body); onDone() }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }
  const sel = 'w-full rounded-lg border border-border bg-surface px-3 py-2'
  const bot = senders?.telegram.recipients ?? []
  return (
    <form onSubmit={submit} className="space-y-3 text-sm">
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="Nome da lista"><Input autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="Ex.: Equipe de TI" required /></Field>
        <Field label="Tipo"><select className={sel} value={type} disabled={!!ch} onChange={(e) => setType(e.target.value as 'email' | 'telegram')}>
          <option value="email" disabled={!canMail}>E-mail{canMail ? '' : ' (configure o remetente)'}</option>
          <option value="telegram" disabled={!canTg}>Telegram{canTg ? '' : ' (configure o bot)'}</option>
        </select></Field>
      </div>
      {type === 'email' ? (
        <Field label="E-mails" hint="Um por linha (ou separados por vírgula)."><textarea className={`${sel} font-mono text-xs`} rows={4} value={to} onChange={(e) => setTo(e.target.value)} placeholder={'ti@suaempresa.com.br\ngerente@suaempresa.com.br'} required /></Field>
      ) : (
        <fieldset>
          <legend className="mb-1.5 font-medium">Destinatários do bot</legend>
          {bot.length === 0 ? <p className="text-muted">O bot ainda não tem destinatários: cadastre-os em Remetentes.</p> : (
            <div className="space-y-1.5">
              {bot.map((r) => (
                <label key={r.id} className="flex items-center gap-2 rounded-lg border border-border px-3 py-2">
                  <input type="checkbox" checked={recs.includes(r.id)} onChange={(e) => setRecs(e.target.checked ? [...recs, r.id] : recs.filter((x) => x !== r.id))} />
                  <span className="min-w-0 flex-1 truncate">{r.name}</span><span className="font-mono text-xs text-muted">{r.chat_id}</span>
                </label>
              ))}
            </div>
          )}
        </fieldset>
      )}
      <ErrorBox message={err} />
      <Button disabled={busy}>{ch ? 'Salvar alterações' : 'Criar lista'}</Button>
    </form>
  )
}

function History({ log }: { log: NotifLog[] }) {
  const tone = (s: string) => (s === 'sent' ? 'ok' : s === 'failed' ? 'danger' : 'warn') as 'ok' | 'danger' | 'warn'
  const label: Record<string, string> = { sent: 'Enviado', failed: 'Falhou', pending: 'Pendente' }
  return (
    <Card className="tabela-cards-caixa overflow-x-auto p-0">
      <table className="tabela-cards w-full text-sm">
        <thead className="border-b border-border text-left text-muted"><tr><th className="p-3">Quando</th><th className="p-3">Regra / canal</th><th className="p-3">Assunto</th><th className="p-3">Estado</th></tr></thead>
        <tbody>
          {log.length === 0 && <tr><td colSpan={4} className="p-6 text-center text-muted">Nenhum envio ainda.</td></tr>}
          {log.map((n) => (
            <tr key={n.id} className="border-b border-border align-top last:border-0">
              <td className="p-3 whitespace-nowrap text-muted">{fmtDate(n.sent_at ?? n.created_at)}</td>
              <td className="p-3">{n.rule_name || '—'}<div className="text-xs text-muted">{n.channel_name || '—'}</div></td>
              <td data-card="full" className="p-3">{n.subject || <span className="text-muted">aguardando envio</span>}</td>
              <td className="p-3"><Badge tone={tone(n.status)}>{label[n.status] ?? n.status}</Badge>{n.attempts > 1 && <span className="ml-1 text-xs text-muted">{n.attempts} tentativas</span>}{n.error && <div className="mt-1 max-w-xs text-xs text-danger">{n.error}</div>}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </Card>
  )
}
