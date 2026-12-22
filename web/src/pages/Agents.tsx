import { useCallback, useEffect, useState } from 'react'
import { Agent, Channel, LinkState, PendingToken, Team, User, api, ApiError, fmtDate } from '../api'
import { Actions, Badge, Button, Card, CopyBox, ErrorBox, Field, IconButton, Input, Modal, Spinner } from '../ui'
import { Wizard } from '../Wizard'
import { confirmar, perguntar } from '../Dialogs'
import { OwnersView, emptyOwners, ownersOf } from './Owners'
import { ListPicker } from './Strategy'

const DEFAULT_PORT = 23847

/** Explica, em linguagem simples, por que o Server ainda não conectou no agente. */
function LinkInfo({ link }: { link?: LinkState }) {
  if (!link) return <span className="text-xs text-muted">aguardando a primeira tentativa…</span>
  if (link.state === 'connecting') return <span className="inline-flex items-center gap-1.5 text-xs text-muted"><Spinner className="h-3 w-3" />conectando…</span>
  if (link.state === 'error') return <span className="text-xs text-danger">{link.error}</span>
  return null
}

function splitAddress(a: string): { host: string; port: string } {
  const m = a.match(/^\[(.+)\]:(\d+)$/) ?? a.match(/^(.+):(\d+)$/)
  return m ? { host: m[1], port: m[2] } : { host: a, port: String(DEFAULT_PORT) }
}
/** Nomes longos quebram linha sem alargar a tabela: o endereço antes da porta (:23847), o nome da máquina depois dos pontos. */
function Wrap({ text, port }: { text: string; port?: boolean }) {
  const parts = text.split(port ? /(?=:\d+$)/ : /(?<=\.)/)
  return <>{parts.map((t, i) => <span key={i}>{i > 0 && <wbr />}{t}</span>)}</>
}

const joinAddress = (host: string, port: string | number) => (host.includes(':') ? `[${host}]:${port}` : `${host}:${port}`)

export default function Agents({ me }: { me: User }) {
  const [agents, setAgents] = useState<Agent[]>([])
  const [pending, setPending] = useState<PendingToken[]>([])
  const [err, setErr] = useState('')
  const [modal, setModal] = useState(false)
  const canEdit = me.role !== 'viewer'
  const isAdmin = me.role === 'admin'
  const canNotify = canEdit // 0.0.90: o operador cuida dos responsáveis das máquinas da equipe dele
  const [lists, setLists] = useState<Channel[]>([])
  const [notify, setNotify] = useState<OwnersView>(emptyOwners)
  const [notifyOf, setNotifyOf] = useState<Agent | null>(null)
  const loadNotify = useCallback(() => {
    if (!canNotify) return
    api<{ channels: Channel[] }>('GET', '/api/notifications/channels').then((r) => setLists(r.channels)).catch(() => {})
    api<OwnersView>('GET', '/api/agents/notify').then(setNotify).catch(() => {})
  }, [canNotify])
  useEffect(() => { loadNotify() }, [loadNotify])

  // equipes (0.0.87): o administrador vê e muda a equipe de cada agente; os outros veem as equipes deles
  const [teams, setTeams] = useState<Team[]>([])
  const [teamOf, setTeamOf] = useState<Agent | null>(null)
  const loadTeams = useCallback(() => { api<{ teams: Team[] }>('GET', '/api/teams').then((r) => setTeams(r.teams)).catch(() => {}) }, [])
  useEffect(() => { loadTeams() }, [loadTeams])
  const teamName = (id?: number) => teams.find((t) => t.id === id)?.name
  const load = useCallback(() => {
    api<{ agents: Agent[]; pending_tokens: PendingToken[] }>('GET', '/api/agents')
      .then((r) => { setAgents(r.agents); setPending(r.pending_tokens); setErr('') })
      .catch((x) => setErr((x as ApiError).message))
  }, [])
  const waiting = agents.some((a) => !a.online && !a.revoked_at) || pending.length > 0
  useEffect(() => { load() }, [load])
  useEffect(() => { const t = setInterval(load, waiting ? 3000 : 10000); return () => clearInterval(t) }, [load, waiting])

  async function act(fn: () => Promise<unknown>) {
    try { await fn(); load() } catch (x) { setErr((x as ApiError).message) }
  }
  const rename = async (a: Agent) => {
    const n = await perguntar({ title: 'Renomear agente', label: 'Novo nome', value: a.name, confirmLabel: 'Renomear' })
    if (n && n !== a.name) act(() => api('PATCH', `/api/agents/${a.id}`, { name: n }))
  }
  const readdress = async (a: Agent) => {
    const n = await perguntar({ title: `Endereço de ${a.name}`, label: 'IP ou nome e porta', value: a.address || `:${DEFAULT_PORT}`, confirmLabel: 'Salvar', icon: 'agentes',
      hint: 'Onde o Server conecta no agente, por exemplo 192.0.2.10:23847. A porta é a publicada na stack do agente.' })
    if (n && n !== a.address) act(() => api('PATCH', `/api/agents/${a.id}`, { address: n.trim() }))
  }
  const revoke = async (a: Agent) => await confirmar({ title: `Revogar "${a.name}"?`, message: 'O Server deixa de conectar nele, e ele recusa novas conexões. Para voltar, é preciso uma nova matrícula.', confirmLabel: 'Revogar', danger: true, icon: 'revogar' }) && act(() => api('POST', `/api/agents/${a.id}/revoke`))
  // servidor em manutenção (0.0.70): os jobs saem da agenda e ficar offline não avisa, até "Retomar"
  const pause = async (a: Agent) => await confirmar({
    title: `Pausar "${a.name}"?`, confirmLabel: 'Pausar', icon: 'pausar',
    message: 'Use enquanto a máquina estiver em manutenção (por exemplo, com defeito). Os backups automáticos deste agente param e nenhum horário é dado como perdido; ficar offline não gera aviso. "Executar agora" continua funcionando. Em "Retomar", tudo volta como estava, sem cobrar os horários do tempo em que esteve pausado.',
  }) && act(() => api('POST', `/api/agents/${a.id}/pause`))
  const resume = async (a: Agent) => await confirmar({
    title: `Retomar "${a.name}"?`, confirmLabel: 'Retomar', icon: 'ativar',
    message: `Os backups automáticos dele voltam à agenda e o aviso de offline volta a valer${a.offline_alert === false ? ' (se estiver ligado em Avisos)' : ''}. Se um horário de backup passou há menos de 6 horas, ele roda assim que o agente estiver conectado.`,
  }) && act(() => api('POST', `/api/agents/${a.id}/resume`))
  const remove = async (a: Agent) => await confirmar({ title: `Excluir "${a.name}"?`, message: 'O agente é removido definitivamente do painel.', danger: true }) && act(() => api('DELETE', `/api/agents/${a.id}`))

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold">Agentes</h1>
          <p className="text-sm text-muted">Cada agente executa os backups da máquina em que está instalado. O Server conecta nele pelo IP e pela porta cadastrados aqui.</p>
        </div>
        {canEdit && <Button onClick={() => setModal(true)}>+ Novo agente</Button>}
      </div>
      <ErrorBox message={err} />

      <Card className="tabela-cards-caixa overflow-x-auto p-0">
        <table className="tabela-cards w-full text-sm">
          <thead className="border-b border-border text-left text-muted">
            <tr><th className="p-3">Nome</th><th className="p-3">Estado</th><th className="p-3">Endereço</th><th className="p-3">Máquina</th><th className="p-3">Versão</th><th className="p-3" /></tr>
          </thead>
          <tbody>
            {agents.length === 0 && <tr><td colSpan={6} className="p-6 text-center text-muted">Nenhum agente ainda. Clique em “Novo agente”.</td></tr>}
            {agents.map((a) => (
              <tr key={a.id} className="border-b border-border align-top last:border-0">
                <td className="p-3 font-medium">{a.name}{a.docker_available && <span title="Docker disponível" className="ml-2 text-xs text-muted">🐳</span>}
                  {teams.length > 0 && (teamName(a.team_id)
                    ? <div className="mt-0.5 text-xs font-normal text-muted" title="A equipe do agente: quem é dela vê e gerencia este agente e os jobs dele">👥 {teamName(a.team_id)}</div>
                    : isAdmin && <button type="button" className="mt-0.5 block text-left text-xs font-normal text-muted hover:text-accent hover:underline" title="Sem equipe: só quem enxerga todas as equipes vê este agente" onClick={() => setTeamOf(a)}>👥 sem equipe</button>)}
                  {canNotify && !a.revoked_at && (() => {
                    const own = ownersOf(notify.agents, a.id, lists)
                    return own.length > 0
                      ? <div className="mt-0.5 text-xs font-normal text-muted" title="Responsáveis: recebem o aviso de offline e de volta, e têm este agente nos resumos">🔔 {own.map((c) => c.name).join(', ')}</div>
                      : <button type="button" className="mt-0.5 block text-left text-xs font-normal text-accent hover:underline" title="Ninguém recebe o aviso de offline deste agente nem o tem nos resumos" onClick={() => setNotifyOf(a)}>🔕 sem responsável</button>
                  })()}
                </td>
                <td className="p-3">
                  <span className="whitespace-nowrap">{a.revoked_at ? <Badge tone="danger">Revogado</Badge> : a.online ? <Badge tone="ok">Online</Badge> : <Badge tone="off">Offline</Badge>}
                  {!a.revoked_at && a.paused_at && <span className="ml-1.5"><Badge tone="warn">Pausado</Badge></span>}</span>
                  {!a.online && a.last_seen_at && <div className="mt-1 text-xs text-muted">visto por último em {fmtDate(a.last_seen_at)}</div>}
                  {!a.revoked_at && a.paused_at && <div className="mt-1 max-w-56 text-xs text-muted">em manutenção desde {fmtDate(a.paused_at)}{a.paused_by && <> por {a.paused_by.split('@').map((t, i) => <span key={i}>{i > 0 && <>@<wbr /></>}{t}</span>)}</>}: backups automáticos parados, sem aviso de offline</div>}
                  {!a.revoked_at && !a.paused_at && a.offline_alert === false && <div className="mt-1 max-w-56 text-xs text-muted">{a.online ? 'sem aviso de offline' : 'desligado de propósito: sem aviso de offline'}</div>}
                  {!a.online && !a.revoked_at && !a.paused_at && a.offline_alert !== false && <div className="mt-1 max-w-56">{a.address ? <LinkInfo link={a.link} /> : <span className="text-xs text-danger">sem endereço: cadastre o IP e a porta</span>}</div>}
                </td>
                <td className="p-3 font-mono text-xs">{a.address ? <Wrap port text={a.address} /> : '—'}</td>
                <td className="p-3 text-muted">{a.hostname ? <Wrap text={a.hostname} /> : '—'}<div className="text-xs">{osLabel(a.os)}/{a.arch}</div></td>
                <td className="p-3 text-muted">{a.agent_version || '—'}</td>
                <td className="p-3 text-right whitespace-nowrap">
                  {canEdit && <Actions>
                    {!a.revoked_at && <IconButton icon="agentes" label="Alterar o endereço" onClick={() => readdress(a)} />}
                    {canNotify && <IconButton icon="notificacoes" label="Responsáveis por este agente" onClick={() => setNotifyOf(a)} />}
                    {isAdmin && teams.length > 0 && <IconButton icon="usuarios" label="Equipe do agente" onClick={() => setTeamOf(a)} />}
                    {isAdmin && !a.revoked_at && (a.paused_at
                      ? <IconButton icon="ativar" label="Retomar (tirar da manutenção)" onClick={() => resume(a)} />
                      : <IconButton icon="pausar" label="Pausar (máquina em manutenção)" onClick={() => pause(a)} />)}
                    <IconButton icon="editar" label="Renomear" onClick={() => rename(a)} />
                    {!a.revoked_at && <IconButton icon="revogar" label="Revogar" onClick={() => revoke(a)} />}
                    <IconButton icon="excluir" tone="danger" label="Excluir" onClick={() => remove(a)} />
                  </Actions>}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </Card>

      {pending.length > 0 && (
        <Card>
          <h2 className="mb-2 font-semibold">Aguardando a primeira conexão</h2>
          <ul className="divide-y divide-border text-sm">
            {pending.map((t) => (
              <li key={t.id} className="flex items-center justify-between gap-3 py-2">
                <div className="min-w-0">
                  <b>{t.name}</b> <span className="font-mono text-xs text-muted">{t.address}</span>{teamName(t.team_id) && <span className="text-xs text-muted"> · 👥 {teamName(t.team_id)}</span>} <span className="text-xs text-muted">· token vale até {fmtDate(t.expires_at)}</span>
                  <div>{t.address ? <LinkInfo link={t.link} /> : <span className="text-xs text-danger">token de uma versão anterior, sem endereço: cancele e cadastre o agente de novo</span>}</div>
                </div>
                {canEdit && <IconButton icon="fechar" tone="danger" label="Cancelar" onClick={async () => await confirmar({ title: `Cancelar "${t.name}"?`, message: 'O token deixa de valer e o Server para de tentar conectar.', confirmLabel: 'Cancelar o token', danger: true, icon: 'fechar' }) && act(() => api('DELETE', `/api/agents/tokens/${t.id}`))} />}
              </li>
            ))}
          </ul>
        </Card>
      )}

      {teamOf && <AgentTeam agent={teamOf} teams={teams} onClose={() => setTeamOf(null)} onSaved={() => { setTeamOf(null); load() }} />}
      {notifyOf && <AgentNotify agent={notifyOf} lists={lists.filter((c) => !c.team_id || c.team_id === notifyOf.team_id)} view={notify} onClose={() => setNotifyOf(null)} onSaved={() => { setNotifyOf(null); loadNotify(); load() }} />}

      {modal && (
        <Modal wide title="Novo agente" onClose={() => { setModal(false); load() }}>
          <AgentWizard teams={teams} me={me} onChange={load} onClose={() => { setModal(false); load() }} />
        </Modal>
      )}
    </div>
  )
}

/** Equipe de um agente (0.0.87): quem é da equipe vê e gerencia o agente e os jobs dele. */
function AgentTeam({ agent, teams, onClose, onSaved }: { agent: Agent; teams: Team[]; onClose: () => void; onSaved: () => void }) {
  const [team, setTeam] = useState(agent.team_id ?? 0)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const save = async () => {
    setBusy(true)
    try { await api('PUT', `/api/agents/${agent.id}/team`, { team_id: team }); onSaved() } catch (x) { setErr((x as ApiError).message); setBusy(false) }
  }
  return (
    <Modal title={`Equipe de ${agent.name}`} onClose={onClose}>
      <div className="space-y-4">
        <p className="text-sm text-muted">Quem é da equipe vê e gerencia este agente, os jobs dele, o histórico e as restaurações. Um agente fica em uma equipe só; sem equipe, só quem enxerga todas as equipes o vê.</p>
        <Field label="Equipe">
          <select className="w-full rounded-lg border border-border bg-surface px-3 py-2" value={team} onChange={(e) => setTeam(+e.target.value)}>
            <option value={0}>Sem equipe</option>
            {teams.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
          </select>
        </Field>
        {!!agent.team_id && team !== agent.team_id && <p className="text-xs text-accent">Ao salvar, os responsáveis por este agente e os destinatários dos avisos dos jobs dele que são da equipe {teams.find((t) => t.id === agent.team_id)?.name ?? 'antiga'} saem. Os do sistema continuam.</p>}
        <ErrorBox message={err} />
        <div className="flex justify-end gap-2">
          <Button variant="ghost" onClick={onClose}>Cancelar</Button>
          <Button onClick={save} disabled={busy}>{busy ? 'Salvando…' : 'Salvar'}</Button>
        </div>
      </div>
    </Modal>
  )
}

/** Responsáveis por um agente (0.0.85): recebem o aviso de offline e o de que voltou, e têm o agente nos resumos. */
function AgentNotify({ agent, lists, view, onClose, onSaved }: { agent: Agent; lists: Channel[]; view: OwnersView; onClose: () => void; onSaved: () => void }) {
  const [sel, setSel] = useState<number[]>(() => view.agents[String(agent.id)] ?? [])
  const [alert, setAlert] = useState(agent.offline_alert !== false)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const save = async () => {
    setBusy(true)
    try {
      await api('PUT', `/api/agents/${agent.id}/notify`, { channel_ids: sel })
      if (alert !== (agent.offline_alert !== false)) await api('PUT', `/api/agents/${agent.id}/offline-alert`, { enabled: alert })
      onSaved()
    } catch (x) { setErr((x as ApiError).message); setBusy(false) }
  }
  return (
    <Modal title={`Responsáveis por ${agent.name}`} onClose={onClose}>
      <div className="space-y-4">
        <p className="text-sm text-muted">Os responsáveis por esta máquina, pelo e-mail e/ou pelo Telegram de cada um:</p>
        <ul className="ml-5 list-disc space-y-1 text-sm text-muted">
          <li>recebem o aviso quando o agente <b>fica offline</b> (15 minutos sem sinal) e quando <b>volta</b>;</li>
          <li>têm este agente, com os backups dele, nos <b>resumos</b> que recebem (Notificações › Resumos).</li>
        </ul>
        <p className="text-xs text-muted">O aviso de cada execução (falha, aviso, sucesso) é escolhido em cada job. Também dá para marcar as máquinas no destinatário, em Notificações › Destinatários.</p>
        <label className="flex cursor-pointer items-start gap-2.5 rounded-lg border border-border p-3 text-sm">
          <input type="checkbox" className="mt-0.5" checked={alert} onChange={(e) => setAlert(e.target.checked)} />
          <span><b>Avisar quando este agente ficar offline</b>
            <span className="mt-0.5 block text-xs text-muted">Desmarque quando a máquina é desligada de propósito, sem horário certo (os backups dela feitos com “Executar agora”): ficar offline não avisa ninguém nem aparece em “Precisa de atenção”. Para uma máquina com defeito, use <b>Pausar</b>, que também para os backups automáticos.</span>
            {agent.paused_at && <span className="mt-1 block text-xs text-accent">Este agente está pausado: enquanto estiver, o aviso de offline fica desligado de qualquer forma.</span>}
          </span>
        </label>
        <ErrorBox message={err} />
        <ListPicker channels={lists} value={sel} onChange={(v) => { setSel(v); setErr('') }} />
        {sel.length === 0 && <p className="text-xs text-accent">Sem responsável, ninguém recebe o aviso de offline deste agente nem o tem nos resumos.</p>}
        <div className="flex justify-end gap-2">
          <Button variant="ghost" onClick={onClose}>Cancelar</Button>
          <Button onClick={save} disabled={busy}>{busy ? 'Salvando…' : 'Salvar'}</Button>
        </div>
      </div>
    </Modal>
  )
}

type NewAgent = { token: string; name: string; expires_at: string; address: string }

/** Assistente: identificação e endereço → instalação (stack pronta) → conexão (o Server conecta e mostra o resultado). */
function AgentWizard({ teams, me, onChange, onClose }: { teams: Team[]; me: User; onChange: () => void; onClose: () => void }) {
  const [step, setStep] = useState(0)
  // equipe em que o agente nasce (0.0.87): o administrador escolhe qualquer uma ou nenhuma; quem é de uma equipe só
  // não precisa escolher; quem é de várias escolhe uma delas (a lista já vem só com as dele)
  const isAdmin = me.role === 'admin'
  const [team, setTeam] = useState(() => (!isAdmin && teams.length === 1 ? teams[0].id : 0))
  const [name, setName] = useState('')
  const [host, setHost] = useState('')
  const [port, setPort] = useState(String(DEFAULT_PORT))
  const [ttl, setTtl] = useState(24)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [created, setCreated] = useState<NewAgent | null>(null)
  const [online, setOnline] = useState<Agent | null>(null)
  const [link, setLink] = useState<LinkState | undefined>()
  const STEPS = [
    { title: 'Identificação', hint: 'Como o agente vai aparecer e onde o Server encontra a máquina dele.' },
    { title: 'Instalação', hint: 'Escolha como instalar e suba o agente na máquina que será protegida.' },
    { title: 'Conexão', hint: 'O Server tenta conectar a cada poucos segundos. Assim que o agente estiver no ar, ele aparece aqui sozinho.' },
  ]
  useEffect(() => {
    if (step !== 2 || !created || online) return
    const look = () => api<{ agents: Agent[]; pending_tokens: PendingToken[] }>('GET', '/api/agents').then((r) => {
      const a = r.agents.find((x) => x.name === created.name)
      if (a?.online) { setOnline(a); onChange(); return }
      setLink(a?.link ?? r.pending_tokens.find((t) => t.name === created.name)?.link)
    }).catch(() => {})
    look()
    const t = setInterval(look, 2000)
    return () => clearInterval(t)
  }, [step, created, online, onChange])

  async function next() {
    setErr('')
    if (step === 0) {
      if (name.trim().length < 2) return setErr('Dê um nome ao agente (pelo menos 2 caracteres).')
      const h = host.trim()
      if (!h || /[\s/]/.test(h)) return setErr('Informe o IP ou o nome da máquina do agente (sem http:// e sem barras).')
      const p = Number(port)
      if (!Number.isInteger(p) || p < 1 || p > 65535) return setErr('Informe uma porta entre 1 e 65535.')
      if (!isAdmin && teams.length > 1 && !team) return setErr('Escolha a equipe do agente.')
      if (!created) {
        setBusy(true)
        try { setCreated(await api<NewAgent>('POST', '/api/agents/tokens', { name: name.trim(), ttl_hours: ttl, address: joinAddress(h, p), team_id: team })); onChange() }
        catch (x) { return setErr((x as ApiError).message) } finally { setBusy(false) }
      }
    }
    setStep(step + 1)
  }
  return (
    <Wizard steps={STEPS} current={step} maxReached={step} onGo={(i) => setStep(i)} onBack={step === 1 ? undefined : step > 0 ? () => setStep(step - 1) : undefined}
      onNext={next} onFinish={onClose} nextLabel={step === 0 ? 'Gerar e avançar' : 'Avançar'} finishLabel={online ? 'Concluir' : 'Concluir depois'} busy={busy} err={err}>
      {step === 0 && (<>
        <Field label="Nome do agente" hint="Ex.: umami-server2. Use o nome da máquina para facilitar."><Input autoFocus value={name} onChange={(e) => setName(e.target.value)} disabled={!!created} /></Field>
        <div className="grid gap-3 sm:grid-cols-[1fr_9rem]">
          <Field label="IP ou nome da máquina" hint="Como o Server alcança a máquina do agente."><Input value={host} placeholder="192.0.2.10" onChange={(e) => setHost(e.target.value)} disabled={!!created} /></Field>
          <Field label="Porta" hint="Publicada na stack."><Input type="number" min={1} max={65535} value={port} onChange={(e) => setPort(e.target.value)} disabled={!!created} /></Field>
        </div>
        {teams.length > 0 && (isAdmin || teams.length > 1
          ? <Field label="Equipe" hint="Quem é da equipe vê e gerencia o agente e os jobs dele.">
              <select className="w-full rounded-lg border border-border bg-surface px-3 py-2" value={team} onChange={(e) => setTeam(+e.target.value)} disabled={!!created}>
                <option value={0}>{isAdmin ? 'Sem equipe' : 'Escolha…'}</option>
                {teams.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
              </select>
            </Field>
          : <p className="text-sm text-muted">O agente nasce na equipe <b>{teams[0].name}</b>.</p>)}
        <Field label="Validade do token" hint="O token de matrícula só pode ser usado uma vez.">
          <select className="w-full rounded-lg border border-border bg-surface px-3 py-2" value={ttl} onChange={(e) => setTtl(+e.target.value)} disabled={!!created}>
            <option value={1}>1 hora</option><option value={24}>24 horas</option><option value={72}>3 dias</option><option value={168}>7 dias</option>
          </select>
        </Field>
      </>)}
      {step === 1 && created && <Created c={created} />}
      {step === 2 && created && (
        online ? (
          <div className="flex flex-col items-center gap-3 py-6 text-center">
            <span className="flex h-14 w-14 items-center justify-center rounded-full bg-ok/15 text-2xl text-ok">✓</span>
            <b className="text-lg">{online.name} está conectado!</b>
            <p className="text-sm text-muted">{online.hostname} · {osLabel(online.os)}/{online.arch} · versão {online.agent_version}{online.docker_available ? ' · Docker disponível' : ''}</p>
            <p className="text-sm text-muted">Agora crie um job para ele em <b>Jobs</b>.</p>
          </div>
        ) : (
          <div className="flex flex-col items-center gap-3 py-6 text-center">
            <Spinner className="h-10 w-10 text-primary" />
            <b>Conectando em {created.address}…</b>
            {link?.state === 'error' && <p className="max-w-md rounded-lg bg-danger/10 px-3 py-2 text-sm text-danger">Última tentativa: {link.error}</p>}
            <p className="max-w-md text-sm text-muted">Confira se o agente está no ar (Docker: <code>docker logs corujabackup-agent</code>; Windows: o serviço <b>Coruja Backup - Agente</b> e o log em <code>C:\ProgramData\Coruja Backup\Agente\logs</code>) e se a porta {splitAddress(created.address).port} da máquina do agente aceita conexões vindas do Server. Você pode fechar e voltar depois: o token vale até {fmtDate(created.expires_at)}.</p>
          </div>
        )
      )}
    </Wizard>
  )
}

/** Sistema do agente como as pessoas conhecem: Linux, Windows. */
const osLabel = (os = '') => ({ linux: 'Linux', windows: 'Windows', darwin: 'macOS' } as Record<string, string>)[os] ?? os

type Method = 'compose' | 'run' | 'pkg' | 'win'

/** Instalador do agente para Windows (nome fixo na release mais nova). */
const SETUP_WIN = 'https://github.com/AprendendoLinux/corujabackup/releases/latest/download/coruja-agent-setup.exe'

/** Como instalar o pacote .deb/.rpm (repositório APT/YUM): o assistente só configura o token e a porta. */
const GUIA_PACOTE = 'https://github.com/AprendendoLinux/corujabackup/blob/main/docs/INSTALACAO.md#agente-sem-docker-pacote-deb-ou-rpm'

/** Passo de instalação: primeiro pergunta como instalar e só então mostra o comando daquele jeito. */
function Created({ c }: { c: NewAgent }) {
  const { port } = splitAddress(c.address)
  const [method, setMethod] = useState<Method | null>(null)
  const sock = '\n      - /var/run/docker.sock:/var/run/docker.sock   # obrigatório: acesso ao Docker'
  const compose = `services:
  agent:
    image: ghcr.io/aprendendolinux/corujabackup-agent:latest
    container_name: corujabackup-agent
    restart: always
    labels:
      # Watchtower: não atualiza no meio de um backup ou restauração
      com.centurylinklabs.watchtower.lifecycle.pre-update: "/usr/local/bin/coruja-agent ocupado"
    ports:
      - "${port}:23847"
    environment:
      CORUJA_TOKEN: "${c.token}"
      CORUJA_HOST_ROOT: "/host"
    volumes:
      - /srv/coruja-agente:/var/lib/coruja-agent
      - /:/host:ro
      - /:/host-rw
      - /srv/coruja-backups:/backups${sock}`
  const run = [
    'docker run -d --name corujabackup-agent --restart always \\',
    `  --label com.centurylinklabs.watchtower.lifecycle.pre-update="/usr/local/bin/coruja-agent ocupado" \\`,
    `  -p ${port}:23847 \\`,
    `  -e CORUJA_TOKEN="${c.token}" \\`,
    '  -e CORUJA_HOST_ROOT=/host \\',
    '  -v /srv/coruja-agente:/var/lib/coruja-agent \\',
    '  -v /:/host:ro \\',
    '  -v /:/host-rw \\',
    '  -v /srv/coruja-backups:/backups \\',
    '  -v /var/run/docker.sock:/var/run/docker.sock \\',
    '  ghcr.io/aprendendolinux/corujabackup-agent:latest',
  ].join('\n')
  // pacote (sem Docker): com ele instalado, só o token e a porta no /etc/coruja-agent/coruja-agent.conf e o reinício
  const pkgCmd = `sudo sed -i -e 's|^TOKEN=.*|TOKEN=${c.token}|' -e 's|^PORTA=.*|PORTA=${port}|' /etc/coruja-agent/coruja-agent.conf
sudo systemctl restart coruja-agent
# firewall (se a máquina usar firewalld ou ufw): libera a porta do agente
if sudo firewall-cmd --state >/dev/null 2>&1; then sudo firewall-cmd --permanent --add-port=${port}/tcp && sudo firewall-cmd --reload; elif sudo env LC_ALL=C ufw status 2>/dev/null | grep -q "Status: active"; then sudo ufw allow ${port}/tcp; fi`
  // Windows: o mesmo instalador, sem perguntas (PowerShell como administrador)
  const winCmd = `Invoke-WebRequest ${SETUP_WIN} -OutFile $env:TEMP\\coruja-agent-setup.exe
& $env:TEMP\\coruja-agent-setup.exe /VERYSILENT /SUPPRESSMSGBOXES /TOKEN=${c.token} /PORTA=${port}`
  const text: Record<Method, string> = { compose, run, pkg: pkgCmd, win: winCmd }
  const pkg = method === 'pkg'
  const win = method === 'win'
  const options: { id: Method; title: string; text: string }[] = [
    { id: 'compose', title: 'docker-compose.yml', text: 'Para colar como stack no Portainer ou subir com docker compose up -d. Mais fácil de atualizar depois.' },
    { id: 'run', title: 'docker run', text: 'Um único comando no terminal da máquina, sem arquivo de configuração.' },
    { id: 'pkg', title: 'pacote .deb ou .rpm', text: 'Sem Docker (Debian, Ubuntu, Mint, Oracle Linux, AlmaLinux, Rocky, CentOS e derivados): com o pacote instalado, configura o token e a porta.' },
    { id: 'win', title: 'Windows', text: 'Instalador .exe (Windows 10, 11 e Windows Server 2016 ou mais novo): avançar, avançar, concluir. O agente roda como serviço.' },
  ]
  return (
    <div className="space-y-4 text-sm">
      <p className="rounded-lg border border-accent/50 bg-accent/10 px-3 py-2">
        O token de matrícula já vai dentro do comando. <b>Ele não será mostrado de novo</b>, vale uma única vez e expira em {fmtDate(c.expires_at)}.
      </p>
      <div>
        <div className="mb-2 font-medium">Como você quer instalar o agente?</div>
        <div role="radiogroup" aria-label="Forma de instalação" className="grid gap-2 sm:grid-cols-2">
          {options.map((o) => (
            <label key={o.id} className={`flex cursor-pointer items-start gap-2.5 rounded-lg border p-3 hover:bg-bg ${method === o.id ? 'border-primary' : 'border-border'}`}>
              <input type="radio" name="metodo" className="mt-1" checked={method === o.id} onChange={() => setMethod(o.id)} />
              <span><b className="block font-mono">{o.title}</b><span className="text-xs text-muted">{o.text}</span></span>
            </label>
          ))}
        </div>
      </div>
      {win && (<>
        <ol className="list-decimal space-y-2 pl-5">
          <li>Na máquina Windows, baixe o instalador: <a className="font-medium text-primary hover:underline" href={SETUP_WIN}>coruja-agent-setup.exe</a> (abra como administrador; se o Windows avisar que o aplicativo não é reconhecido, clique em <b>Mais informações › Executar assim mesmo</b>).</li>
          <li>No assistente, cole o <b>token</b> e confira a porta <b>{port}</b>:<div className="mt-1.5"><CopyBox text={c.token} /></div></li>
          <li>Deixe marcada a regra do <b>Firewall do Windows</b>: ela libera a porta <b>{port}</b> para o Server conectar. Se houver outro firewall ou um redirecionamento de porta no caminho, libere a porta nele também.</li>
          <li>Concluído o assistente, o agente já está rodando: avance aqui para conectar.</li>
        </ol>
        <details className="text-muted">
          <summary className="cursor-pointer select-none">Instalar sem perguntas (PowerShell como administrador, para várias máquinas)</summary>
          <div className="mt-2"><CopyBox text={winCmd} /></div>
          <p className="mt-1 text-xs">Acrescente <code>/SEMFIREWALL</code> para não criar a regra no Firewall do Windows.</p>
        </details>
        <ul className="list-disc space-y-1 pl-5 text-muted">
          <li>O agente salva pastas e arquivos (inclusive os abertos, pela <b>cópia de sombra</b> do Windows) e roteadores MikroTik. Bancos de dados no Windows chegam numa versão seguinte.</li>
          <li>Configuração, backups locais e log ficam em <code>C:\ProgramData\Coruja Backup\Agente</code>. O serviço é o <b>Coruja Backup - Agente</b>.</li>
        </ul>
      </>)}
      {method && !win && (<>
        <div>
          <div className="mb-1 font-medium">{method === 'compose' ? 'Cole esta stack no Portainer (ou salve como docker-compose.yml e rode docker compose up -d)' : pkg ? 'Com o pacote coruja-agent instalado, rode na máquina do agente:' : 'Rode este comando na máquina do agente'}</div>
          <CopyBox text={text[method]} />
        </div>
        {pkg ? (<>
        <p className="rounded-lg border border-accent/50 bg-accent/10 px-3 py-2">⚠ O comando acima já libera a porta <b>{port}/tcp</b> no firewalld ou no ufw. Se houver outro firewall ou um redirecionamento de porta no caminho, libere-a nele também: é por ela que o Server conecta em <span className="font-mono">{c.address}</span>.</p>
        <ul className="list-disc space-y-1 pl-5 text-muted">
          <li>Ainda não instalou o pacote? Veja como no <a className="text-primary hover:underline" href={GUIA_PACOTE} target="_blank" rel="noopener noreferrer">guia de instalação</a> (repositório APT e YUM: <code>apt-get install coruja-agent</code> / <code>yum install coruja-agent</code>).</li>
          <li><b>Sem Docker</b>, bancos em contêiner e o teste de restauração real ficam indisponíveis. Bancos <b>pela rede</b> usam os clientes instalados na máquina (<code>mysqldump</code>, <code>pg_dump</code> ou <code>mongodump</code>). Log: <code>sudo journalctl -u coruja-agent -f</code>.</li>
        </ul>
        </>        ) : (
        <ul className="list-disc space-y-1 pl-5 text-muted">
          <li>Libere a porta <b>{port}</b> desta máquina no firewall (e no redirecionamento de portas, se houver): é por ela que o Server conecta em <span className="font-mono">{c.address}</span>.</li>
          <li>O agente lê os arquivos em <code>/host</code> (somente leitura). <code>/host-rw</code> só é usado para gravar o backup local na pasta escolhida no job.</li>
          <li>Os backups locais ficam em <code>/srv/coruja-backups</code> (pode trocar a pasta antes de subir).</li>
          <li>O acesso ao Docker (<code>/var/run/docker.sock</code>) é <b>obrigatório</b>: sem ele o agente não sobe. Ele permite o dump dentro dos contêineres de banco e o teste de restauração.</li>
        </ul>
        )}
        <details className="text-muted">
          <summary className="cursor-pointer select-none">Ver só o token</summary>
          <div className="mt-2"><CopyBox text={c.token} /></div>
        </details>
      </>)}
    </div>
  )
}
