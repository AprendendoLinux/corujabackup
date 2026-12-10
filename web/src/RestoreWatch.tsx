// Acompanhamento de uma restauração (0.0.65): a mesma barra dos backups (fase, %, quantidade, velocidade e tempo que
// falta), o log ao vivo, o botão Cancelar e o link para o registro no Histórico.
import { useEffect, useRef, useState } from 'react'
import { Restore, RunLog, api, ApiError } from './api'
import { FailureDetails, RunProgress } from './Progress'
import { Button, Spinner } from './ui'
import { confirmar } from './Dialogs'

export function useRestore(id: number | null) {
  const [x, setX] = useState<Restore | null>(null)
  const [logs, setLogs] = useState<RunLog[]>([])
  const last = useRef(0)
  useEffect(() => {
    setX(null); setLogs([]); last.current = 0
    if (!id) return
    let vivo = true
    let timer = 0
    const tick = async () => {
      try {
        const d = await api<{ restore: Restore; logs: RunLog[] }>('GET', `/api/restores/${id}?after=${last.current}`)
        if (!vivo) return
        setX(d.restore)
        if (d.logs.length) { last.current = d.logs[d.logs.length - 1].seq; setLogs((l) => [...l, ...d.logs]) }
        if (d.restore.status === 'running' || d.restore.status === 'queued') timer = window.setTimeout(tick, 1500)
      } catch { if (vivo) timer = window.setTimeout(tick, 4000) }
    }
    tick()
    return () => { vivo = false; clearTimeout(timer) }
  }, [id])
  return { x, logs }
}

export function restoreActive(s?: string) { return s === 'running' || s === 'queued' }

export async function cancelRestore(x: Restore, onErr: (m: string) => void) {
  const mt = x.kind === 'mikrotik'
  if (!(await confirmar({ title: 'Cancelar a restauração?', message: mt ? 'O que já foi enviado ao roteador fica lá. Se ele já estiver aplicando a configuração, não há como interromper.' : 'O que já foi restaurado fica onde está (a pasta de restauração fica incompleta). Nada é desfeito.', confirmLabel: 'Cancelar a restauração', danger: true }))) return
  try { await api('POST', `/api/restores/${x.id}/cancel`) } catch (e) { onErr((e as ApiError).message) }
}

/** Painel de acompanhamento: id da restauração devolvido pela API. done: chamado uma vez, ao terminar. */
export function RestoreWatch({ id, okText, onDone }: { id: number; okText?: React.ReactNode; onDone?: (status: string) => void }) {
  const { x, logs } = useRestore(id)
  const [err, setErr] = useState('')
  const told = useRef(false)
  const box = useRef<HTMLDivElement>(null)
  useEffect(() => { if (x && !restoreActive(x.status) && !told.current) { told.current = true; onDone?.(x.status) } }, [x, onDone])
  useEffect(() => { box.current?.scrollTo({ top: box.current.scrollHeight }) }, [logs.length])
  const active = !x || restoreActive(x.status)
  return (
    <div className="space-y-3">
      {active && (
        <div className="rounded-lg border border-border p-3">
          {x && x.status === 'running' ? <RunProgress run={{ status: 'running', phase: x.phase, progress_pct: x.progress_pct, progress: x.progress, cancel_requested: x.cancel_requested }} />
            : <span className="inline-flex items-center gap-2 text-sm text-muted"><Spinner /> Aguardando o agente…</span>}
          {x && (
            <div className="mt-2 flex flex-wrap items-center gap-3">
              {x.cancel_requested ? <span className="inline-flex items-center gap-1.5 text-xs text-danger"><Spinner /> Cancelando…</span>
                : !(x.kind === 'mikrotik' && x.phase === 'rebooting') && <Button variant="ghost" onClick={() => cancelRestore(x, setErr)}>Cancelar</Button>}
              {err && <span className="text-xs text-danger">{err}</span>}
            </div>
          )}
        </div>
      )}
      <div ref={box} className="max-h-56 overflow-y-auto rounded-lg bg-bg p-3 font-mono text-xs" aria-live="polite">
        {logs.map((l) => <div key={l.seq} className={l.level === 'error' ? 'text-danger' : l.level === 'warn' ? 'text-accent' : ''}>{l.text}</div>)}
      </div>
      {x?.status === 'ok' && <div className="rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-sm text-ok">{okText ?? 'Restauração concluída.'}</div>}
      {x?.status === 'canceled' && <div className="rounded-lg border border-border bg-bg px-3 py-2 text-sm text-muted">Restauração cancelada. O que já tinha sido restaurado ficou onde está.</div>}
      {x?.status === 'failed' && <FailureDetails status="failed" error={x.error || 'a restauração falhou'} />}
      <p className="text-xs text-muted">Registro <b>#{id}</b>: <a className="text-primary hover:underline" href={`#/historico?restauracao=${id}`}>ver no Histórico</a> (aba Restaurações).</p>
    </div>
  )
}
