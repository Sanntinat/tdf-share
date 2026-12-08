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
  const url = URL.createObjectURL(await res.blob())
  const a = document.createElement('a')
  a.href = url
  a.download = kind === 'tdf' ? `${file.name}.tdf` : file.name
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
