import { rememberAgents } from './paths'
import type { CustomTheme, ThemeMode } from './themes'
export class ApiError extends Error {
  status: number
  code?: string
  constructor(status: number, message: string, code?: string) { super(message); this.status = status; this.code = code }
}

// Marcado quando a política de segurança exige que o usuário ative o 2FA antes de usar o resto do sistema.
export const flags = { needs2FA: false }

export async function api<T = any>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: { 'Content-Type': 'application/json', 'X-Coruja-CSRF': '1' },
    body: body === undefined ? undefined : JSON.stringify(body),
    credentials: 'same-origin',
  })
  let data: any = null
  try { data = await res.json() } catch { /* corpo vazio */ }
  if (!res.ok) {
    if (data?.code === '2fa_required') { flags.needs2FA = true; if (window.location.hash !== '#/conta') window.location.hash = '#/conta' }
    throw new ApiError(res.status, data?.error ?? `Erro ${res.status}`, data?.code)
  }
  if (path === '/api/agents' && method === 'GET' && Array.isArray(data?.agents)) rememberAgents(data.agents) // caminhos do Windows (0.0.91)
  return data as T
}

export type User = {
  id: number; username: string; display_name: string; first_name?: string; last_name?: string; role: 'admin' | 'operator' | 'viewer'
  totp_enabled: boolean; disabled: boolean; created_at: string; last_login_at: string | null; avatar_version?: string
  must_change_password?: boolean // senha padrão (admin/admin): troca obrigatória antes de usar o sistema
  source?: 'local' | 'ad' | 'oidc' // ad: Active Directory; oidc: login federado (perfil, nome e senha vêm de lá)
  email?: string; mfa_method?: 'totp' | 'email' // com o 2FA ativo (totp_enabled), qual método vale
  all_teams?: boolean // 0.0.87: enxerga todas as equipes (o padrão); false = só as equipes dele
}
/** Equipe (0.0.87): agentes (cada um em no máximo uma), storages (podem ser de várias) e membros. */
export type Team = { id: number; name: string; agent_ids: number[]; cloud_ids: number[]; member_ids: number[] }
/** Nome completo do usuário ou, sem nome, o login. */
export const userName = (u: Pick<User, 'username' | 'display_name'>) => u.display_name || u.username

export type Agent = {
  id: number; name: string; hostname: string; os: string; arch: string; agent_version: string
  docker_available: boolean; ip: string; created_at: string; last_seen_at: string | null
  revoked_at: string | null; online: boolean; address: string; link?: LinkState
  /** 0.0.70: false = desligado de propósito (sem aviso de offline); paused_at = em manutenção (jobs fora da agenda) */
  offline_alert?: boolean; paused_at?: string | null; paused_by?: string; resumed_at?: string | null
  team_id?: number // 0.0.87: a equipe do agente (0 = sem equipe)
}
/** Situação da conexão do Server com o endereço de um agente. */
export type LinkState = { address: string; state: 'connecting' | 'connected' | 'error'; error?: string; since: string; next_try?: string }
export type PendingToken = { id: number; name: string; created_at: string; expires_at: string; address: string; link?: LinkState; team_id?: number }
export type AuditEntry = { id: number; at: string; username: string; action: string; detail: string; ip: string }

export const ROLE_LABEL = { admin: 'Administrador', operator: 'Operador', viewer: 'Somente leitura' } as const

export function fmtDate(s: string | null | undefined) {
  if (!s) return '—'
  return new Date(s).toLocaleString('pt-BR')
}

export type Run = {
  id: number; uid: string; job_id: number; job_name: string; agent_id: number; agent_name: string; trigger: string
  scheduled_for: string | null; status: string; started_at: string | null; finished_at: string | null
  bytes_source: number; bytes_output: number; files: number; sha256: string; output_name: string; error: string; created_at: string
  phase: string; progress_pct: number; progress?: RunProgressData; hint?: string; cloud_status: string; cloud_path: string; cloud_hash: string; cloud_verified_by: string; backup_kind?: 'full' | 'incremental'; dest_name?: string; cancel_requested?: boolean; group_uid?: string
  copies_total?: number; copies_ok?: number // cópias em outros storages (0.0.47)
  steps_storage?: StepsStorage // job com várias etapas: onde as etapas guardaram o backup (0.0.80)
}
export type StepsStorage = { steps: number; with_storage: number; ok: number; failed: number; dests: string[]; copies_total: number; copies_ok: number }
export type RunLog = { seq: number; at: string; level: string; text: string }
/** Restauração com registro próprio (0.0.65). */
export type Restore = {
  id: number; uid: string; kind: 'files' | 'database' | 'extract' | 'download' | 'mikrotik'; run_id: number; job_id: number; job_name: string; job_kind: string
  backup_name: string; backup_at: string | null; source_agent_id: number; source_agent_name: string; agent_id: number; agent_name: string; username: string
  what: string; destination: string; status: string; phase: string; progress_pct: number; progress?: RunProgressData; bytes: number; items: number; error: string
  cancel_requested: boolean; started_at: string | null; finished_at: string | null; created_at: string
}
export const RESTORE_KIND: Record<string, string> = { files: 'Arquivos', database: 'Bancos', extract: 'Backup inteiro', download: 'Download', mikrotik: 'MikroTik' }
export type Job = {
  id: number; name: string; agent_id: number; kind: string; enabled: boolean; cron: string; timezone: string
  paths: string[]; excludes: string[]; dest_subdir: string; keep: number; version: number
  agent_name: string; agent_online: boolean; next_run_at: string | null; last_run: Run | null
  cloud_account_id: number | null; cloud_folder: string; dest_access_id?: number | null; dest_share?: string; dest_base?: string; cloud_keep: number; cloud_keep_days: number; cloud_direct?: boolean; backup_mode?: 'full' | 'incremental'; full_weekday?: number; format?: 'tar' | 'dir'; parent_id?: number | null; step_label?: string; step_pos?: number; own_storage?: boolean; mikrotik?: import('./pages/MikrotikForm').MtView | null
  db: DbView | null
  agent_paused?: boolean // servidor em manutenção (0.0.70): o job está fora da agenda
  copies?: JobCopy[] // cópias em outros storages (0.0.47)
}
/** Cópia em outro storage: além do storage principal, o backup vai também para cá (0.0.47). */
export type JobCopy = {
  id: number; job_id: number; pos: number; cloud_account_id: number; cloud_folder: string; cloud_keep: number; cloud_keep_days: number
  dest_access_id: number | null; dest_share: string; dest_base: string
  steps?: number[] | null // job com várias etapas: ids das etapas copiadas (vazio = todas) (0.0.58)
}
/** Resultado de uma cópia numa execução. */
export type RunCopy = { copy_id: number; cloud_account_id: number; label: string; status: 'ok' | 'failed' | 'skipped'; path: string; hash: string; verified_by: string; error: string; net?: boolean }

export type DbView = {
  engine: string; mode: 'docker' | 'network'; container: string; host: string; port: number; user: string; password_set: boolean
  auth_db: string; databases: string[]; exclude_databases: string[]; ssl_skip_verify: boolean; restore_test: 'none' | 'structural' | 'full'; restore_image: string
}
export type ContainerInfo = { name: string; image: string; status: string; engine: string }
export const ENGINE_LABEL: Record<string, string> = { mysql: 'MySQL', mariadb: 'MariaDB', postgres: 'PostgreSQL', mongodb: 'MongoDB', sqlserver: 'SQL Server' }
export const ENGINE_PORT: Record<string, number> = { mysql: 3306, mariadb: 3306, postgres: 5432, mongodb: 27017, sqlserver: 1433 }

export type CloudAccount = {
  id: number; name: string; type: 'onedrive' | 'gdrive' | 'dropbox' | 'sftp' | 'ftp' | 'smb' | 'nfs' | 'local' | 's3'; popup?: boolean; status: 'pending' | 'connected' | 'error'; account_label: string
  quota_total: number; quota_used: number; quota_checked_at: string | null; last_error: string; created_at: string; jobs: number
  accesses?: DestAccess[] // storages de rede: os acessos (credenciais) ao equipamento
  team_ids?: number[] // 0.0.87: as equipes do storage (só o administrador vê)
}
/** Acesso a um storage de rede: as credenciais de um usuário do equipamento (sem segredos). */
export type DestAccess = { id: number; cloud_account_id: number; label: string; summary: string; jobs: number }
export type DeviceInfo = { user_code: string; verification_uri: string; expires_at: string; interval: number }
export const CLOUD_LABEL = { onedrive: 'OneDrive', gdrive: 'Google Drive', dropbox: 'Dropbox', sftp: 'SFTP', ftp: 'FTP', smb: 'Pasta de rede (SMB)', nfs: 'NFS', local: 'Pasta local', s3: 'Amazon S3 / compatível' } as const
export { PHASES as PHASE } from './Progress'
import type { RunProgressData } from './Progress'
export type { RunProgressData }

export { describeSched as describeCron } from './Schedule'

export function fmtBytes(n: number) {
  if (!n) return '—'
  const u = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let i = 0, v = n
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++ }
  return `${v.toFixed(i ? 1 : 0)} ${u[i]}`
}

export function fmtDuration(a: string | null, b: string | null) {
  if (!a || !b) return '—'
  const s = Math.max(0, Math.round((new Date(b).getTime() - new Date(a).getTime()) / 1000))
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  return m < 60 ? `${m}min ${s % 60}s` : `${Math.floor(m / 60)}h ${m % 60}min`
}

export const STATUS: Record<string, { label: string; tone: 'ok' | 'off' | 'warn' | 'danger' }> = {
  ok: { label: 'Sucesso', tone: 'ok' }, warning: { label: 'Com avisos', tone: 'warn' }, failed: { label: 'Falhou', tone: 'danger' },
  canceled: { label: 'Cancelado', tone: 'off' }, missed: { label: 'Perdido', tone: 'danger' }, skipped: { label: 'Pulada', tone: 'off' }, running: { label: 'Executando', tone: 'warn' }, queued: { label: 'Na fila', tone: 'off' },
}

export type Credit = { label: string; name: string; url: string }
export type Branding = { name: string; theme: string; mode?: ThemeMode; themes: CustomTheme[]; has_logo: boolean; logo_version?: string; credit?: Credit }

/** Destinatário: uma pessoa, equipe ou grupo, com e-mails e/ou IDs do Telegram (0.0.52). */
export type Channel = {
  id: number; name: string; type: 'contact' | 'email' | 'telegram'; enabled: boolean; created_at: string
  emails: string[]; telegram: string[]
  mail_sender: number; tg_sender: number // remetente escolhido (0 = o padrão; 0.0.83)
  legacy?: { own_server?: string; own_bot?: boolean } // canal de antes dos remetentes, com SMTP ou bot próprios
  team_id?: number // 0.0.90: a equipe (0 = do sistema)
}
export type Rule = {
  id: number; name: string; event: string; enabled: boolean; job_ids: number[]; channel_ids: number[]
  params: { time?: string; timezone?: string; offline_minutes?: number; attach_pdf?: boolean; only_problems?: boolean }
}
export type NotifLog = { id: number; rule_name: string; channel_name: string; kind: string; subject: string; status: string; attempts: number; error: string; created_at: string; sent_at: string | null }
export const EVENT_LABEL: Record<string, string> = {
  run_failed: 'Falha ou backup perdido', run_warning: 'Backup com avisos', run_ok: 'Backup concluído com sucesso',
  daily_report: 'Relatório diário consolidado', agent_offline: 'Agente offline',
}
