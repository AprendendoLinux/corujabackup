import { fmtBytes } from './api'

/** Andamento detalhado de uma execução (0.0.60). total 0 = ainda sem total; unit diz o que done/total contam. */
export type RunProgressData = { done: number; total: number; unit?: 'bytes' | 'items' | 'steps' | 'seconds' | ''; detail?: string; rate?: number; eta?: number; step?: number; steps?: number }

type RunLike = { status: string; phase: string; progress_pct: number; progress?: RunProgressData; cancel_requested?: boolean; backup_kind?: string; bytes_source?: number; started_at?: string | null }

/** O que cada fase significa, do jeito que aparece na tela. */
export const PHASES: Record<string, string> = {
  archiving: 'Compactando os arquivos',
  copying_files: 'Copiando os arquivos',
  verifying: 'Conferindo o arquivo gerado',
  uploading: 'Enviando ao storage',
  remote_check: 'Relendo do storage para conferir',
  copying: 'Enviando à cópia',
  copy_check: 'Relendo da cópia para conferir',
  dumping: 'Exportando os bancos',
  restore_test: 'Teste de restauração',
  packing: 'Empacotando',
  exporting: 'Lendo o roteador',
  step: 'Etapa',
  // restaurações (0.0.65)
  fetching: 'Buscando no storage',
  cataloging: 'Montando a lista de arquivos',
  restoring: 'Restaurando os arquivos',
  restoring_db: 'Restaurando o banco',
  locating: 'Procurando os bancos no backup',
  creating_db: 'Criando o servidor de banco',
  sending: 'Enviando ao navegador',
  router: 'No roteador',
  rebooting: 'Aguardando o roteador reiniciar',
}

/** Percentual da fase em curso (null = sem total conhecido). Agentes antigos só informam o do envio. */
export function runPct(r: RunLike): number | null {
  const p = r.progress
  if (p && p.total > 0) return Math.min(100, Math.floor((Math.min(p.done, p.total) * 100) / p.total))
  if (!p && (r.phase === 'uploading' || r.phase === 'copying') && r.progress_pct > 0) return r.progress_pct
  return null
}

function fmtQty(n: number, unit?: string) {
  return unit === 'bytes' ? fmtBytes(n) : n.toLocaleString('pt-BR')
}

/** Tempo de espera, curto: "45 s", "1 min 20 s", "10 min". */
function fmtWait(s: number) {
  s = Math.max(0, Math.round(s))
  if (s < 60) return `${s} s`
  const m = Math.floor(s / 60), r = s % 60
  return r ? `${m} min ${r} s` : `${m} min`
}

/** O que já foi feito, conforme a unidade (0.0.69: passos de uma sequência e esperas com prazo). */
function fmtDone(p: RunProgressData) {
  if (p.unit === 'steps') return p.total > 0 ? `passo ${Math.min(p.done + 1, p.total)} de ${p.total}` : ''
  if (p.unit === 'seconds') return `aguardando há ${fmtWait(p.done)}${p.total > 0 ? ` · até ${fmtWait(p.total)}` : ''}`
  if (p.done <= 0 && p.total <= 0) return ''
  return p.total > 0 ? `${fmtQty(p.done, p.unit)} de ${fmtQty(p.total, p.unit)}` : `${fmtQty(p.done, p.unit)}${p.unit === 'bytes' ? ' lidos' : ''}`
}

function fmtRate(n: number, unit?: string) {
  if (!n) return ''
  if (unit === 'bytes') return n >= 1e6 ? `${(n / 1e6).toLocaleString('pt-BR', { maximumFractionDigits: n >= 1e8 ? 0 : 1 })} MB/s` : `${Math.round(n / 1e3)} kB/s`
  return `${n.toLocaleString('pt-BR')}/s`
}

/** Tempo decorrido, curto: "45 s", "12 min", "2h 05min". */
function fmtElapsed(s: number) {
  if (s < 60) return `${Math.round(s)} s`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m} min`
  return `${Math.floor(m / 60)}h ${String(m % 60).padStart(2, '0')}min`
}

export function fmtEta(s?: number) {
  if (!s || s <= 0) return ''
  if (s < 60) return 'menos de 1 min'
  const m = Math.round(s / 60)
  if (m < 60) return `~${m} min`
  const h = Math.floor(m / 60)
  return `~${h}h${m % 60 ? ` ${String(m % 60).padStart(2, '0')}min` : ''}`
}

/** Barra e textos do andamento. size "sm" para listas e cards; "md" para o detalhe da execução. */
export function RunProgress({ run, size = 'md' }: { run: RunLike; size?: 'sm' | 'md' }) {
  if (run.status === 'queued') return <div className="text-xs text-muted">aguardando o agente</div>
  const p = run.progress
  const pct = runPct(run)
  // incremental em pasta (0.0.93): o que não mudou só é ligado ao backup anterior, sem cópia; a barra conta a origem
  // inteira (o que já foi conferido) e o que é novo de verdade vem à parte, para não parecer que copia tudo
  const incDir = run.phase === 'copying_files' && run.backup_kind === 'incremental' && p?.unit === 'bytes'
  const label = incDir ? (size === 'sm' ? 'Conferindo (incremental)' : 'Conferindo os arquivos (incremental)') : PHASES[run.phase] ?? (run.phase ? run.phase : 'Iniciando')
  const step = p?.steps ? `Etapa ${p.step} de ${p.steps} · ` : ''
  const checked = incDir && p.total > 0 ? `${fmtBytes(Math.min(p.done, p.total))} de ${fmtBytes(p.total)} conferidos` : ''
  const fresh = incDir ? `${fmtBytes(run.bytes_source ?? 0)} novos copiados` : ''
  // na lista (compacta), o que é novo vem primeiro: é o que diz se o incremental está copiando pouco
  const qty = !p ? '' : checked ? (size === 'sm' ? `${fresh} · ${checked}` : `${checked} · ${fresh}`) : fmtDone(p)
  const timed = p?.unit === 'steps' || p?.unit === 'seconds' // sem velocidade nem estimativa: não fazem sentido
  const sm = size === 'sm'
  // na versão compacta (listas), o tempo que falta vem antes da velocidade, que é cortada quando não cabe
  // no incremental em pasta, o tempo que falta não tem como ser previsto (os arquivos sem mudança são só ligados, num
  // instante; os novos são copiados na velocidade do storage, e não se sabe quantos faltam): mostra há quanto tempo roda
  const since = incDir && run.started_at ? (Date.now() - new Date(run.started_at).getTime()) / 1000 : 0
  const eta = incDir ? (since > 0 ? `rodando há ${fmtElapsed(since)}` : '') : !timed && p?.eta ? `faltam ${fmtEta(p.eta)}` : ''
  const rate = timed ? '' : fmtRate(p?.rate ?? 0, p?.unit)
  const facts = (sm ? [qty, eta, rate] : [qty, rate, eta]).filter(Boolean).join(' · ')
  return (
    <div className={sm ? 'min-w-0' : 'space-y-1'} aria-live="polite">
      <div className={`flex items-baseline justify-between gap-2 ${sm ? 'text-xs text-muted' : 'text-sm'}`}>
        <span className="min-w-0 truncate">{step}<span className={sm ? '' : 'font-medium'}>{label}</span></span>
        {pct !== null && p?.unit !== 'seconds' && <span className={`shrink-0 tabular-nums ${sm ? '' : 'font-semibold'}`}>{pct}%</span>}
      </div>
      {p?.detail && <div className="truncate text-xs text-muted" title={p.detail}>{p.detail}</div>}
      <div className={`${sm ? 'mt-1 h-1' : 'h-2'} overflow-hidden rounded-full bg-border`} role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct ?? undefined} aria-label={label}>
        {pct !== null
          ? <div className="h-full rounded-full bg-primary transition-[width] duration-700" style={{ width: `${Math.max(pct, 1)}%` }} />
          : <div className="progresso-indeterminado h-full w-1/3 rounded-full bg-primary/70" />}
      </div>
      {facts && <div className={`text-xs tabular-nums text-muted ${sm ? 'mt-0.5 truncate' : ''}`} title={sm ? facts : undefined}>{facts}</div>}
    </div>
  )
}

/** Falha (ou aviso) com detalhes: o motivo, separado por etapa e por banco, e o que fazer. */
export function FailureDetails({ status, error, hint }: { status: string; error: string; hint?: string }) {
  if (!error) return null
  const danger = status === 'failed' || status === 'missed'
  // "2 etapa(s) com falha — a: motivo ‖ b: motivo" e "… : banco x: motivo | banco y: motivo"
  const [head, rest] = error.includes(' — ') && error.includes('‖') ? [error.slice(0, error.indexOf(' — ')), error.slice(error.indexOf(' — ') + 3)] : ['', error]
  const parts = rest.split('‖').map((s) => s.trim()).filter(Boolean)
  return (
    <div role={danger ? 'alert' : 'status'} className={`space-y-2 rounded-lg border px-3 py-2.5 text-sm ${danger ? 'border-danger/40 bg-danger/10' : 'border-accent/50 bg-accent/10'}`}>
      <div className={`font-semibold ${danger ? 'text-danger' : ''}`}>{head || (danger ? 'O que deu errado' : 'Atenção')}</div>
      <ul className="space-y-1.5">
        {parts.map((part, i) => {
          const items = part.split(' | ')
          return (
            <li key={i} className="break-words">
              {items.length > 1 ? (<>
                <div>{items[0]}</div>
                <ul className="mt-1 list-disc space-y-0.5 pl-5 text-xs">{items.slice(1).map((x, j) => <li key={j} className="font-mono">{x}</li>)}</ul>
              </>) : <span className={part.length > 120 ? 'text-[13px]' : ''}>{part}</span>}
            </li>
          )
        })}
      </ul>
      {hint && (
        <div className="rounded-md border-l-4 border-accent bg-surface px-3 py-2 text-text">
          <div className="text-xs font-semibold uppercase tracking-wide text-muted">O que fazer</div>
          {hint.split('\n').map((h, i) => <p key={i} className="mt-1">{h}</p>)}
        </div>
      )}
    </div>
  )
}
