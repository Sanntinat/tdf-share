import { config } from './config'

export type Level = 'public' | 'internal' | 'confidential' | 'restricted'

export const levels: Level[] = ['public', 'internal', 'confidential', 'restricted']

export function levelRank(level: Level): number {
  return levels.indexOf(level)
}

export interface Finding {
  kind: string
  count: number
}

export interface Classification {
  level: Level
  categories: string[]
  findings: Finding[]
  reason: string
  source: string
}

export interface StoredFile {
  id: string
  name: string
  contentType: string
  size: number
  owner: { sub: string; username: string }
  level: Level
  classified: Level
  departments: string[]
  categories: string[]
  createdAt: string
  updatedAt: string
  mine: boolean
  canOpen: boolean
}

export interface PolicyScheme {
  namespace: string
  levels: Level[]
  departments: string[]
}

export interface Policy {
  level: Level
  departments: string[]
}

export class ApiError extends Error {
  readonly status: number

  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

async function request(path: string, token: string, init: RequestInit = {}): Promise<Response> {
  const res = await fetch(`${config.apiUrl}/api/v1${path}`, {
    ...init,
    headers: { ...init.headers, Authorization: `Bearer ${token}` },
  })
  if (!res.ok) {
    let message = `The server answered ${res.status}.`
    try {
      const data = (await res.json()) as { error?: string }
      if (data.error) message = data.error
    } catch {
      // Not JSON: keep the generic message.
    }
    throw new ApiError(res.status, message)
  }
  return res
}

export async function classifyFile(file: File, token: string, signal?: AbortSignal): Promise<Classification> {
  const body = new FormData()
  body.append('file', file)
  const res = await request('/classify', token, { method: 'POST', body, signal })
  return (await res.json()) as Classification
}

export async function getPolicyScheme(token: string): Promise<PolicyScheme> {
  return (await (await request('/policy', token)).json()) as PolicyScheme
}

export async function listFiles(token: string): Promise<StoredFile[]> {
  const data = (await (await request('/files', token)).json()) as { files: StoredFile[] }
  return data.files
}

export async function uploadFile(
  file: File,
  policy: Policy,
  token: string,
): Promise<{ file: StoredFile; classification: Classification }> {
  const body = new FormData()
  body.append('level', policy.level)
  for (const d of policy.departments) body.append('departments', d)
  body.append('file', file)
  const res = await request('/files', token, { method: 'POST', body })
  return (await res.json()) as { file: StoredFile; classification: Classification }
}

export async function changePolicy(id: string, policy: Policy, token: string): Promise<StoredFile> {
  const res = await request(`/files/${id}/policy`, token, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(policy),
  })
  return (await res.json()) as StoredFile
}

export async function deleteFile(id: string, token: string): Promise<void> {
  await request(`/files/${id}`, token, { method: 'DELETE' })
}

// download fetches a file with the access token and hands it to the browser
// as a normal download. kind "tdf" gets the encrypted file instead.
export async function download(file: StoredFile, kind: 'plain' | 'tdf', token: string): Promise<void> {
  const res = await request(`/files/${file.id}/${kind === 'tdf' ? 'tdf' : 'content'}`, token)
  saveBlob(await res.blob(), kind === 'tdf' ? `${file.name}.tdf` : file.name)
}

export type AuditAction =
  | 'classify'
  | 'upload'
  | 'download'
  | 'access_denied'
  | 'delete'
  | 'policy_change'
  | 'audit_export'

export interface AuditEvent {
  id: number
  time: string
  action: AuditAction
  actor: string
  actor_id?: string
  file_id?: string
  file_name?: string
  file_owner?: string
  outcome: string
  remote_ip?: string
  details?: Record<string, string>
  prev_hash: string
  hash: string
}

export interface AuditPage {
  events: AuditEvent[]
  next?: number
  auditor: boolean
}

export interface AuditQuery {
  action?: AuditAction | ''
  outcome?: string
  since?: string
  until?: string
  before?: number
}

export type ExportFormat = 'csv' | 'cef' | 'ndjson'

export interface Verification {
  ok: boolean
  checked: number
  broken_at?: number
  problem?: string
}

function auditParams(q: AuditQuery): URLSearchParams {
  const p = new URLSearchParams()
  if (q.action) p.set('action', q.action)
  if (q.outcome) p.set('outcome', q.outcome)
  if (q.since) p.set('since', q.since)
  if (q.until) p.set('until', q.until)
  if (q.before) p.set('before', String(q.before))
  return p
}

export async function listAudit(q: AuditQuery, token: string, signal?: AbortSignal): Promise<AuditPage> {
  const res = await request(`/audit?${auditParams(q).toString()}`, token, { signal })
  return (await res.json()) as AuditPage
}

export async function exportAudit(q: AuditQuery, format: ExportFormat, token: string): Promise<void> {
  const p = auditParams({ ...q, before: undefined })
  p.set('format', format)
  const res = await request(`/audit/export?${p.toString()}`, token)
  const name = /filename="?([^";]+)"?/.exec(res.headers.get('Content-Disposition') ?? '')?.[1]
  saveBlob(await res.blob(), name ?? `tdf-share-audit.${format}`)
}

export async function verifyAudit(token: string): Promise<Verification> {
  return (await (await request('/audit/verify', token)).json()) as Verification
}

function saveBlob(blob: Blob, name: string) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = name
  document.body.append(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 10_000)
}

export function attributeFqn(namespace: string, attr: 'classification' | 'department', value: string): string {
  return `https://${namespace}/attr/${attr}/value/${value}`
}

export function errorMessage(err: unknown): string {
  if (err instanceof ApiError) {
    return err.status === 401 ? 'Your session expired. Sign in again to keep going.' : err.message
  }
  return 'Could not reach the server. Check that the backend is running.'
}
