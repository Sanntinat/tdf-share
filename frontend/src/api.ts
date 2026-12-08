import { config } from './config'

export type Level = 'public' | 'internal' | 'confidential' | 'restricted'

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

export class ApiError extends Error {
  readonly status: number

  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

export async function classifyFile(file: File, token: string, signal?: AbortSignal): Promise<Classification> {
  const body = new FormData()
  body.append('file', file)
  const res = await fetch(`${config.apiUrl}/api/v1/classify`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}` },
    body,
    signal,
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
  return (await res.json()) as Classification
}

export function attributeFqn(level: Level): string {
  return `https://${config.attributeNamespace}/attr/classification/value/${level}`
}
