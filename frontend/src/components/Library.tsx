import { Download, FileLock2, LoaderCircle, Lock, Trash2, UsersRound } from 'lucide-react'
import { useState } from 'react'
import {
  changePolicy,
  deleteFile,
  download,
  errorMessage,
  type Policy,
  type PolicyScheme,
  type StoredFile,
} from '../api'
import { describePolicy } from '../describe'
import { PolicyPicker } from './PolicyPicker'

interface Props {
  token: string
  scheme: PolicyScheme
  files: StoredFile[] | undefined
  loadError?: string
  highlight?: string
  onChanged: (f: StoredFile) => void
  onDeleted: (id: string) => void
}

const sizeFmt = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 })
const dateFmt = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${sizeFmt.format(bytes / 1024)} KB`
  return `${sizeFmt.format(bytes / 1024 / 1024)} MB`
}

export function Library({ token, scheme, files, loadError, highlight, onChanged, onDeleted }: Props) {
  return (
    <section className="library" aria-labelledby="library-title">
      <div className="library-head">
        <h2 id="library-title">Files you can open</h2>
        <p className="lede">
          Your own uploads and everything shared with you. Each file carries its policy inside, so it stays protected
          wherever it goes.
        </p>
      </div>
      {loadError && (
        <p className="notice notice-error" role="alert">
          {loadError}
        </p>
      )}
      {!files && !loadError && <p className="library-empty">Loading files…</p>}
      {files && files.length === 0 && (
        <p className="library-empty">Nothing here yet. Files you upload, and files others share with you, show up here.</p>
      )}
      {files && files.length > 0 && (
        <ul className="library-list">
          {files.map((f) => (
            <FileRow
              key={f.id}
              file={f}
              token={token}
              scheme={scheme}
              fresh={f.id === highlight}
              onChanged={onChanged}
              onDeleted={onDeleted}
            />
          ))}
        </ul>
      )}
    </section>
  )
}

type Mode = 'view' | 'share' | 'confirm-delete'

function FileRow({
  file,
  token,
  scheme,
  fresh,
  onChanged,
  onDeleted,
}: {
  file: StoredFile
  token: string
  scheme: PolicyScheme
  fresh: boolean
  onChanged: (f: StoredFile) => void
  onDeleted: (id: string) => void
}) {
  const [mode, setMode] = useState<Mode>('view')
  const [draft, setDraft] = useState<Policy>({ level: file.level, departments: file.departments })
  const [busy, setBusy] = useState<string>()
  const [error, setError] = useState<string>()

  async function run(label: string, fn: () => Promise<void>) {
    setBusy(label)
    setError(undefined)
    try {
      await fn()
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(undefined)
    }
  }

  const titleId = `file-${file.id}`
  const policy = { level: file.level, departments: file.departments }

  return (
    <li className={`file${fresh ? ' is-fresh' : ''}`} aria-labelledby={titleId}>
      <div className="file-main">
        <div className="file-text">
          <p className="file-name" id={titleId}>
            {file.canOpen ? (
              <FileLock2 size={18} aria-hidden="true" />
            ) : (
              <Lock size={18} aria-hidden="true" className="file-locked" />
            )}
            {file.name}
          </p>
          <p className="file-meta">
            {file.mine ? 'Yours' : `From ${file.owner.username}`} · {formatSize(file.size)} ·{' '}
            {dateFmt.format(new Date(file.updatedAt))}
          </p>
          <p className="file-policy">
            <span className={`level level-${file.level}`}>{file.level}</span>
            <span>{describePolicy(policy)}</span>
          </p>
          {!file.canOpen && (
            <p className="file-warning">Your own clearance doesn't satisfy this policy, so you can't open it.</p>
          )}
        </div>
        <div className="file-actions">
          {file.canOpen && (
            <button
              type="button"
              className="btn btn-quiet"
              disabled={!!busy}
              onClick={() => void run('download', () => download(file, 'plain', token))}
            >
              {busy === 'download' ? (
                <LoaderCircle className="spin" size={16} aria-hidden="true" />
              ) : (
                <Download size={16} aria-hidden="true" />
              )}
              Download
            </button>
          )}
          <button
            type="button"
            className="btn btn-link"
            disabled={!!busy}
            onClick={() => void run('tdf', () => download(file, 'tdf', token))}
            title="The encrypted file. Any OpenTDF client can open it, under the same policy."
          >
            Encrypted .tdf
          </button>
          {file.mine && file.canOpen && (
            <button
              type="button"
              className="btn btn-link"
              aria-expanded={mode === 'share'}
              disabled={!!busy}
              onClick={() => {
                setDraft(policy)
                setMode(mode === 'share' ? 'view' : 'share')
              }}
            >
              <UsersRound size={16} aria-hidden="true" />
              Change access
            </button>
          )}
          {file.mine && mode !== 'confirm-delete' && (
            <button
              type="button"
              className="btn btn-link btn-danger"
              disabled={!!busy}
              onClick={() => setMode('confirm-delete')}
              aria-label={`Delete ${file.name}`}
            >
              <Trash2 size={16} aria-hidden="true" />
            </button>
          )}
        </div>
      </div>

      {mode === 'confirm-delete' && (
        <div className="file-panel file-panel-danger">
          <p>Delete {file.name}? The encrypted file is removed for everyone. This can't be undone.</p>
          <div className="actions">
            <button
              type="button"
              className="btn btn-danger-solid"
              disabled={!!busy}
              onClick={() =>
                void run('delete', async () => {
                  await deleteFile(file.id, token)
                  onDeleted(file.id)
                })
              }
            >
              {busy === 'delete' && <LoaderCircle className="spin" size={16} aria-hidden="true" />}
              Delete file
            </button>
            <button type="button" className="btn btn-quiet" onClick={() => setMode('view')} disabled={!!busy}>
              Keep it
            </button>
          </div>
        </div>
      )}

      {mode === 'share' && (
        <div className="file-panel">
          <PolicyPicker
            idPrefix={file.id}
            scheme={scheme}
            value={draft}
            minLevel={file.classified}
            disabled={!!busy}
            onChange={setDraft}
          />
          <p className="policy-hint">
            The file is decrypted and encrypted again under the new policy. Encrypted copies downloaded before keep the
            old policy.
          </p>
          <div className="actions">
            <button
              type="button"
              className="btn btn-primary"
              disabled={!!busy}
              onClick={() =>
                void run('share', async () => {
                  const updated = await changePolicy(file.id, draft, token)
                  setMode('view')
                  onChanged(updated)
                })
              }
            >
              {busy === 'share' && <LoaderCircle className="spin" size={16} aria-hidden="true" />}
              Re-encrypt with new access
            </button>
            <button type="button" className="btn btn-quiet" onClick={() => setMode('view')} disabled={!!busy}>
              Cancel
            </button>
          </div>
        </div>
      )}

      {error && (
        <p className="notice notice-error" role="alert">
          {error}
        </p>
      )}
    </li>
  )
}
