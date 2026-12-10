// Seletor com busca (0.0.64): um botão que mostra a escolha e abre uma lista filtrável, agrupada, com teclado
// (↑ ↓ Enter Esc). Escala para centenas de opções sem virar um muro de botões.
import { ReactNode, useEffect, useId, useMemo, useRef, useState } from 'react'

export type ComboOption = {
  id: number
  label: string
  /** Linha de baixo (detalhes); entra na busca. */
  hint?: string
  group?: string
  /** Bolinha à esquerda: conectado (ok) ou não (off). */
  dot?: 'ok' | 'off'
  /** Algo errado (ex.: último backup falhou): a linha de detalhes fica vermelha, com ⚠. */
  warn?: boolean
  /** Etiqueta à direita (ex.: "desativado"). */
  tag?: ReactNode
  /** Texto extra só para a busca. */
  search?: string
}

const norm = (s: string) => s.normalize('NFD').replace(/[̀-ͯ]/g, '').toLowerCase()

function Dot({ dot }: { dot?: 'ok' | 'off' }) {
  if (!dot) return null
  return <span className={`h-2 w-2 shrink-0 rounded-full ${dot === 'ok' ? 'bg-ok' : 'bg-muted'}`} title={dot === 'ok' ? 'conectado' : 'desconectado'} aria-hidden />
}

function Lines({ o }: { o: ComboOption }) {
  return (
    <span className="min-w-0 flex-1">
      <span className="flex items-center gap-2">
        <Dot dot={o.dot} />
        <span className="truncate font-medium">{o.label}</span>
        {o.tag}
      </span>
      {o.hint && <span className={`block truncate text-xs ${o.warn ? 'text-danger' : 'text-muted'}`}>{o.warn ? '⚠ ' : ''}{o.hint}</span>}
    </span>
  )
}

export function Combo({ label, options, value, onChange, placeholder = 'Buscar…', empty = 'Nada encontrado.' }: {
  label: string
  options: ComboOption[]
  value: number
  onChange: (id: number) => void
  placeholder?: string
  empty?: string
}) {
  const [open, setOpen] = useState(false)
  const [q, setQ] = useState('')
  const [active, setActive] = useState(0)
  const box = useRef<HTMLDivElement>(null)
  const list = useRef<HTMLUListElement>(null)
  const btn = useRef<HTMLButtonElement>(null)
  const uid = useId()
  const current = options.find((o) => o.id === value)
  const shown = useMemo(() => {
    const t = norm(q.trim())
    return t ? options.filter((o) => norm(`${o.label} ${o.hint ?? ''} ${o.group ?? ''} ${o.search ?? ''}`).includes(t)) : options
  }, [options, q])

  // abre com a escolha atual destacada; fecha ao clicar fora
  useEffect(() => {
    if (!open) return
    setActive(Math.max(0, shown.findIndex((o) => o.id === value)))
    const out = (e: MouseEvent) => { if (!box.current?.contains(e.target as Node)) setOpen(false) }
    document.addEventListener('mousedown', out)
    return () => document.removeEventListener('mousedown', out)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])
  useEffect(() => { setActive(0) }, [q])
  useEffect(() => { list.current?.querySelector(`[data-i="${active}"]`)?.scrollIntoView({ block: 'nearest' }) }, [active, open])

  function pick(id: number) { onChange(id); setOpen(false); setQ(''); btn.current?.focus() }
  function key(e: React.KeyboardEvent) {
    if (e.key === 'ArrowDown') { e.preventDefault(); setActive((a) => Math.min(shown.length - 1, a + 1)) }
    else if (e.key === 'ArrowUp') { e.preventDefault(); setActive((a) => Math.max(0, a - 1)) }
    else if (e.key === 'Enter') { e.preventDefault(); if (shown[active]) pick(shown[active].id) }
    else if (e.key === 'Escape') { e.preventDefault(); setOpen(false); setQ(''); btn.current?.focus() }
  }

  let lastGroup: string | undefined
  return (
    <div ref={box} className="relative min-w-0">
      <div id={`${uid}-l`} className="mb-1 text-xs font-medium text-muted">{label}</div>
      <button ref={btn} type="button" aria-haspopup="listbox" aria-expanded={open} aria-labelledby={`${uid}-l ${uid}-v`} onClick={() => setOpen(!open)}
        className={`flex w-full items-center gap-2 rounded-lg border bg-surface px-3 py-2 text-left transition ${open ? 'border-primary ring-1 ring-primary' : 'border-border hover:border-primary'}`}>
        <span id={`${uid}-v`} className="min-w-0 flex-1">{current ? <Lines o={current} /> : <span className="text-muted">Escolha…</span>}</span>
        <span aria-hidden className="shrink-0 text-muted">▾</span>
      </button>
      {open && (
        <div className="absolute left-0 right-0 z-30 mt-1 rounded-xl border border-border bg-surface p-2 shadow-2xl">
          <input autoFocus value={q} onChange={(e) => setQ(e.target.value)} onKeyDown={key} placeholder={placeholder} aria-label={`Buscar: ${label}`}
            role="combobox" aria-expanded aria-controls={`${uid}-list`} aria-activedescendant={shown[active] ? `${uid}-o${shown[active].id}` : undefined}
            className="w-full rounded-lg border border-border bg-bg px-3 py-2 text-sm focus:border-primary focus:outline-none" />
          <div className="mt-1 px-1 text-xs text-muted" aria-live="polite">{q ? `${shown.length} de ${options.length}` : `${options.length} no total`}</div>
          <ul ref={list} id={`${uid}-list`} role="listbox" aria-label={label} className="scroll-fino mt-1 max-h-[22rem] overflow-y-auto">
            {shown.length === 0 && <li className="px-3 py-3 text-sm text-muted">{empty}</li>}
            {shown.map((o, i) => {
              const head = o.group && o.group !== lastGroup ? o.group : undefined
              lastGroup = o.group
              const on = o.id === value
              return (
                <li key={o.id} role="presentation">
                  {head && <div className="px-2 pb-1 pt-2 text-xs font-semibold uppercase tracking-wide text-muted">{head}</div>}
                  <div id={`${uid}-o${o.id}`} role="option" aria-selected={on} data-i={i} onMouseEnter={() => setActive(i)} onClick={() => pick(o.id)}
                    className={`flex cursor-pointer items-center gap-2 rounded-lg px-2.5 py-1.5 text-sm ${i === active ? 'bg-bg' : ''} ${on ? 'ring-1 ring-primary' : ''}`}>
                    <Lines o={o} />
                    {on && <span aria-hidden className="shrink-0 text-primary">✓</span>}
                  </div>
                </li>
              )
            })}
          </ul>
        </div>
      )}
    </div>
  )
}
