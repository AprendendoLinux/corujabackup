// Parar um backup em andamento (0.0.98): confirma, pergunta o que fazer com o que já foi copiado e pede ao agente.
// Usado na lista de Jobs e no detalhe da execução (Histórico).
import { Agent, api } from './api'
import { confirmar, escolher, Choice } from './Dialogs'
import { versionAtLeast } from './pages/NetDestination'

/** pasta: backup em pasta; arquivo: arquivo compactado (arquivos, bancos, MikroTik); misto: etapas de tipos diferentes. */
export type StopKind = 'pasta' | 'arquivo' | 'misto'

const KEEP_FROM = '0.0.98' // agentes anteriores ignoram "manter" e apagam

const CHOICES: Record<StopKind, Choice[]> = {
  pasta: [
    { id: 'keep', label: 'Manter o que já foi copiado', desc: 'A pasta incompleta fica no storage, e o próximo backup continua de onde este parou, sem copiar tudo de novo.' },
    { id: 'delete', label: 'Excluir o que já foi copiado', desc: 'A pasta incompleta é apagada do storage, e o próximo backup começa do zero.' },
  ],
  arquivo: [
    { id: 'keep', label: 'Manter o que já foi copiado', desc: 'Se o arquivo compactado já estava pronto e conferido (sendo enviado ao storage), ele fica guardado no agente. Um arquivo pela metade não serve para restaurar e é apagado de qualquer forma.' },
    { id: 'delete', label: 'Excluir o que já foi copiado', desc: 'Nada deste backup fica: o arquivo, pronto ou pela metade, é apagado.' },
  ],
  misto: [
    { id: 'keep', label: 'Manter o que já foi copiado', desc: 'Backup em pasta: a pasta incompleta fica no storage e o próximo continua dela. Arquivo compactado: fica no agente se já estava pronto e conferido.' },
    { id: 'delete', label: 'Excluir o que já foi copiado', desc: 'O que a etapa em andamento já copiou é apagado.' },
  ],
}

/** Devolve true se o pedido foi enviado ao agente (false: o usuário desistiu). Erros da API são lançados. */
export async function pararBackup(o: { runId: number; agentId: number; name: string; kind: StopKind; group?: boolean }): Promise<boolean> {
  let version = ''
  try {
    const r = await api<{ agents: Agent[] }>('GET', '/api/agents')
    version = r.agents.find((a) => a.id === o.agentId)?.agent_version ?? ''
  } catch { /* sem a lista, pergunta normalmente */ }
  const canKeep = versionAtLeast(version, KEEP_FROM)
  const ok = await confirmar({
    title: `Parar o backup "${o.name}"?`,
    message: <>
      O agente interrompe a execução em andamento, e ela fica no Histórico como <b>cancelada</b>. Os próximos backups seguem a agenda normalmente.
      {!canKeep && <span className="mt-2 block">Este agente está na versão {version}, que sempre apaga o que já foi copiado. Atualize-o para a {KEEP_FROM} ou mais nova para poder escolher manter.</span>}
    </>,
    confirmLabel: 'Sim, parar',
    danger: true,
    icon: 'parar',
  })
  if (!ok) return false
  let keep = false
  if (canKeep) {
    const v = await escolher({
      title: 'E o que já foi copiado?',
      message: o.group ? 'As etapas que já terminaram são backups completos e ficam. A escolha vale para a etapa em andamento.' : undefined,
      choices: CHOICES[o.kind],
      value: 'keep',
      confirmLabel: 'Parar o backup',
      icon: 'parar',
    })
    if (v === null) return false
    keep = v === 'keep'
  }
  await api('POST', `/api/runs/${o.runId}/cancel`, { keep })
  return true
}
