// Notificações por equipe (0.0.90): cada equipe tem os próprios remetentes, destinatários e resumos. O administrador vê
// tudo (e os itens "do sistema", sem equipe); o operador, só os das equipes dele.
import { createContext, useContext } from 'react'
import { Team } from '../api'
import { Field } from '../ui'

export type NotifyCtx = { isAdmin: boolean; teams: Team[] }
export const NotifyTeams = createContext<NotifyCtx>({ isAdmin: true, teams: [] })
export const useNotifyTeams = () => useContext(NotifyTeams)

/** Se o item novo precisa da escolha da equipe: administrador (com equipes) ou operador de mais de uma. */
export const needsPick = (c: NotifyCtx) => (c.isAdmin ? c.teams.length > 0 : c.teams.length > 1)
/** A equipe inicial do item novo: a única do operador; senão, nenhuma (do sistema, ou "escolha"). */
export const firstTeam = (c: NotifyCtx) => (!c.isAdmin && c.teams.length === 1 ? c.teams[0].id : 0)
/** Se o item da equipe "item" cabe na equipe "team" (o do sistema cabe em todas). */
export const fitsTeam = (item: number | undefined, team: number) => !item || item === team

const sel = 'w-full rounded-lg border border-border bg-surface px-3 py-2'

/** TeamPick: a equipe do item novo (some quando não há o que escolher). */
export function TeamPick({ value, onChange, what }: { value: number; onChange: (v: number) => void; what: string }) {
  const c = useNotifyTeams()
  if (!needsPick(c)) return null
  return (
    <Field label="Equipe" hint={c.isAdmin ? `Quem é da equipe vê e edita ${what}. Sem equipe, é do sistema: só os administradores veem.` : `Quem é da equipe vê e edita ${what}.`}>
      <select className={sel} value={value} onChange={(e) => onChange(Number(e.target.value))} aria-label="Equipe">
        <option value={0}>{c.isAdmin ? 'Sem equipe (do sistema)' : 'Escolha…'}</option>
        {c.teams.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
      </select>
    </Field>
  )
}

/** TeamChip: a equipe de um item, para quem vê mais de uma (o administrador vê também "do sistema"). */
export function TeamChip({ id }: { id?: number }) {
  const c = useNotifyTeams()
  if (!needsPick(c)) return null
  const name = id ? c.teams.find((t) => t.id === id)?.name ?? `equipe ${id}` : 'do sistema'
  return <span className="inline-flex items-center rounded-full border border-border px-2 py-0.5 text-xs text-muted" title={id ? 'A equipe deste item: só ela (e os administradores) vê' : 'Sem equipe: só os administradores veem'}>👥 {name}</span>
}
