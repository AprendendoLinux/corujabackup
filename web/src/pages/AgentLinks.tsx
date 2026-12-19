// Vínculos entre agentes e destinatários (0.0.84): cada destinatário de um agente escolhe o que recebe dele: agente
// offline, falhas, avisos e/ou sucessos dos jobs. Usado no sino do agente (Agentes), no destinatário e na Estratégia.

export type AgentLink = { agent_id: number; channel_id: number; events: string[] | null } // null = segue a estratégia
export type LinksView = { links: AgentLink[]; strategy_events: string[] }

export const LINK_EVENTS: [string, string, string][] = [
  ['offline', 'Offline', 'O agente parou de dar sinal (no prazo da Estratégia)'],
  ['failed', 'Falhas', 'Backup com falha ou perdido'],
  ['warning', 'Avisos', 'Backup concluído com alerta'],
  ['ok', 'Sucessos', 'Backup concluído sem problemas'],
]
// o que um destinatário novo recebe, até a pessoa mudar
export const DEFAULT_LINK_EVENTS = ['offline', 'failed', 'warning']

/** resolve devolve o que o vínculo recebe de fato (o que nunca foi editado segue a estratégia: offline + os eventos dela). */
export function resolve(ev: string[] | null, strategy: string[]): string[] {
  return ev ?? ['offline', ...strategy.filter((x) => x !== 'offline')]
}

export function eventsText(ev: string[]): string {
  return LINK_EVENTS.filter(([k]) => ev.includes(k)).map(([, l]) => l.toLowerCase()).join(', ')
}

/** EventChips: o que um vínculo recebe, em botões de marcar. */
export function EventChips({ value, onChange }: { value: string[]; onChange: (v: string[]) => void }) {
  return (
    <div className="flex flex-wrap gap-1.5">
      {LINK_EVENTS.map(([k, label, hint]) => {
        const on = value.includes(k)
        return (
          <label key={k} title={hint} className={`flex cursor-pointer items-center gap-1.5 rounded-md border px-2 py-0.5 text-xs ${on ? 'border-primary bg-primary/10' : 'border-border text-muted'}`}>
            <input type="checkbox" className="h-3 w-3" checked={on} onChange={() => onChange(on ? value.filter((x) => x !== k) : [...value, k])} />{label}
          </label>
        )
      })}
    </div>
  )
}

export type LinkRow = { id: number; name: string; note?: string }

/**
 * LinkRows: a lista de agentes (ou de destinatários) com a marca de "vinculado" e, para cada um marcado, o que recebe.
 * value: id -> eventos (só os marcados).
 */
export function LinkRows({ rows, value, onChange, empty }: { rows: LinkRow[]; value: Record<number, string[]>; onChange: (v: Record<number, string[]>) => void; empty: string }) {
  if (rows.length === 0) return <p className="text-sm text-muted">{empty}</p>
  const set = (id: number, ev: string[] | undefined) => {
    const next = { ...value }
    if (ev === undefined) delete next[id]
    else next[id] = ev
    onChange(next)
  }
  return (
    <div className="divide-y divide-border rounded-lg border border-border">
      {rows.map((r) => {
        const ev = value[r.id]
        return (
          <div key={r.id} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1.5 px-3 py-2 text-sm">
            <label className="flex min-w-0 cursor-pointer items-center gap-2">
              <input type="checkbox" checked={ev !== undefined} onChange={() => set(r.id, ev !== undefined ? undefined : DEFAULT_LINK_EVENTS)} />
              <span className="min-w-0 truncate">{r.name}</span>
              {r.note && <span className="shrink-0 text-xs text-muted">{r.note}</span>}
            </label>
            {ev !== undefined && <EventChips value={ev} onChange={(v) => set(r.id, v)} />}
          </div>
        )
      })}
    </div>
  )
}

/**
 * linksToSave transforma a escolha da tela nos vínculos da API. Um vínculo que segue a estratégia e não foi mexido
 * continua seguindo (events null), para não mudar sozinho o que ele recebe.
 */
export function linksToSave(value: Record<number, string[]>, initial: Record<number, string[]>, legacy: Set<number>): { id: number; events: string[] | null }[] {
  return Object.entries(value).map(([k, ev]) => {
    const id = Number(k)
    const same = legacy.has(id) && initial[id] !== undefined && ev.length === initial[id].length && ev.every((x) => initial[id].includes(x))
    return { id, events: same ? null : ev }
  })
}

/** emptyChoice diz se algum vínculo marcado ficou sem nenhum evento. */
export function emptyChoice(value: Record<number, string[]>): boolean {
  return Object.values(value).some((ev) => ev.length === 0)
}
