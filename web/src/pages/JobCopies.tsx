import { CloudAccount, CLOUD_LABEL, JobCopy, api } from '../api'
import { Button, Field, IconButton } from '../ui'
import { FolderField, ShareField } from '../Picker'

/** Local de gravação num storage: o mesmo conjunto de campos do storage principal, de uma cópia ou de uma etapa. */
export type StoreLoc = {
  cloud_account_id: number; cloud_folder: string; cloud_keep: number; cloud_keep_days: number
  dest_access_id: number | null; dest_share: string; dest_base: string
}

/** Cópia em outro storage, como editada no formulário (key só da tela). stepKeys: etapas copiadas (vazio = todas). */
export type CopyState = JobCopy & { key: string; stepKeys: string[] }

/** Etapa vista pelo editor de cópias: por que ela não pode ter cópia ('' = pode). */
export type CopyStep = { key: string; id?: number; label: string; blocked: string }

export const MAX_COPIES = 3
export const CLOUDY = ['gdrive', 'onedrive', 'dropbox']
const NET = ['sftp', 'ftp', 'smb', 'nfs']
const SHARE = ['smb', 'nfs', 's3']

let seq = 0
export function copiesInitial(list: JobCopy[] | undefined, steps: { key: string; id?: number }[] = []): CopyState[] {
  return (list ?? []).map((c) => ({ ...c, key: `c${c.id}`, stepKeys: (c.steps ?? []).map((id) => steps.find((s) => s.id === id)?.key).filter((k): k is string => !!k) }))
}
export function copiesPayload(list: CopyState[], steps: { key: string; label: string }[] = []) {
  return liveCopies(list, steps).map(({ id, cloud_account_id, cloud_folder, cloud_keep, cloud_keep_days, dest_access_id, dest_share, dest_base, stepKeys }) =>
    ({ id, cloud_account_id, cloud_folder, cloud_keep, cloud_keep_days, dest_access_id: dest_access_id || 0, dest_share, dest_base,
      steps: stepKeys.filter((k) => steps.some((s) => s.key === k)).map((k) => steps.find((s) => s.key === k)!.label.trim()) }))
}

/** As cópias que continuam valendo: uma cópia de etapas que saíram todas do job sai junto (não vira "todas"). */
export function liveCopies(list: CopyState[], steps: { key: string }[] = []) {
  return list.filter((c) => c.stepKeys.length === 0 || c.stepKeys.some((k) => steps.some((s) => s.key === k)))
}

export function accessOf(c: StoreLoc, s?: CloudAccount) {
  const acc = s?.accesses ?? []
  return c.dest_access_id || (acc.length === 1 ? acc[0].id : 0)
}

/** Mensagem de erro (ou '') de um local de gravação, como no storage principal. */
export function locCheck(c: StoreLoc, clouds: CloudAccount[]): string {
  const s = clouds.find((x) => x.id === c.cloud_account_id)
  if (!s) return 'escolha o storage.'
  if (NET.includes(s.type) && (s.accesses ?? []).length > 1 && !accessOf(c, s)) return 'escolha o acesso ao storage.'
  if (SHARE.includes(s.type) && !c.dest_share.trim()) return `escolha o ${s.type === 'nfs' ? 'exportação' : s.type === 's3' ? 'bucket' : 'compartilhamento'}.`
  if (!c.cloud_keep && !c.cloud_keep_days) return 'defina a retenção.'
  return ''
}

/** Mensagem de erro (ou '') das cópias. */
export function copiesCheck(list: CopyState[], clouds: CloudAccount[], steps: CopyStep[] = []): string {
  for (const [i, c] of list.entries()) {
    const m = locCheck(c, clouds)
    if (m) return `Cópia ${i + 1}: ${m}`
    for (const k of c.stepKeys) {
      const st = steps.find((s) => s.key === k)
      if (st?.blocked) return `Cópia ${i + 1}: a etapa "${st.label}" ${st.blocked}`
    }
  }
  return ''
}

export function copyLabel(c: StoreLoc, clouds: CloudAccount[]) {
  const s = clouds.find((x) => x.id === c.cloud_account_id)
  return `${s?.name ?? 'storage'}${c.dest_share ? ` › ${c.dest_share}` : ''}`
}

/** Campos de um local de gravação: storage, acesso, compartilhamento/exportação/bucket, pasta e retenção. */
export function StorageFields({ value, onChange, clouds, agentId, agentName, primaryId, unit, name, noneLabel }: {
  value: StoreLoc; onChange: (patch: Partial<StoreLoc>) => void; clouds: CloudAccount[]; agentId: number; agentName: string
  primaryId?: number; unit: string; name: string; noneLabel?: string
}) {
  const ready = clouds.filter((c) => c.status === 'connected')
  const c = value
  const s = clouds.find((x) => x.id === c.cloud_account_id)
  const acc = s?.accesses ?? []
  const netAcc = !!s && NET.includes(s.type)
  const hasShare = !!s && SHARE.includes(s.type)
  const accessId = accessOf(c, s)
  const shareWord = s?.type === 'nfs' ? 'exportação' : s?.type === 's3' ? 'bucket' : 'compartilhamento'
  const sel = 'w-full rounded-lg border border-border bg-surface px-3 py-2'
  return (<>
    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
      <Field label="Storage">
        <select className={sel} value={c.cloud_account_id} onChange={(e) => {
          const id = Number(e.target.value); const n = clouds.find((x) => x.id === id)
          onChange({ cloud_account_id: id, cloud_folder: '', dest_access_id: n?.accesses?.length === 1 ? n.accesses[0].id : 0, dest_share: '', dest_base: '' })
        }}>
          <option value={0}>{noneLabel ?? 'Escolha o storage…'}</option>
          {ready.map((x) => <option key={x.id} value={x.id}>{x.name} ({CLOUD_LABEL[x.type]}){x.id === primaryId ? ' · o mesmo do principal' : ''}</option>)}
        </select>
      </Field>
      {netAcc && acc.length > 1 && (
        <Field label="Acesso">
          <select className={sel} value={c.dest_access_id ?? 0} onChange={(e) => onChange({ dest_access_id: Number(e.target.value), dest_share: '', cloud_folder: '' })}>
            <option value={0}>Escolha o acesso…</option>
            {acc.map((x) => <option key={x.id} value={x.id}>{x.label} ({x.summary})</option>)}
          </select>
        </Field>
      )}
      {hasShare && s && (
        <ShareField key={`${s.id}-${accessId}`} kind={s.type as 'smb' | 'nfs' | 's3'} agentId={agentId} value={c.dest_share}
          disabledReason={!accessId ? 'Escolha o acesso primeiro.' : undefined}
          load={async () => (await api<{ shares?: string[] }>('GET', `/api/clouds/${s.id}/shares?agent_id=${agentId}&access_id=${accessId}`)).shares ?? []}
          onChange={(dest_share) => onChange({ dest_share, cloud_folder: dest_share === c.dest_share ? c.cloud_folder : '' })} />
      )}
      {s && (
        <FolderField key={`${s.id}-${accessId}-${c.dest_share}`} label="Pasta" hint={`Automática = Coruja Backup/${agentName}/<job>.`} value={c.cloud_folder} autoText="(automática)"
          disabledReason={hasShare && !c.dest_share.trim() ? `Escolha o ${shareWord} primeiro.` : netAcc && !accessId ? 'Escolha o acesso primeiro.' : undefined}
          onChange={(cloud_folder) => onChange({ cloud_folder })}
          picker={{ title: `Pasta em ${s.name}`, rootLabel: s.name, intro: CLOUDY.includes(s.type) ? 'Pastas da sua conta.' : `Pastas do storage, consultadas pelo agente ${agentName}.`,
            load: async (path) => (await api<{ folders: string[] }>('GET', `/api/clouds/${s.id}/folders?agent_id=${agentId}&access_id=${accessId}&share=${encodeURIComponent(c.dest_share)}&base=${encodeURIComponent(c.dest_base)}&path=${encodeURIComponent(path)}`)).folders }} />
      )}
    </div>
    {s && (
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <span>Guardar</span>
        <select aria-label={`Retenção (${name})`} className="min-w-0 max-w-full rounded-lg border border-border bg-surface px-2 py-1"
          value={c.cloud_keep && c.cloud_keep_days ? 'both' : c.cloud_keep_days ? 'days' : 'count'}
          onChange={(e) => { const v = e.target.value; onChange(v === 'count' ? { cloud_keep: c.cloud_keep || 7, cloud_keep_days: 0 } : v === 'days' ? { cloud_keep: 0, cloud_keep_days: c.cloud_keep_days || 30 } : { cloud_keep: c.cloud_keep || 7, cloud_keep_days: c.cloud_keep_days || 30 }) }}>
          <option value="count">as últimas N {unit}</option>
          <option value="days">tudo dos últimos N dias</option>
          <option value="both">no máximo N {unit}, até N dias</option>
        </select>
        {c.cloud_keep > 0 && <label className="flex items-center gap-1"><input type="number" min={1} max={3650} className="w-20 rounded-lg border border-border bg-surface px-2 py-1" value={c.cloud_keep} onChange={(e) => onChange({ cloud_keep: Math.max(1, Math.min(3650, Math.round(+e.target.value) || 1)) })} /> {unit}</label>}
        {c.cloud_keep_days > 0 && <label className="flex items-center gap-1"><input type="number" min={1} max={3650} className="w-20 rounded-lg border border-border bg-surface px-2 py-1" value={c.cloud_keep_days} onChange={(e) => onChange({ cloud_keep_days: Math.max(1, Math.min(3650, Math.round(+e.target.value) || 1)) })} /> dias</label>}
      </div>
    )}
  </>)
}

/**
 * Cópias em outros storages (0.0.47): depois do storage principal, o mesmo arquivo vai a cada cópia, conferido e com
 * a retenção dela. blocked: por que não dá para ter cópias (formato em pasta, gravação direta...), ou ''. steps: num
 * job com várias etapas, as etapas que cada cópia pode levar (0.0.58).
 */
export function CopiesEditor({ copies, setCopies, clouds, agentId, agentName, primaryId, blocked, chains, steps }: {
  copies: CopyState[]; setCopies: (f: (c: CopyState[]) => CopyState[]) => void; clouds: CloudAccount[]; agentId: number; agentName: string
  primaryId: number; blocked: string; chains: boolean; steps?: CopyStep[]
}) {
  const ready = clouds.filter((c) => c.status === 'connected')
  const upd = (key: string, patch: Partial<CopyState>) => setCopies((l) => l.map((c) => (c.key === key ? { ...c, ...patch } : c)))
  const add = () => {
    const other = ready.find((c) => c.id !== primaryId && !copies.some((x) => x.cloud_account_id === c.id)) ?? ready.find((c) => c.id !== primaryId)
    const acc = other?.accesses?.length === 1 ? other.accesses[0].id : 0
    setCopies((l) => [...l, { key: `n${++seq}`, id: 0, job_id: 0, pos: l.length, cloud_account_id: other?.id ?? 0, cloud_folder: '', cloud_keep: 7, cloud_keep_days: 0, dest_access_id: acc, dest_share: '', dest_base: '', stepKeys: [] }])
  }
  const unit = chains ? 'semanas' : 'cópias'
  const group = !!steps && steps.length > 0
  return (
    <div className="rounded-xl border border-border p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <span className="block text-sm font-medium">Cópias em outros storages</span>
          <span className="block text-xs text-muted">{group
            ? 'Depois do storage de cada etapa, o arquivo dela vai também para cada cópia que a inclui, conferido lá e com a retenção da cópia (regra 3-2-1).'
            : 'Depois do storage principal, o mesmo arquivo vai também para cada cópia, conferido lá e com a retenção dela (regra 3-2-1).'}</span>
        </div>
        {!blocked && copies.length < MAX_COPIES && <Button type="button" variant="ghost" onClick={add} disabled={ready.length === 0}>+ Adicionar cópia</Button>}
      </div>
      {blocked && <p className="mt-2 rounded-lg bg-bg px-3 py-2 text-xs text-muted">{blocked}</p>}
      {!blocked && copies.length === 0 && <p className="mt-2 text-xs text-muted">Nenhuma cópia: o backup vai só para o {group ? 'storage de cada etapa' : 'storage principal'}.</p>}
      {!blocked && copies.map((c, i) => {
        const all = c.stepKeys.length === 0
        const toggle = (k: string) => {
          const cur = all ? steps!.filter((s) => !s.blocked).map((s) => s.key) : c.stepKeys
          const next = cur.includes(k) ? cur.filter((x) => x !== k) : [...cur, k]
          if (next.length === 0) return // pelo menos uma etapa (sem nenhuma, remova a cópia)
          upd(c.key, { stepKeys: next.length === steps!.length ? [] : next })
        }
        return (
          <div key={c.key} className="mt-3 space-y-3 rounded-lg border border-border bg-bg/50 p-3">
            <div className="flex items-center justify-between">
              <b className="text-sm">Cópia {i + 1}</b>
              <IconButton icon="excluir" tone="danger" label={`Remover a cópia ${i + 1}`} onClick={() => setCopies((l) => l.filter((x) => x.key !== c.key))} />
            </div>
            <StorageFields value={c} onChange={(p) => upd(c.key, p)} clouds={clouds} agentId={agentId} agentName={agentName} primaryId={group ? undefined : primaryId} unit={unit} name={`cópia ${i + 1}`} />
            {group && (
              <div className="text-sm">
                <span className="mb-1 block font-medium">Etapas copiadas</span>
                <div className="flex flex-wrap gap-x-4 gap-y-1.5">
                  <label className="flex items-center gap-1.5"><input type="checkbox" checked={all} onChange={() => upd(c.key, { stepKeys: all ? steps!.filter((s) => !s.blocked).map((s) => s.key) : [] })} /> Todas</label>
                  {steps!.map((s) => (
                    <label key={s.key} className={`flex items-center gap-1.5 ${s.blocked ? 'text-muted' : ''}`} title={s.blocked ? `Esta etapa ${s.blocked}` : undefined}>
                      <input type="checkbox" disabled={!!s.blocked} checked={!s.blocked && (all || c.stepKeys.includes(s.key))} onChange={() => toggle(s.key)} /> {s.label || 'etapa sem nome'}
                    </label>
                  ))}
                </div>
                {steps!.filter((s) => s.blocked).map((s) => <p key={s.key} className="mt-1 text-xs text-muted">"{s.label || 'etapa sem nome'}" não entra: {s.blocked}.</p>)}
              </div>
            )}
          </div>
        )
      })}
    </div>
  )
}
