// Responsáveis (0.0.85): os destinatários responsáveis por cada agente e por cada roteador MikroTik com backup
// individual. Recebem o aviso de offline e o de que o agente voltou, e têm aquelas máquinas nos resumos deles.
import { Agent, Channel, Job } from '../api'

/** OwnersView: responsáveis por agente e por roteador (job MikroTik individual), pelo id em texto. */
export type OwnersView = { agents: Record<string, number[]>; routers: Record<string, number[]> }
export const emptyOwners: OwnersView = { agents: {}, routers: {} }

/** ownersOf devolve os responsáveis (destinatários) de um agente ou roteador. */
export function ownersOf(map: Record<string, number[]>, id: number, channels: Channel[]): Channel[] {
  const ids = map[String(id)] ?? []
  return channels.filter((c) => ids.includes(c.id))
}

/** ownedBy devolve os ids (agentes ou roteadores) de que um destinatário é responsável. */
export function ownedBy(map: Record<string, number[]>, channelID: number): number[] {
  return Object.entries(map).filter(([, chans]) => chans.includes(channelID)).map(([id]) => Number(id))
}

/** isRouter diz se o job é um roteador com sino próprio (MikroTik individual, fora de um job com etapas). */
export const isRouter = (j: Job) => j.kind === 'mikrotik' && !j.parent_id

/** IdChecks: uma lista de marcar (agentes ou roteadores). */
export function IdChecks({ items, value, onChange }: { items: { id: number; name: string; note?: string }[]; value: number[]; onChange: (v: number[]) => void }) {
  const toggle = (id: number) => onChange(value.includes(id) ? value.filter((x) => x !== id) : [...value, id])
  return (
    <div className="grid gap-1 sm:grid-cols-2">
      {items.map((x) => (
        <label key={x.id} className="flex min-w-0 items-center gap-2 rounded-md px-1 py-1 text-sm hover:bg-bg">
          <input type="checkbox" checked={value.includes(x.id)} onChange={() => toggle(x.id)} />
          <span className="min-w-0 truncate">{x.name}</span>
          {x.note && <span className="shrink-0 text-xs text-muted">{x.note}</span>}
        </label>
      ))}
    </div>
  )
}

/** OwnedPicker: os agentes e os roteadores de que um destinatário é responsável (no formulário do destinatário). */
export function OwnedPicker({ agents, routers, agentIDs, routerIDs, onAgents, onRouters }: {
  agents: Agent[]; routers: Job[]; agentIDs: number[]; routerIDs: number[]; onAgents: (v: number[]) => void; onRouters: (v: number[]) => void
}) {
  const live = agents.filter((a) => !a.revoked_at)
  if (live.length === 0 && routers.length === 0) return <p className="text-sm text-muted">Nenhum agente cadastrado ainda.</p>
  return (
    <div className="space-y-2 rounded-lg border border-border p-2">
      {live.length > 0 && <>
        <p className="px-1 text-xs font-medium uppercase tracking-wide text-muted">Agentes</p>
        <IdChecks items={live.map((a) => ({ id: a.id, name: a.name, note: a.paused_at ? '(pausado)' : undefined }))} value={agentIDs} onChange={onAgents} />
      </>}
      {routers.length > 0 && <>
        <p className="px-1 pt-1 text-xs font-medium uppercase tracking-wide text-muted">Roteadores MikroTik (backup individual)</p>
        <IdChecks items={routers.map((j) => ({ id: j.id, name: j.name, note: `por ${j.agent_name}` }))} value={routerIDs} onChange={onRouters} />
      </>}
    </div>
  )
}
