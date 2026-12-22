// Caminhos do agente para Windows (0.0.91). O agente fala sempre em caminhos com "/", e a unidade é a primeira parte:
// C:\Users\ana chega como /C/Users/ana (e, dentro do backup, como C/Users/ana). Aqui eles são mostrados do jeito do
// Windows, e o que a pessoa digita (C:\Dados) volta para o formato do agente.

const winAgents = new Set<number>()

/** Guarda quais agentes são Windows (chamado com a lista de /api/agents). */
export function rememberAgents(list: { id: number; os?: string }[]) {
  for (const a of list) {
    if (a.os === 'windows') winAgents.add(a.id)
    else winAgents.delete(a.id)
  }
}

export const isWinAgent = (id?: number | string) => !!id && winAgents.has(Number(id))

/** /C/Users/ana (ou C/Users/ana, como dentro do backup) → C:\Users\ana; /C → C:\; "/" → Este computador. Em agente
 * Linux, devolve o caminho como está. */
export function showPath(p: string, win: boolean): string {
  if (!win || !p) return p
  if (p === '/') return 'Este computador'
  const m = /^\/?([A-Za-z])(\/.*)?$/.exec(p)
  if (m) return `${m[1].toUpperCase()}:${(m[2] ?? '/').replace(/\//g, '\\')}`
  return p.replace(/\//g, '\\')
}

/** O que a pessoa digitou (C:\Dados ou C:/Dados) no formato do agente: /C/Dados. */
export function toLogical(p: string, win: boolean): string {
  if (!win) return p
  const m = /^([A-Za-z]):[\\/]?(.*)$/.exec(p.trim())
  if (m) return `/${m[1].toUpperCase()}${m[2] ? '/' + m[2].replace(/\\/g, '/') : ''}`
  return p.replace(/\\/g, '/')
}
