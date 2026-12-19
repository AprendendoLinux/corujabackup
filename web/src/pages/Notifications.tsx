import { FormEvent, useCallback, useEffect, useState } from 'react'
import { Agent, Channel, NotifLog, api, ApiError, fmtDate } from '../api'
import { LinkRows, LinksView, emptyChoice, eventsText, linksToSave, resolve } from './AgentLinks'
import { Actions, Badge, Button, Card, ErrorBox, Field, IconButton, Input, Modal, Tabs } from '../ui'
import { confirmar } from '../Dialogs'
import Senders, { SenderItem, SendersView, senderLabel } from './Senders'
import Strategy from './Strategy'

type Tab = 'remetentes' | 'canais' | 'estrategia' | 'historico'

export default function Notifications() {
  const [tab, setTab] = useState<Tab>('remetentes')
  const [senders, setSenders] = useState<SendersView | null>(null)
  const [channels, setChannels] = useState<Channel[]>([])
  const [log, setLog] = useState<NotifLog[]>([])
  const [agents, setAgents] = useState<Agent[]>([])
  const [links, setLinks] = useState<LinksView>({ links: [], strategy_events: [] })
  const [err, setErr] = useState('')
  const [info, setInfo] = useState('')

  const load = useCallback(() => {
    api<{ channels: Channel[] }>('GET', '/api/notifications/channels').then((r) => setChannels(r.channels)).catch((x) => setErr((x as ApiError).message))
    api<{ notifications: NotifLog[] }>('GET', '/api/notifications/log?limit=100').then((r) => setLog(r.notifications)).catch(() => {})
    api<{ agents: Agent[] }>('GET', '/api/agents').then((r) => setAgents(r.agents)).catch(() => {})
    api<LinksView>('GET', '/api/agents/notify').then(setLinks).catch(() => {})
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
      {tab === 'canais' && <Channels channels={channels} senders={senders} agents={agents} links={links} act={act} reload={load} setErr={setErr} setInfo={setInfo} />}
      {tab === 'estrategia' && <Strategy channels={channels} />}
      {tab === 'historico' && <History log={log} />}
      <p className="text-xs text-muted">O endereço usado no link “Ver o log completo” das mensagens fica em <a className="text-primary hover:underline" href="#/sistema">Sistema</a>.</p>
    </div>
  )
}

function Channels({ channels, senders, agents, links, act, reload, setErr, setInfo }: { channels: Channel[]; senders: SendersView | null; agents: Agent[]; links: LinksView; act: (f: () => Promise<unknown>, ok?: string) => void; reload: () => void; setErr: (s: string) => void; setInfo: (s: string) => void }) {
  const [edit, setEdit] = useState<Channel | 'new' | null>(null)
  const [testing, setTesting] = useState(0)
  async function test(c: Channel) {
    setTesting(c.id); setErr(''); setInfo('')
    try {
      const r = await api<{ ok: boolean; error?: string }>('POST', `/api/notifications/channels/${c.id}/test`)
      if (r.ok) setInfo(`Teste enviado para "${c.name}". Confira o e-mail e/ou o Telegram (vai um relatório de exemplo; no e-mail, com PDF).`); else setErr(r.error ?? 'Falha no teste')
    } catch (x) { setErr((x as ApiError).message) } finally { setTesting(0) }
  }
  const noSender = senders && senders.mail_senders.length === 0 && senders.telegram_senders.length === 0
  // nome do remetente escolhido, só quando há mais de um do tipo (com um só, não há o que mostrar)
  const via = (list: SenderItem[] | undefined, id: number) => list && list.length > 1 ? <span className="whitespace-nowrap text-xs"> · por {senderLabel(list, id)}</span> : null
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-2xl text-sm text-muted">Quem recebe os avisos: pessoas, equipes ou grupos, cada um com os <b>e-mails</b> e/ou os <b>IDs do Telegram</b> dele. Depois, escolha os destinatários na <b>Estratégia</b>, no job ou no agente. Quem envia (SMTP e bot) fica em <b>Remetentes</b>.</p>
        <Button onClick={() => setEdit('new')}>+ Novo destinatário</Button>
      </div>
      {noSender && <div className="rounded-lg border border-accent/40 bg-accent/10 px-3 py-2 text-sm">Nenhum remetente configurado ainda: os destinatários só recebem depois que o e-mail (SMTP) e/ou o bot do Telegram forem configurados em <b>Remetentes</b>.</div>}
      <div className="grid gap-4 md:grid-cols-2">
        {channels.length === 0 && <Card className="md:col-span-2"><p className="text-center text-muted">Nenhum destinatário ainda. Cadastre quem vai receber os avisos, com e-mail e/ou Telegram.</p></Card>}
        {channels.map((c) => (
          <Card key={c.id}>
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0 space-y-1">
                <div className="font-semibold">{c.name}</div>
                {c.emails.length > 0 && <div className="flex gap-1.5 text-sm text-muted"><span aria-label="E-mail" title="E-mail">✉️</span><span className="min-w-0 break-words">{c.emails.join(', ')}{via(senders?.mail_senders, c.mail_sender)}</span></div>}
                {c.telegram.length > 0 && <div className="flex gap-1.5 text-sm text-muted"><span aria-label="Telegram" title="Telegram">✈️</span><span className="min-w-0 break-words leading-5"><span className="font-mono text-xs">{c.telegram.join(', ')}</span>{via(senders?.telegram_senders, c.tg_sender)}</span></div>}
                {links.links.some((l) => l.channel_id === c.id) && (
                  <div className="flex gap-1.5 text-sm text-muted"><span aria-label="Agentes" title="Responsável pelos agentes">🔔</span><span className="min-w-0 break-words text-xs leading-5">{links.links.filter((l) => l.channel_id === c.id).map((l) => {
                    const a = agents.find((x) => x.id === l.agent_id)
                    return a && `${a.name} (${eventsText(resolve(l.events, links.strategy_events))})`
                  }).filter(Boolean).join(' · ')}</span></div>
                )}
                {c.legacy && <div className="text-xs text-accent">Usa um {c.legacy.own_server ? `servidor SMTP próprio (${c.legacy.own_server})` : 'bot próprio'}, de antes dos remetentes. Edite para passar a usar o remetente central.</div>}
                {!c.legacy && ((c.emails.length > 0 && senders && senders.mail_senders.length === 0) || (c.telegram.length > 0 && senders && senders.telegram_senders.length === 0)) && (
                  <div className="text-xs text-accent">{c.emails.length > 0 && senders && senders.mail_senders.length === 0 ? 'O e-mail (SMTP) ainda não está configurado em Remetentes.' : 'O bot do Telegram ainda não está configurado em Remetentes.'}</div>
                )}
              </div>
              {c.enabled ? <Badge tone="ok">Ativo</Badge> : <Badge tone="off">Desativado</Badge>}
            </div>
            <div className="mt-3 flex items-center justify-between gap-2 text-sm">
              <span className="text-muted">{testing === c.id ? 'Enviando o teste…' : ''}</span>
              <Actions>
                <IconButton icon="enviar" label="Enviar teste" disabled={testing === c.id} onClick={() => test(c)} />
                <IconButton icon="editar" label="Editar" onClick={() => setEdit(c)} />
                <IconButton icon="ligar" label={c.enabled ? 'Desativar' : 'Ativar'} onClick={() => act(() => api('PATCH', `/api/notifications/channels/${c.id}`, { enabled: !c.enabled }))} />
                <IconButton icon="excluir" tone="danger" label="Excluir" onClick={async () => await confirmar({ title: `Excluir o destinatário "${c.name}"?`, message: 'A estratégia, os jobs e os agentes que o usam deixam de enviar para ele.', danger: true }) && act(() => api('DELETE', `/api/notifications/channels/${c.id}`))} />
              </Actions>
            </div>
          </Card>
        ))}
      </div>
      {edit && <Modal title={edit === 'new' ? 'Novo destinatário' : `Editar "${edit.name}"`} onClose={() => setEdit(null)}><ChannelForm ch={edit === 'new' ? null : edit} senders={senders} agents={agents} links={links} onDone={() => { setEdit(null); reload() }} /></Modal>}
    </div>
  )
}

function ChannelForm({ ch, senders, agents, links, onDone }: { ch: Channel | null; senders: SendersView | null; agents: Agent[]; links: LinksView; onDone: () => void }) {
  // agentes de que o destinatário é responsável (0.0.84): o mesmo vínculo do sino em Agentes
  const mine = links.links.filter((l) => ch && l.channel_id === ch.id)
  const [initialAg] = useState(() => Object.fromEntries(mine.map((l) => [l.agent_id, resolve(l.events, links.strategy_events)])) as Record<number, string[]>)
  const [legacyAg] = useState(() => new Set(mine.filter((l) => l.events === null).map((l) => l.agent_id)))
  const [ags, setAgs] = useState<Record<number, string[]>>(initialAg)
  const [agTouched, setAgTouched] = useState(false)
  const [name, setName] = useState(ch?.name ?? '')
  const [emails, setEmails] = useState((ch?.emails ?? []).join('\n'))
  const [tg, setTg] = useState((ch?.telegram ?? []).join('\n'))
  const [mailSender, setMailSender] = useState(ch?.mail_sender ?? 0)
  const [tgSender, setTgSender] = useState(ch?.tg_sender ?? 0)
  const mails = senders?.mail_senders ?? []
  const bots = senders?.telegram_senders ?? []
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState('')
  const [tgRes, setTgRes] = useState<{ ok: boolean; text: string } | null>(null)
  const lines = (s: string) => s.split(/[\n,;]+/).map((x) => x.trim()).filter(Boolean)
  async function submit(e: FormEvent) {
    e.preventDefault(); setErr('')
    if (lines(emails).length === 0 && lines(tg).length === 0) { setErr('Informe pelo menos um e-mail ou um ID do Telegram.'); return }
    if (emptyChoice(ags)) { setErr('Em "Responsável pelos agentes", marque pelo menos um aviso para cada agente escolhido.'); return }
    setBusy('save')
    const body = { name, emails: lines(emails), telegram: lines(tg), mail_sender: mailSender, tg_sender: tgSender }
    try {
      let id = ch?.id
      if (ch) await api('PATCH', `/api/notifications/channels/${ch.id}`, body)
      else id = (await api<{ id: number }>('POST', '/api/notifications/channels', body)).id
      if (agTouched && id) await api('PUT', `/api/notifications/channels/${id}/agents`, { links: linksToSave(ags, initialAg, legacyAg).map((l) => ({ agent_id: l.id, events: l.events })) })
      onDone()
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  // manda uma mensagem curta a cada ID digitado, pelo bot, antes de salvar
  async function testTg() {
    setTgRes(null); setBusy('tg')
    const bad: string[] = []
    for (const id of lines(tg)) {
      try {
        const r = await api<{ ok: boolean; error?: string }>('POST', '/api/notify/senders/telegram/test', { chat_id: id, id: tgSender })
        if (!r.ok) bad.push(`${id}: ${r.error ?? 'falhou'}`)
      } catch (x) { bad.push(`${id}: ${(x as ApiError).message}`) }
    }
    setTgRes(bad.length ? { ok: false, text: bad.join('; ') } : { ok: true, text: 'Mensagem de teste enviada a cada ID.' }); setBusy('')
  }
  const box = 'w-full rounded-lg border border-border bg-surface px-3 py-2 font-mono text-xs'
  const canTg = bots.length > 0
  return (
    <form onSubmit={submit} className="space-y-3 text-sm">
      <Field label="Nome" hint="Uma pessoa, equipe, cliente ou grupo. Ex.: Equipe de TI, Cliente A."><Input autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="Ex.: Equipe de TI" required /></Field>
      <Field label="✉️ E-mails" hint={`Um por linha (ou separados por vírgula). Opcional se houver Telegram.${senders && mails.length === 0 ? ' O e-mail (SMTP) ainda não está configurado em Remetentes.' : ''}`}>
        <textarea className={box} rows={3} value={emails} onChange={(e) => setEmails(e.target.value)} placeholder={'ti@suaempresa.com.br\ngerente@suaempresa.com.br'} />
      </Field>
      {mails.length > 1 && <SenderSelect label="Enviar e-mail por" list={mails} value={mailSender} onChange={setMailSender} hint="O servidor SMTP que manda os e-mails a este destinatário. Ex.: o SMTP do próprio cliente." />}
      <Field label="✈️ IDs do Telegram" hint="Um por linha. Pessoa: peça que fale com o @userinfobot para saber o ID e mande uma mensagem ao bot antes. Grupo: adicione o bot ao grupo; o ID é negativo (ex.: -1001234567890). Canal: o @ do canal. Opcional se houver e-mail.">
        <textarea className={box} rows={2} value={tg} onChange={(e) => { setTg(e.target.value); setTgRes(null) }} placeholder={'87646403\n-1001234567890'} />
      </Field>
      {bots.length > 1 && <SenderSelect label="Enviar Telegram por" list={bots} value={tgSender} onChange={(v) => { setTgSender(v); setTgRes(null) }}
        hint="O bot que fala com este destinatário. Cada pessoa precisa mandar uma mensagem (/start) a esse bot, e, num grupo, ele precisa estar no grupo; se não, o envio falha." />}
      {lines(tg).length > 0 && (
        <div className="flex flex-wrap items-center gap-2">
          <Button type="button" variant="ghost" disabled={busy !== '' || !canTg} title={canTg ? '' : 'Configure o bot em Remetentes'} onClick={testTg}>{busy === 'tg' ? 'Enviando…' : 'Testar os IDs do Telegram'}</Button>
          {!canTg && <span className="text-xs text-muted">Configure o bot em Remetentes para testar.</span>}
        </div>
      )}
      <Field label="🔔 Responsável pelos agentes" hint="Opcional. Recebe os avisos destes agentes, além do que a Estratégia manda: marque, em cada um, se recebe o aviso de offline e as falhas, os avisos e/ou os sucessos dos jobs dele. É o mesmo que o sino do agente, em Agentes.">
        <LinkRows rows={agents.filter((a) => !a.revoked_at).map((a) => ({ id: a.id, name: a.name, note: a.paused_at ? '(pausado)' : undefined }))} value={ags} onChange={(v) => { setAgs(v); setAgTouched(true) }} empty="Nenhum agente cadastrado ainda." />
      </Field>
      {tgRes && <div className={`rounded-lg border px-3 py-2 text-sm ${tgRes.ok ? 'border-ok/40 bg-ok/10 text-ok' : 'border-danger/40 bg-danger/10 text-danger'}`}>{tgRes.text}</div>}
      <ErrorBox message={err} />
      <Button disabled={busy !== ''}>{busy === 'save' ? 'Salvando…' : ch ? 'Salvar alterações' : 'Cadastrar destinatário'}</Button>
    </form>
  )
}

// SenderSelect escolhe o remetente do destinatário: o padrão (acompanha se o padrão mudar) ou um remetente fixo.
function SenderSelect({ label, list, value, onChange, hint }: { label: string; list: SenderItem[]; value: number; onChange: (v: number) => void; hint: string }) {
  const known = value === 0 || list.some((x) => x.id === value)
  return (
    <Field label={label} hint={hint}>
      <select className="w-full rounded-lg border border-border bg-surface px-3 py-2" value={known ? value : 0} onChange={(e) => onChange(Number(e.target.value))}>
        <option value={0}>{senderLabel(list, 0)}</option>
        {list.filter((x) => !x.is_default || x.id === value).map((x) => <option key={x.id} value={x.id}>{x.name}{x.is_default ? ' (fixo)' : ''}</option>)}
      </select>
    </Field>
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
