// MikroTik no Restaurar (0.0.65): os arquivos de dentro do backup (o export .rsc, o .rsc com dados sensíveis, o .backup e
// o info.txt) para baixar um a um, e a restauração direto no equipamento: o roteador do job ou outro.
import { useCallback, useEffect, useState } from 'react'
import { Job, Run, User, api, ApiError, fmtBytes } from '../api'
import { Badge, Button, Card, ErrorBox, Field, Input, Spinner } from '../ui'
import { confirmar } from '../Dialogs'
import { RestoreWatch } from '../RestoreWatch'

type Member = { name: string; size: number }
type Mode = 'backup_load' | 'reset_apply' | 'import'
type TestInfo = { identity: string; version: string; board: string; host_key: string }

const viaQ = (run: Run, agent: number) => (agent && agent !== run.agent_id ? `?agent=${agent}` : '')

function describe(name: string): { title: string; text: string } {
  const n = name.toLowerCase()
  if (n.endsWith('.backup')) return { title: 'Backup binário (.backup)', text: 'Cópia completa e cifrada do roteador, com usuários e senhas. Só restaura num roteador do mesmo modelo.' }
  if (n.includes('sensiveis') || n.includes('sensitive')) return { title: 'Export com dados sensíveis (.rsc)', text: 'Script com toda a configuração, inclusive senhas de Wi-Fi, PPP e chaves. Guarde com cuidado.' }
  if (n.endsWith('.rsc')) return { title: 'Export (.rsc)', text: 'Script com a configuração, sem senhas. Legível; serve também para outro modelo.' }
  if (n.endsWith('.txt')) return { title: 'Informações do roteador', text: 'Identidade, modelo, versão do RouterOS e data do backup.' }
  return { title: name, text: '' }
}

export function MikrotikRestore({ me, job, run, via }: { me: User; job: Job; run: Run; via: number }) {
  const isAdmin = me.role === 'admin'
  const [members, setMembers] = useState<Member[] | null>(null)
  const [err, setErr] = useState('')
  const [dl, setDl] = useState('')
  const [restoring, setRestoring] = useState<Member | null>(null)
  useEffect(() => {
    setMembers(null); setErr('')
    api<{ members: Member[] }>('GET', `/api/runs/${run.id}/members${viaQ(run, via)}`).then((r) => setMembers(r.members)).catch((x) => setErr((x as ApiError).message))
  }, [run, via])
  async function download(m: Member) {
    setErr(''); setDl(m.name)
    try {
      const d = await api<{ url: string; name: string }>('POST', `/api/runs/${run.id}/download${viaQ(run, via)}`, { paths: [m.name] })
      const a = document.createElement('a')
      a.href = d.url; a.download = d.name; document.body.appendChild(a); a.click(); a.remove()
    } catch (x) { setErr((x as ApiError).message) } finally { setDl('') }
  }
  const restorable = (m: Member) => /\.(backup|rsc)$/i.test(m.name)
  return (
    <Card className="min-w-0 space-y-4 text-sm">
      <div>
        <h2 className="font-semibold">Roteador {job.mikrotik?.host ? <span className="font-mono">{job.mikrotik.host}</span> : ''}</h2>
        <p className="text-xs text-muted">Backup de <b>{run.started_at ? new Date(run.started_at).toLocaleString('pt-BR') : '—'}</b> <span className="font-mono">({run.output_name})</span>. Baixe um arquivo ou aplique-o num roteador.</p>
      </div>
      <ErrorBox message={err} />
      {!members && !err && <p className="inline-flex items-center gap-2 text-muted"><Spinner /> Abrindo o backup…</p>}
      {members && (
        <ul className="divide-y divide-border rounded-lg border border-border">
          {members.map((m) => {
            const d = describe(m.name)
            return (
              <li key={m.name} className="flex flex-wrap items-center gap-3 p-3">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2"><b>{d.title}</b><span className="font-mono text-xs text-muted">{m.name} · {fmtBytes(m.size)}</span></div>
                  {d.text && <p className="text-xs text-muted">{d.text}</p>}
                </div>
                <div className="flex shrink-0 gap-2">
                  <Button variant="ghost" disabled={dl !== ''} onClick={() => download(m)}>{dl === m.name ? 'Preparando…' : '⬇ Baixar'}</Button>
                  {restorable(m) && <Button variant="ghost" disabled={!isAdmin} title={isAdmin ? '' : 'Só administradores restauram a configuração de um roteador'} onClick={() => setRestoring(m)}>Restaurar no equipamento…</Button>}
                </div>
              </li>
            )
          })}
        </ul>
      )}
      {restoring && <RouterRestore key={restoring.name} job={job} run={run} via={via} member={restoring} onClose={() => setRestoring(null)} />}
    </Card>
  )
}

function RouterRestore({ job, run, via, member, onClose }: { job: Job; run: Run; via: number; member: Member; onClose: () => void }) {
  const isBackup = member.name.toLowerCase().endsWith('.backup')
  const [mode, setMode] = useState<Mode>(isBackup ? 'backup_load' : 'reset_apply')
  const [target, setTarget] = useState<'job' | 'other'>('job')
  const [asUser, setAsUser] = useState(false) // o roteador do job, com outro usuário (ex.: o admin, para zerar)
  const [o, setO] = useState({ host: '', port: '22', user: 'admin', password: '' })
  const [info, setInfo] = useState<TestInfo | null>(null)
  const [testing, setTesting] = useState(false)
  const [backupPw, setBackupPw] = useState('')
  const [confirm, setConfirm] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [rid, setRid] = useState(0)
  const [, setDone] = useState('')
  const other = target === 'other'
  useEffect(() => { setInfo(null) }, [o.host, o.port, o.user, o.password, target])
  async function test() {
    setErr(''); setTesting(true)
    try {
      setInfo(await api<TestInfo>('POST', `/api/agents/${via || run.agent_id}/mikrotik-test`, { mikrotik: { host: o.host.trim(), port: Number(o.port) || 22, user: o.user.trim(), password: o.password, export: true }, job_id: 0 }))
    } catch (x) { setErr((x as ApiError).message) } finally { setTesting(false) }
  }
  const where = other ? `o roteador ${o.host.trim()}${info ? ` (${info.identity})` : ''}` : `o roteador do job (${job.mikrotik?.host ?? ''})`
  const ready = confirm.trim() === 'RESTAURAR' && (!other || (o.host.trim() !== '' && o.user.trim() !== '' && !!info)) && (!asUser || other || (o.user.trim() !== '' && o.password !== ''))
  async function go() {
    const what = mode === 'backup_load' ? 'carrega o .backup e reinicia' : mode === 'reset_apply' ? 'é ZERADO (toda a configuração atual é apagada), reinicia e recebe a configuração do backup' : 'recebe os comandos do script, por cima do que já tem'
    if (!(await confirmar({ title: 'Restaurar a configuração do roteador?', message: `${where.charAt(0).toUpperCase() + where.slice(1)} ${what}. A conexão com a rede pode cair enquanto isso. Não há como desfazer.`, confirmLabel: 'Restaurar no roteador', danger: true }))) return
    setErr(''); setBusy(true)
    const router = other ? { other: true, host: o.host.trim(), port: Number(o.port) || 22, user: o.user.trim(), password: o.password, host_key: info?.host_key ?? '' }
      : asUser ? { user: o.user.trim(), password: o.password } : undefined
    try {
      const r = await api<{ restore_id: number }>('POST', `/api/runs/${run.id}/restore-mikrotik${viaQ(run, via)}`, { file: member.name, mode, backup_password: backupPw, router, confirm: confirm.trim() })
      setRid(r.restore_id)
    } catch (x) { setErr((x as ApiError).message); setBusy(false) }
  }
  const finished = useCallback((st: string) => { setDone(st); setBusy(false) }, [])
  const locked = busy || rid > 0
  const opt = (m: Mode, title: string, text: React.ReactNode, tone = 'border-primary') => (
    <label className={`flex items-start gap-2.5 rounded-lg border p-3 ${mode === m ? tone : 'border-border'}`}>
      <input type="radio" name="mt-modo" className="mt-1" checked={mode === m} disabled={locked} onChange={() => setMode(m)} />
      <span className="min-w-0 flex-1"><b className="block">{title}</b><span className="text-xs text-muted">{text}</span></span>
    </label>
  )
  return (
    <div className="space-y-4 rounded-lg border border-danger/40 p-4">
      <div className="flex items-start justify-between gap-3">
        <div><h3 className="font-semibold">Restaurar no equipamento: <span className="font-mono">{member.name}</span></h3>
          <p className="text-xs text-muted">Aplica o arquivo direto no roteador, por SSH. Teste antes num equipamento de laboratório sempre que puder.</p></div>
        {!busy && <Button variant="ghost" onClick={onClose}>Fechar</Button>}
      </div>
      <fieldset className="min-w-0 space-y-2" disabled={locked}>
        <legend className="mb-1 text-xs font-medium text-muted">Como aplicar</legend>
        {isBackup
          ? opt('backup_load', 'Carregar o .backup', <>O roteador volta exatamente como estava no backup (usuários e senhas incluídos) e reinicia. Só no <b>mesmo modelo</b>.</>, 'border-danger')
          : <>
            {opt('reset_apply', 'Zerar e aplicar (recomendado)', <>Apaga toda a configuração atual, reinicia e aplica o script no boot. O usuário que o Coruja usa é recriado antes de tudo, para o backup continuar funcionando. Precisa de um usuário com permissão para zerar (ex.: o <b>admin</b>).</>, 'border-danger')}
            {opt('import', 'Importar por cima (/import)', <>Roda os comandos do script sem apagar nada. Só funciona num roteador <b>sem configuração</b> (zerado): em um configurado, ele para no primeiro item repetido.</>)}
          </>}
      </fieldset>
      <fieldset className="min-w-0 space-y-2" disabled={locked}>
        <legend className="mb-1 text-xs font-medium text-muted">Em qual roteador</legend>
        <label className={`flex items-start gap-2.5 rounded-lg border p-3 ${!other ? 'border-primary' : 'border-border'}`}>
          <input type="radio" name="mt-alvo" className="mt-1" checked={!other} onChange={() => setTarget('job')} />
          <span className="min-w-0 flex-1"><b className="block">No roteador do job <span className="font-mono font-normal">{job.mikrotik?.host}</span></b>
            <span className="text-xs text-muted">Com o acesso salvo no job. Se a chave SSH dele mudar com a restauração, o job passa a confiar na nova (fica registrado).</span>
            {!other && <label className="mt-2 flex items-center gap-2 text-xs"><input type="checkbox" checked={asUser} onChange={(e) => setAsUser(e.target.checked)} /> Usar outro usuário só nesta restauração (ex.: o admin, para zerar)</label>}
            {!other && asUser && <div className="mt-2 grid gap-2 sm:grid-cols-2">
              <Field label="Usuário"><Input value={o.user} onChange={(e) => setO({ ...o, user: e.target.value })} autoComplete="off" /></Field>
              <Field label="Senha"><Input type="password" value={o.password} onChange={(e) => setO({ ...o, password: e.target.value })} autoComplete="new-password" /></Field>
            </div>}</span>
        </label>
        <label className={`flex items-start gap-2.5 rounded-lg border p-3 ${other ? 'border-primary' : 'border-border'}`}>
          <input type="radio" name="mt-alvo" className="mt-1" checked={other} onChange={() => setTarget('other')} />
          <span className="min-w-0 flex-1"><b className="block">Em outro roteador</b><span className="text-xs text-muted">Ex.: o equipamento novo que substitui o que queimou. O agente {run.agent_name} precisa alcançá-lo pela rede.</span>
            {other && <div className="mt-2 space-y-2">
              <div className="grid gap-2 sm:grid-cols-[minmax(0,3fr)_minmax(0,1fr)]">
                <Field label="Endereço"><Input value={o.host} onChange={(e) => setO({ ...o, host: e.target.value })} placeholder="192.168.88.1" autoComplete="off" /></Field>
                <Field label="Porta SSH"><Input value={o.port} onChange={(e) => setO({ ...o, port: e.target.value.replace(/\D/g, '') })} inputMode="numeric" /></Field>
              </div>
              <div className="grid gap-2 sm:grid-cols-2">
                <Field label="Usuário"><Input value={o.user} onChange={(e) => setO({ ...o, user: e.target.value })} autoComplete="off" /></Field>
                <Field label="Senha"><Input type="password" value={o.password} onChange={(e) => setO({ ...o, password: e.target.value })} autoComplete="new-password" /></Field>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <Button variant="ghost" disabled={testing || !o.host.trim() || !o.user.trim()} onClick={test}>{testing ? 'Testando…' : 'Testar a conexão'}</Button>
                {info && <span className="text-xs"><Badge tone="ok">conectado</Badge> {info.identity} · {info.board} · RouterOS {info.version}</span>}
              </div>
              {info && <p className="break-all text-xs text-muted">Impressão digital: <code>{info.host_key}</code>. Confira se é este o equipamento: ela fica fixada nesta restauração.</p>}
            </div>}</span>
        </label>
      </fieldset>
      {isBackup && <fieldset className="min-w-0" disabled={locked}>
        <Field label="Senha do .backup (deixe vazio para usar a do job)"><Input type="password" value={backupPw} onChange={(e) => setBackupPw(e.target.value)} autoComplete="new-password" /></Field>
      </fieldset>}
      {rid === 0 && <>
        <Field label='Para confirmar, digite RESTAURAR'><Input value={confirm} onChange={(e) => setConfirm(e.target.value)} autoComplete="off" aria-label="Confirmação" /></Field>
        <ErrorBox message={err} />
        <Button variant="danger" disabled={busy || !ready} onClick={go}>{busy ? 'Enviando…' : 'Restaurar no roteador'}</Button>
      </>}
      {rid > 0 && <RestoreWatch id={rid} onDone={finished} okText={mode === 'import' ? 'Script aplicado sem erros.' : 'Configuração restaurada: o roteador reiniciou e está de volta.'} />}
    </div>
  )
}
