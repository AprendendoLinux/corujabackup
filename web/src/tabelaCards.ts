// Tabelas no celular viram cartões (veja .tabela-cards no index.css): aqui cada célula recebe o nome da sua coluna
// (data-label), tirado do cabeçalho. Vale para todas as tabelas com a classe, inclusive as que mudam depois de abrir.

function label(table: HTMLTableElement) {
  const heads = [...table.querySelectorAll<HTMLTableCellElement>(':scope > thead > tr:last-child > th')]
  const names: string[] = []
  for (const th of heads) {
    const n = th.dataset.label ?? (th.textContent ?? '').trim()
    for (let i = 0; i < (th.colSpan || 1); i++) names.push(n)
  }
  for (const tr of table.querySelectorAll<HTMLTableRowElement>(':scope > tbody > tr')) {
    let col = 0
    for (const td of tr.cells) {
      const span = td.colSpan || 1
      const want = span > 1 ? '' : names[col] ?? ''
      if (td.dataset.label !== want) td.dataset.label = want
      col += span
    }
  }
}

export function installTabelaCards() {
  let queued = false
  const run = () => {
    queued = false
    document.querySelectorAll<HTMLTableElement>('table.tabela-cards').forEach(label)
  }
  // só mudanças na árvore: gravar data-label não dispara de novo
  new MutationObserver(() => {
    if (!queued) { queued = true; requestAnimationFrame(run) }
  }).observe(document.body, { childList: true, subtree: true, characterData: true })
  run()
}
