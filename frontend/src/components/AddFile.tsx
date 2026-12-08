import { FileSearch, LoaderCircle, LockKeyhole, Upload } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import {
  type Classification,
  classifyFile,
  errorMessage,
  type Policy,
  type PolicyScheme,
  type StoredFile,
  uploadFile,
} from '../api'
import { PolicyPicker } from './PolicyPicker'
import { Result } from './Result'

type State =
  | { status: 'idle' }
  | { status: 'checking'; file: File }
  | { status: 'review'; file: File; result: Classification; policy: Policy; error?: string }
  | { status: 'encrypting'; file: File; result: Classification; policy: Policy }

interface Props {
  token: string
  scheme: PolicyScheme
  // Departments the signed-in person belongs to: the default audience.
  myDepartments: string[]
  onStored: (f: StoredFile) => void
}

export function AddFile({ token, scheme, myDepartments, onStored }: Props) {
  const [state, setState] = useState<State>({ status: 'idle' })
  const [checkError, setCheckError] = useState<string>()
  const [dragging, setDragging] = useState(false)
  const abortRef = useRef<AbortController | null>(null)

  useEffect(() => () => abortRef.current?.abort(), [])

  async function check(file: File) {
    abortRef.current?.abort()
    const ctrl = new AbortController()
    abortRef.current = ctrl
    setCheckError(undefined)
    setState({ status: 'checking', file })
    try {
      const result = await classifyFile(file, token, ctrl.signal)
      const departments = scheme.departments.filter((d) => myDepartments.includes(d))
      setState({ status: 'review', file, result, policy: { level: result.level, departments } })
    } catch (err) {
      if (ctrl.signal.aborted) return
      setCheckError(errorMessage(err))
      setState({ status: 'idle' })
    }
  }

  async function encrypt() {
    if (state.status !== 'review') return
    const { file, result, policy } = state
    setState({ status: 'encrypting', file, result, policy })
    try {
      const stored = await uploadFile(file, policy, token)
      setState({ status: 'idle' })
      onStored(stored.file)
    } catch (err) {
      setState({ status: 'review', file, result, policy, error: errorMessage(err) })
    }
  }

  function onFiles(files: FileList | null) {
    const file = files?.[0]
    if (file) void check(file)
  }

  if (state.status === 'review' || state.status === 'encrypting') {
    const busy = state.status === 'encrypting'
    return (
      <section className="addfile" aria-labelledby="addfile-title">
        <h2 id="addfile-title">Who should open {state.file.name}?</h2>
        <Result fileName={state.file.name} result={state.result} />
        <PolicyPicker
          idPrefix="new"
          scheme={scheme}
          value={state.policy}
          minLevel={state.result.level}
          disabled={busy}
          onChange={(policy) => state.status === 'review' && setState({ ...state, policy, error: undefined })}
        />
        {state.status === 'review' && state.error && (
          <p className="notice notice-error" role="alert">
            {state.error}
          </p>
        )}
        <div className="actions">
          <button type="button" className="btn btn-primary" onClick={() => void encrypt()} disabled={busy}>
            {busy ? (
              <LoaderCircle className="spin" size={18} aria-hidden="true" />
            ) : (
              <LockKeyhole size={18} aria-hidden="true" />
            )}
            {busy ? 'Encrypting' : 'Encrypt and store'}
          </button>
          <button type="button" className="btn btn-quiet" onClick={() => setState({ status: 'idle' })} disabled={busy}>
            Cancel
          </button>
        </div>
      </section>
    )
  }

  const busy = state.status === 'checking'
  return (
    <section className="addfile" aria-labelledby="addfile-title">
      <h2 id="addfile-title" className="visually-hidden">
        Add a file
      </h2>
      <label
        className={`dropzone${dragging ? ' is-dragging' : ''}${busy ? ' is-busy' : ''}`}
        onDragOver={(e) => {
          e.preventDefault()
          setDragging(true)
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={(e) => {
          e.preventDefault()
          setDragging(false)
          onFiles(e.dataTransfer.files)
        }}
      >
        <input
          type="file"
          className="visually-hidden"
          disabled={busy}
          onChange={(e) => {
            onFiles(e.target.files)
            e.target.value = ''
          }}
        />
        {busy ? <LoaderCircle className="spin" size={28} aria-hidden="true" /> : <Upload size={28} aria-hidden="true" />}
        <span className="dropzone-title">{busy ? `Reading ${state.file.name}` : 'Drop a file to encrypt, or choose one'}</span>
        <span className="dropzone-hint">
          It is classified first, then you decide who can open it. Text, CSV, JSON and Markdown are inspected. Up to 50 MB.
        </span>
      </label>
      {checkError && (
        <p className="notice notice-error" role="alert">
          <FileSearch size={18} aria-hidden="true" />
          {checkError}
        </p>
      )}
    </section>
  )
}
