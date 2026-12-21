import { FormEvent, useCallback, useEffect, useState } from 'react'
import { Agent, Channel, Job, NotifLog, Team, User, api, ApiError, fmtDate } from '../api'
import { NotifyTeams, TeamChip, TeamPick, firstTeam, fitsTeam, useNotifyTeams } from './NotifyTeams'
import { OwnedPicker, OwnersView, emptyOwners, isRouter, ownedBy } from './Owners'
import { Actions, Badge, Button, Card, ErrorBox, Field, IconButton, Input, Modal, Tabs } from '../ui'
import { confirmar } from '../Dialogs'
import Senders, { SenderItem, SendersView, senderLabel } from './Senders'
import Strategy from './Strategy'

type Tab = 'remetentes' | 'canais' | 'resumos' | 'historico'

export default function Notifications({ me }: { me: User }) {
  const isAdmin = me.role === 'admin'
  const [teams, setTeams] = useState<Team[]>([])
  useEffect(() => { api<{ teams: Team[] }>('GET', '/api/teams').then((r) => setTeams(r.teams)).catch(() => {}) }, [])
  const [tab, setTab] = useState<Tab>('remetentes')
  const [senders, setSenders] = useState<SendersView | null>(null)
  const [channels, setChannels] = useState<Channel[]>([])
  const [log, setLog] = useState<NotifLog[]>([])
  const [agents, setAgents] = useState<Agent[]>([])
  const [owners, setOwners] = useState<OwnersView>(emptyOwners)
  const [routers, setRouters] = useState<Job[]>([])
  const [err, setErr] = useState('')
  const [info, setInfo] = useState('')

  const load = useCallback(() => {
    api<{ channels: Channel[] }>('GET', '/api/notifications/channels').then((r) => setChannels(r.channels)).catch((x) => setErr((x as ApiError).message))
    api<{ notifications: NotifLog[] }>('GET', '/api/notifications/log?limit=100').then((r) => setLog(r.notifications)).catch(() => {})
    api<{ agents: Agent[] }>('GET', '/api/agents').then((r) => setAgents(r.agents)).catch(() => {})
    api<OwnersView>('GET', '/api/agents/notify').then(setOwners).catch(() => {})
    api<{ jobs: Job[] }>('GET', '/api/jobs').then((r) => setRouters((r.jobs ?? []).filter(isRouter).sort((a, b) => a.name.localeCompare(b.name)))).catch(() => {})
  }, [])
  useEffect(() => { load(); const t = setInterval(load, 15000); return () => clearInterval(t) }, [load])
  // os remetentes não entram na atualização automática: ela apagaria o que a pessoa está digitando nos formulários
  const loadSenders = useCallback(() => { api<SendersView>('GET', '/api/notify/senders').then(setSenders).catch((x) => setErr((x as ApiError).message)) }, [])
  useEffect(() => { loadSenders() }, [loadSenders])
  async function act(fn: () => Promise<unknown>, ok?: string) {
    try { await fn(); setErr(''); if (ok) setInfo(ok); load() } catch (x) { setInfo(''); setErr((x as ApiError).message) }
  }

  return (
    <NotifyTeams.Provider value={{ isAdmin, teams }}>
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-semibold">Notificações e relatórios</h1>
        <p className="text-sm text-muted">Quem envia (remetentes), para quem (destinatários) e os resumos consolidados. O aviso de cada execução fica em cada job; o de agente offline, com os responsáveis por ele.{!isAdmin && ' Aqui ficam só os da sua equipe; o administrador vê os de todas.'}</p>
      </div>
      <ErrorBox message={err} />
      {info && <div className="rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-sm text-ok">{info}</div>}
      <Tabs label="Seções de notificações" value={tab} onChange={setTab} items={[['remetentes', 'Remetentes'], ['canais', 'Destinatários'], ['resumos', 'Resumos'], ['historico', 'Histórico de envios']]} />
      {tab === 'remetentes' && (senders ? <Senders view={senders} reload={loadSenders} /> : <p className="text-sm text-muted">Carregando…</p>)}
      {tab === 'canais' && <Channels channels={channels} senders={senders} agents={agents} routers={routers} owners={owners} act={act} reload={load} setErr={setErr} setInfo={setInfo} />}
      {tab === 'resumos' && <Strategy channels={channels} />}
      {tab === 'historico' && <History log={log} />}
      {isAdmin && <p className="text-xs text-muted">O endereço usado no link “Ver o log completo” das mensagens fica em <a className="text-primary hover:underline" href="#/sistema">Sistema</a>.</p>}
    </div>
    </NotifyTeams.Provider>
  )
}

function Channels({ channels, senders, agents, routers, owners, act, reload, setErr, setInfo }: { channels: Channel[]; senders: SendersView | null; agents: Agent[]; routers: Job[]; owners: OwnersView; act: (f: () => Promise<unknown>, ok?: string) => void; reload: () => void; setErr: (s: string) => void; setInfo: (s: string) => void }) {
  const [edit, setEdit] = useState<Channel | 'new' | null>(null)
  const [testing, setTesting] = useState(0)
  async function test(c: Channel) {
    setTesting(c.id); setErr(''); setInfo('')
    try {
      const r = await api<{ ok: boolean; error?: string }>('POST', `/api/notifications/channels/${c.id}/test`)
      if (r.ok) setInfo(`Teste enviado para "${c.name}". Confira o e-mail e/ou o Telegram (vai um relatório de exemplo; no e-mail, com PDF).`); else setErr(r.error ?? 'Falha no teste')
    } catch (x) { setErr((x as ApiError).message) } finally { setTesting(0) }
  }
  // sem remetente: nem da equipe nem o padrão do sistema (que a equipe sem remetente próprio usa, 0.0.90)
  const noMail = !!senders && senders.mail_senders.length === 0 && !senders.system_default?.mail
  const noBot = !!senders && senders.telegram_senders.length === 0 && !senders.system_default?.telegram
  const noSender = noMail && noBot
  // nome do remetente escolhido, só quando há mais de um do tipo (com um só, não há o que mostrar)
  const via = (list: SenderItem[] | undefined, id: number, team = 0) => list && list.length > 1 ? <span className="whitespace-nowrap text-xs"> · por {senderLabel(list, id, team)}</span> : null
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-2xl text-sm text-muted">Quem recebe os avisos: pessoas, equipes ou grupos, cada um com os <b>e-mails</b> e/ou os <b>IDs do Telegram</b> dele. Depois, escolha os destinatários em cada job (aviso de cada execução), nos resumos e como responsáveis pelas máquinas. Quem envia (SMTP e bot) fica em <b>Remetentes</b>.</p>
        <Button onClick={() => setEdit('new')}>+ Novo destinatário</Button>
      </div>
      {noSender && <div className="rounded-lg border border-accent/40 bg-accent/10 px-3 py-2 text-sm">Nenhum remetente configurado ainda: os destinatários só recebem depois que o e-mail (SMTP) e/ou o bot do Telegram forem configurados em <b>Remetentes</b>.</div>}
      <div className="grid gap-4 md:grid-cols-2">
        {channels.length === 0 && <Card className="md:col-span-2"><p className="text-center text-muted">Nenhum destinatário ainda. Cadastre quem vai receber os avisos, com e-mail e/ou Telegram.</p></Card>}
        {channels.map((c) => (
          <Card key={c.id}>
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0 space-y-1">
                <div className="flex flex-wrap items-center gap-2"><span className="font-semibold">{c.name}</span><TeamChip id={c.team_id} /></div>
                {c.emails.length > 0 && <div className="flex gap-1.5 text-sm text-muted"><span aria-label="E-mail" title="E-mail">✉️</span><span className="min-w-0 break-words">{c.emails.join(', ')}{via(senders?.mail_senders, c.mail_sender, c.team_id)}</span></div>}
                {c.telegram.length > 0 && <div className="flex gap-1.5 text-sm text-muted"><span aria-label="Telegram" title="Telegram">✈️</span><span className="min-w-0 break-words leading-5"><span className="font-mono text-xs">{c.telegram.join(', ')}</span>{via(senders?.telegram_senders, c.tg_sender, c.team_id)}</span></div>}
                {(() => {
                  const names = [...agents.filter((a) => ownedBy(owners.agents, c.id).includes(a.id)).map((a) => a.name), ...routers.filter((j) => ownedBy(owners.routers, c.id).includes(j.id)).map((j) => j.name)]
                  return names.length > 0 && <div className="flex gap-1.5 text-sm text-muted"><span aria-label="Responsável por" title="Responsável por">🔔</span><span className="min-w-0 break-words text-xs leading-5">{names.join(' · ')}</span></div>
                })()}
                {c.legacy && <div className="text-xs text-accent">Usa um {c.legacy.own_server ? `servidor SMTP próprio (${c.legacy.own_server})` : 'bot próprio'}, de antes dos remetentes. Edite para passar a usar o remetente central.</div>}
                {!c.legacy && ((c.emails.length > 0 && noMail) || (c.telegram.length > 0 && noBot)) && (
                  <div className="text-xs text-accent">{c.emails.length > 0 && noMail ? 'O e-mail (SMTP) ainda não está configurado em Remetentes.' : 'O bot do Telegram ainda não está configurado em Remetentes.'}</div>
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
                <IconButton icon="excluir" tone="danger" label="Excluir" onClick={async () => await confirmar({ title: `Excluir o destinatário "${c.name}"?`, message: 'Os jobs, os resumos e as máquinas de que ele é responsável deixam de enviar para ele.', danger: true }) && act(() => api('DELETE', `/api/notifications/channels/${c.id}`))} />
              </Actions>
            </div>
          </Card>
        ))}
      </div>
      {edit && <Modal title={edit === 'new' ? 'Novo destinatário' : `Editar "${edit.name}"`} onClose={() => setEdit(null)}><ChannelForm ch={edit === 'new' ? null : edit} senders={senders} agents={agents} routers={routers} owners={owners} onDone={() => { setEdit(null); reload() }} /></Modal>}
    </div>
  )
}

function ChannelForm({ ch, senders, agents: allAgents, routers: allRouters, owners, onDone }: { ch: Channel | null; senders: SendersView | null; agents: Agent[]; routers: Job[]; owners: OwnersView; onDone: () => void }) {
  // a equipe do destinatário (0.0.90): na edição, a dele; no novo, a escolhida (ou a única de quem cadastra)
  const ctx = useNotifyTeams()
  const [team, setTeam] = useState(() => ch?.team_id ?? firstTeam(ctx))
  // o destinatário de uma equipe só é responsável pelas máquinas dela e só manda pelos remetentes dela (ou o do sistema)
  const teamOfAgent = (id: number) => allAgents.find((a) => a.id === id)?.team_id ?? 0
  const agents = team ? allAgents.filter((a) => a.team_id === team) : allAgents
  const routers = team ? allRouters.filter((j) => teamOfAgent(j.agent_id) === team) : allRouters
  // agentes e roteadores de que o destinatário é responsável (0.0.85): o mesmo do sino em Agentes e em Jobs
  const [ags, setAgs] = useState<number[]>(() => (ch ? ownedBy(owners.agents, ch.id) : []))
  const [rts, setRts] = useState<number[]>(() => (ch ? ownedBy(owners.routers, ch.id) : []))
  const [agTouched, setAgTouched] = useState(false)
  const [name, setName] = useState(ch?.name ?? '')
  const [emails, setEmails] = useState((ch?.emails ?? []).join('\n'))
  const [tg, setTg] = useState((ch?.telegram ?? []).join('\n'))
  const [mailSender, setMailSender] = useState(ch?.mail_sender ?? 0)
  const [tgSender, setTgSender] = useState(ch?.tg_sender ?? 0)
  const mails = (senders?.mail_senders ?? []).filter((x) => team ? fitsTeam(x.team_id, team) : !x.team_id)
  const bots = (senders?.telegram_senders ?? []).filter((x) => team ? fitsTeam(x.team_id, team) : !x.team_id)
  const noMail = !!senders && mails.length === 0 && !senders.system_default?.mail
  const noBot = !!senders && bots.length === 0 && !senders.system_default?.telegram
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState('')
  const [tgRes, setTgRes] = useState<{ ok: boolean; text: string } | null>(null)
  const lines = (s: string) => s.split(/[\n,;]+/).map((x) => x.trim()).filter(Boolean)
  async function submit(e: FormEvent) {
    e.preventDefault(); setErr('')
    if (lines(emails).length === 0 && lines(tg).length === 0) { setErr('Informe pelo menos um e-mail ou um ID do Telegram.'); return }
    setBusy('save')
    if (!ch && !ctx.isAdmin && !team) { setErr('Escolha a equipe do destinatário.'); return }
    const body = { name, emails: lines(emails), telegram: lines(tg), mail_sender: mailSender, tg_sender: tgSender, ...(ch ? {} : { team_id: team }) }
    try {
      let id = ch?.id
      if (ch) await api('PATCH', `/api/notifications/channels/${ch.id}`, body)
      else id = (await api<{ id: number }>('POST', '/api/notifications/channels', body)).id
      if (agTouched && id) await api('PUT', `/api/notifications/channels/${id}/agents`, { agent_ids: ags.filter((a) => agents.some((x) => x.id === a)), router_job_ids: rts.filter((r) => routers.some((x) => x.id === r)) })
      onDone()
    } catch (x) { setErr((x as ApiError).message) } finally { setBusy('') }
  }
  // manda uma mensagem curta a cada ID digitado, pelo bot, antes de salvar
  async function testTg() {
    setTgRes(null); setBusy('tg')
    const bad: string[] = []
    for (const id of lines(tg)) {
      try {
        const r = await api<{ ok: boolean; error?: string }>('POST', '/api/notify/senders/telegram/test', { chat_id: id, id: tgSender, team_id: team })
        if (!r.ok) bad.push(`${id}: ${r.error ?? 'falhou'}`)
      } catch (x) { bad.push(`${id}: ${(x as ApiError).message}`) }
    }
    setTgRes(bad.length ? { ok: false, text: bad.join('; ') } : { ok: true, text: 'Mensagem de teste enviada a cada ID.' }); setBusy('')
  }
  const box = 'w-full rounded-lg border border-border bg-surface px-3 py-2 font-mono text-xs'
  const canTg = !noBot
  return (
    <form onSubmit={submit} className="space-y-3 text-sm">
      <Field label="Nome" hint="Uma pessoa, equipe, cliente ou grupo. Ex.: Equipe de TI, Cliente A."><Input autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="Ex.: Equipe de TI" required /></Field>
      {!ch && <TeamPick value={team} onChange={(v) => { setTeam(v); setMailSender(0); setTgSender(0); setAgTouched(true); setAgs([]); setRts([]) }} what="o destinatário" />}
      {ch && <div className="text-xs"><TeamChip id={ch.team_id} /></div>}
      <Field label="✉️ E-mails" hint={`Um por linha (ou separados por vírgula). Opcional se houver Telegram.${noMail ? ' O e-mail (SMTP) ainda não está configurado em Remetentes.' : ''}`}>
        <textarea className={box} rows={3} value={emails} onChange={(e) => setEmails(e.target.value)} placeholder={'ti@suaempresa.com.br\ngerente@suaempresa.com.br'} />
      </Field>
      {mails.length > 1 && <SenderSelect label="Enviar e-mail por" list={mails} team={team} value={mailSender} onChange={setMailSender} hint="O servidor SMTP que manda os e-mails a este destinatário. Ex.: o SMTP do próprio cliente." />}
      <Field label="✈️ IDs do Telegram" hint="Um por linha. Pessoa: peça que fale com o @userinfobot para saber o ID e mande uma mensagem ao bot antes. Grupo: adicione o bot ao grupo; o ID é negativo (ex.: -1001234567890). Canal: o @ do canal. Opcional se houver e-mail.">
        <textarea className={box} rows={2} value={tg} onChange={(e) => { setTg(e.target.value); setTgRes(null) }} placeholder={'87646403\n-1001234567890'} />
      </Field>
      {bots.length > 1 && <SenderSelect label="Enviar Telegram por" list={bots} team={team} value={tgSender} onChange={(v) => { setTgSender(v); setTgRes(null) }}
        hint="O bot que fala com este destinatário. Cada pessoa precisa mandar uma mensagem (/start) a esse bot, e, num grupo, ele precisa estar no grupo; se não, o envio falha." />}
      {lines(tg).length > 0 && (
        <div className="flex flex-wrap items-center gap-2">
          <Button type="button" variant="ghost" disabled={busy !== '' || !canTg} title={canTg ? '' : 'Configure o bot em Remetentes'} onClick={testTg}>{busy === 'tg' ? 'Enviando…' : 'Testar os IDs do Telegram'}</Button>
          {!canTg && <span className="text-xs text-muted">Configure o bot em Remetentes para testar.</span>}
        </div>
      )}
      <Field label="🔔 Responsável por" hint="As máquinas deste destinatário: ele recebe o aviso quando o agente fica offline e quando volta, e elas entram nos resumos dele. É o mesmo que o sino do agente, em Agentes (e o do roteador, em Jobs). O aviso de cada execução é escolhido em cada job.">
        <OwnedPicker agents={agents} routers={routers} agentIDs={ags} routerIDs={rts} onAgents={(v) => { setAgs(v); setAgTouched(true) }} onRouters={(v) => { setRts(v); setAgTouched(true) }} />
      </Field>
      {tgRes && <div className={`rounded-lg border px-3 py-2 text-sm ${tgRes.ok ? 'border-ok/40 bg-ok/10 text-ok' : 'border-danger/40 bg-danger/10 text-danger'}`}>{tgRes.text}</div>}
      <ErrorBox message={err} />
      <Button disabled={busy !== ''}>{busy === 'save' ? 'Salvando…' : ch ? 'Salvar alterações' : 'Cadastrar destinatário'}</Button>
    </form>
  )
}

// SenderSelect escolhe o remetente do destinatário: o padrão (acompanha se o padrão mudar) ou um remetente fixo.
function SenderSelect({ label, list, team, value, onChange, hint }: { label: string; list: SenderItem[]; team: number; value: number; onChange: (v: number) => void; hint: string }) {
  const known = value === 0 || list.some((x) => x.id === value)
  return (
    <Field label={label} hint={hint}>
      <select className="w-full rounded-lg border border-border bg-surface px-3 py-2" value={known ? value : 0} onChange={(e) => onChange(Number(e.target.value))}>
        <option value={0}>{senderLabel(list, 0, team)}</option>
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
