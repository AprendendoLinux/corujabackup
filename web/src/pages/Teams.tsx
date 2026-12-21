// Equipes (0.0.87): cada equipe junta agentes, storages e pessoas, sem nada compartilhado (cada agente e cada storage
// ficam em uma equipe só; os jobs seguem o agente). Quem não enxerga "todas as equipes" vê e gerencia só o que é das equipes dele; o administrador vê tudo.
import { useCallback, useEffect, useState } from 'react'
import { Agent, ApiError, CloudAccount, Job, Team, User, api, userName } from '../api'
import { Actions, Badge, Button, Card, ErrorBox, Field, IconButton, Input, Modal } from '../ui'
import { IdChecks } from './Owners'
import { confirmar } from '../Dialogs'
import Icon from '../Icon'

export default function Teams() {
  const [teams, setTeams] = useState<Team[]>([])
  const [agents, setAgents] = useState<Agent[]>([])
  const [clouds, setClouds] = useState<CloudAccount[]>([])
  const [users, setUsers] = useState<User[]>([])
  const [jobs, setJobs] = useState<Job[]>([])
  const [err, setErr] = useState('')
  const [edit, setEdit] = useState<Team | 'new' | null>(null)
  const load = useCallback(() => {
    Promise.all([
      api<{ teams: Team[] }>('GET', '/api/teams'), api<{ agents: Agent[] }>('GET', '/api/agents'),
      api<{ accounts: CloudAccount[] }>('GET', '/api/clouds'), api<{ users: User[] }>('GET', '/api/users'), api<{ jobs: Job[] }>('GET', '/api/jobs'),
    ]).then(([t, a, c, u, j]) => { setTeams(t.teams); setAgents(a.agents.filter((x) => !x.revoked_at)); setClouds(c.accounts); setUsers(u.users); setJobs(j.jobs); setErr('') })
      .catch((x) => setErr((x as ApiError).message))
  }, [])
  useEffect(load, [load])
  const names = (ids: number[], from: { id: number; name: string }[]) => from.filter((x) => ids.includes(x.id)).map((x) => x.name)
  const remove = async (t: Team) => await confirmar({
    title: `Excluir a equipe ${t.name}?`, danger: true,
    message: 'Os agentes dela ficam sem equipe (só quem enxerga todas as equipes os vê) e as pessoas dela deixam de ver o que era da equipe. Nada é apagado dos backups.',
  }) && api('DELETE', `/api/teams/${t.id}`).then(load).catch((x) => setErr((x as ApiError).message))
  const loose = agents.filter((a) => !a.team_id)
  const looseClouds = clouds.filter((c) => !teams.some((t) => t.cloud_ids.includes(c.id)))

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-3xl text-sm text-muted">Cada equipe junta agentes, storages e pessoas. Quem é de uma equipe vê e gerencia só os agentes dela, os jobs, o histórico e as restaurações desses agentes, e os storages da equipe. O administrador e quem tem <b>Todas as equipes</b> veem tudo. Nada é compartilhado: cada agente e cada storage ficam em uma equipe só.</p>
        <Button onClick={() => setEdit('new')}>+ Nova equipe</Button>
      </div>
      <ErrorBox message={err} />
      {teams.length === 0
        ? <Card><p className="text-sm text-muted">Nenhuma equipe ainda. Sem equipes, todo mundo vê tudo, como antes.</p></Card>
        : <div className="grid gap-3 lg:grid-cols-2">
          {teams.map((t) => (
            <Card key={t.id} className="space-y-2">
              <div className="flex items-start justify-between gap-2">
                <h3 className="flex items-center gap-2 font-semibold"><Icon name="usuarios" size={18} />{t.name}</h3>
                <Actions>
                  <IconButton icon="editar" label="Editar a equipe" onClick={() => setEdit(t)} />
                  <IconButton icon="excluir" tone="danger" label="Excluir a equipe" onClick={() => remove(t)} />
                </Actions>
              </div>
              <Line label="Agentes" items={names(t.agent_ids, agents)} />
              <Line label="Storages" items={names(t.cloud_ids, clouds)} />
              <Line label="Pessoas" items={users.filter((u) => t.member_ids.includes(u.id)).map((u) => userName(u) + (u.all_teams !== false && u.role !== 'admin' ? ' (vê todas)' : ''))} />
            </Card>
          ))}
        </div>}
      {teams.length > 0 && loose.length > 0 && <p className="text-xs text-muted">Sem equipe: {loose.map((a) => a.name).join(', ')}. Só o administrador e quem tem “Todas as equipes” veem esses agentes.</p>}
      {teams.length > 0 && looseClouds.length > 0 && <p className="text-xs text-muted">Storages sem equipe: {looseClouds.map((c) => c.name).join(', ')}.</p>}
      {edit && <TeamForm team={edit === 'new' ? null : edit} teams={teams} agents={agents} clouds={clouds} users={users} jobs={jobs} onClose={() => setEdit(null)} onSaved={() => { setEdit(null); load() }} />}
    </div>
  )
}

function Line({ label, items }: { label: string; items: string[] }) {
  return <div className="text-sm"><span className="text-muted">{label}: </span>{items.length ? items.join(', ') : <span className="text-muted">nenhum</span>}</div>
}

function TeamForm({ team, teams, agents, clouds, users, jobs, onClose, onSaved }: {
  team: Team | null; teams: Team[]; agents: Agent[]; clouds: CloudAccount[]; users: User[]; jobs: Job[]; onClose: () => void; onSaved: () => void
}) {
  const [name, setName] = useState(team?.name ?? '')
  const [agentIDs, setAgentIDs] = useState<number[]>(team?.agent_ids ?? [])
  const [cloudIDs, setCloudIDs] = useState<number[]>(team?.cloud_ids ?? [])
  const [memberIDs, setMemberIDs] = useState<number[]>(team?.member_ids ?? [])
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const teamOf = (a: Agent) => teams.find((t) => t.id === a.team_id && t.id !== team?.id)
  const cloudTeam = (id: number) => teams.find((t) => t.id !== team?.id && t.cloud_ids.includes(id))
  // storages usados pelos jobs dos agentes marcados (o principal e as cópias) que ficariam fora da equipe
  const used = new Set<number>()
  jobs.filter((j) => agentIDs.includes(j.agent_id)).forEach((j) => { if (j.cloud_account_id) used.add(j.cloud_account_id); (j.copies ?? []).forEach((c) => used.add(c.cloud_account_id)) })
  const missing = clouds.filter((c) => used.has(c.id) && !cloudIDs.includes(c.id))
  const movedClouds = clouds.filter((c) => cloudIDs.includes(c.id) && cloudTeam(c.id))
  const people = users.filter((u) => u.role !== 'admin')
  const save = async () => {
    if (name.trim().length < 2) return setErr('Dê um nome à equipe (pelo menos 2 caracteres).')
    setBusy(true)
    const body = { name: name.trim(), agent_ids: agentIDs, cloud_ids: cloudIDs, member_ids: memberIDs }
    try { await (team ? api('PUT', `/api/teams/${team.id}`, body) : api('POST', '/api/teams', body)); onSaved() } catch (x) { setErr((x as ApiError).message); setBusy(false) }
  }
  const moved = agents.filter((a) => agentIDs.includes(a.id) && teamOf(a))
  const seesAll = people.filter((u) => memberIDs.includes(u.id) && u.all_teams !== false)
  return (
    <Modal wide title={team ? `Equipe ${team.name}` : 'Nova equipe'} onClose={onClose}>
      <div className="space-y-4">
        <Field label="Nome"><Input autoFocus maxLength={100} value={name} onChange={(e) => setName(e.target.value)} placeholder="Ex.: Filial Campinas" /></Field>
        <Field label="Agentes" hint="Os jobs, o histórico e as restaurações desses agentes vão junto.">
          <div className="rounded-lg border border-border p-2">{agents.length
            ? <IdChecks items={agents.map((a) => ({ id: a.id, name: a.name, note: teamOf(a) ? `(hoje em ${teamOf(a)!.name})` : undefined }))} value={agentIDs} onChange={setAgentIDs} />
            : <p className="text-sm text-muted">Nenhum agente cadastrado.</p>}</div>
        </Field>
        {moved.length > 0 && <p className="text-xs text-accent">Ao salvar, {moved.map((a) => a.name).join(', ')} {moved.length > 1 ? 'saem das equipes em que estão' : 'sai da equipe em que está'}: um agente fica em uma equipe só.</p>}
        <Field label="Storages" hint="Onde a equipe guarda os backups. Ela vê e usa só estes.">
          <div className="rounded-lg border border-border p-2">{clouds.length
            ? <IdChecks items={clouds.map((c) => ({ id: c.id, name: c.name, note: cloudTeam(c.id) ? `(hoje em ${cloudTeam(c.id)!.name})` : undefined }))} value={cloudIDs} onChange={setCloudIDs} />
            : <p className="text-sm text-muted">Nenhum storage cadastrado.</p>}</div>
        </Field>
        {movedClouds.length > 0 && <p className="text-xs text-accent">Ao salvar, {movedClouds.map((c) => c.name).join(', ')} {movedClouds.length > 1 ? 'saem das equipes em que estão' : 'sai da equipe em que está'}: um storage fica em uma equipe só.</p>}
        {missing.length > 0 && <p className="text-xs text-accent">Os jobs dos agentes marcados gravam também em {missing.map((c) => c.name).join(', ')}, que não {missing.length > 1 ? 'estão' : 'está'} na equipe: a equipe não {missing.length > 1 ? 'os' : 'o'} verá. Marque {missing.length > 1 ? 'esses storages' : 'esse storage'} ou mude o storage desses jobs.</p>}
        <Field label="Pessoas" hint="O perfil (operador ou somente leitura) continua o de cada um. Administradores veem tudo e não entram aqui.">
          <div className="rounded-lg border border-border p-2">{people.length
            ? <IdChecks items={people.map((u) => ({ id: u.id, name: userName(u), note: u.all_teams !== false ? '(vê todas)' : undefined }))} value={memberIDs} onChange={setMemberIDs} />
            : <p className="text-sm text-muted">Nenhum operador ou usuário somente leitura.</p>}</div>
        </Field>
        {seesAll.length > 0 && <p className="text-xs text-accent">{seesAll.map((u) => userName(u)).join(', ')} {seesAll.length > 1 ? 'ainda veem' : 'ainda vê'} todas as equipes. Para limitar à equipe, mude o acesso em Usuários (coluna Equipes).</p>}
        <ErrorBox message={err} />
        <div className="flex justify-end gap-2">
          <Button variant="ghost" onClick={onClose}>Cancelar</Button>
          <Button onClick={save} disabled={busy}>{busy ? 'Salvando…' : 'Salvar'}</Button>
        </div>
      </div>
    </Modal>
  )
}

/** As equipes que um usuário enxerga, na lista de Usuários; o administrador muda por aqui. */
export function UserTeamsCell({ user, teams, onChange }: { user: User; teams: Team[]; onChange: () => void }) {
  const [open, setOpen] = useState(false)
  if (user.role === 'admin') return <span className="text-muted">Todas (administrador)</span>
  const mine = teams.filter((t) => t.member_ids.includes(user.id))
  const label = user.all_teams !== false ? 'Todas as equipes' : mine.length ? mine.map((t) => t.name).join(', ') : 'Nenhuma'
  return (
    <>
      <button type="button" className="text-left hover:text-accent hover:underline" onClick={() => setOpen(true)} title="Mudar o que este usuário enxerga">
        {user.all_teams === false && mine.length === 0 ? <Badge tone="warn">Nenhuma</Badge> : label}
      </button>
      {open && <UserTeamsForm user={user} teams={teams} mine={mine.map((t) => t.id)} onClose={() => setOpen(false)} onSaved={() => { setOpen(false); onChange() }} />}
    </>
  )
}

function UserTeamsForm({ user, teams, mine, onClose, onSaved }: { user: User; teams: Team[]; mine: number[]; onClose: () => void; onSaved: () => void }) {
  const [all, setAll] = useState(user.all_teams !== false)
  const [sel, setSel] = useState<number[]>(mine)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const save = async () => {
    setBusy(true)
    try { await api('PUT', `/api/users/${user.id}/teams`, { all_teams: all, team_ids: sel }); onSaved() } catch (x) { setErr((x as ApiError).message); setBusy(false) }
  }
  return (
    <Modal title={`O que ${userName(user)} enxerga`} onClose={onClose}>
      <div className="space-y-3">
        <label className="flex cursor-pointer items-start gap-2.5 rounded-lg border border-border p-3 text-sm">
          <input type="radio" className="mt-0.5" checked={all} onChange={() => setAll(true)} />
          <span><b>Todas as equipes</b><span className="block text-xs text-muted">Vê todos os agentes, jobs e storages, como antes das equipes.</span></span>
        </label>
        <label className="flex cursor-pointer items-start gap-2.5 rounded-lg border border-border p-3 text-sm">
          <input type="radio" className="mt-0.5" checked={!all} onChange={() => setAll(false)} />
          <span><b>Só as equipes marcadas</b><span className="block text-xs text-muted">Vê e gerencia só os agentes e storages delas. Sem nenhuma marcada, não vê nada.</span></span>
        </label>
        {!all && (teams.length
          ? <div className="rounded-lg border border-border p-2"><IdChecks items={teams.map((t) => ({ id: t.id, name: t.name }))} value={sel} onChange={setSel} /></div>
          : <p className="text-sm text-accent">Nenhuma equipe criada ainda: crie na aba Equipes.</p>)}
        <p className="text-xs text-muted">O perfil ({user.role === 'operator' ? 'operador' : 'somente leitura'}) continua valendo dentro das equipes. As telas de administração (Notificações, Segurança, Sistema, Auditoria e Usuários) continuam só para administradores.</p>
        <ErrorBox message={err} />
        <div className="flex justify-end gap-2">
          <Button variant="ghost" onClick={onClose}>Cancelar</Button>
          <Button onClick={save} disabled={busy}>{busy ? 'Salvando…' : 'Salvar'}</Button>
        </div>
      </div>
    </Modal>
  )
}
