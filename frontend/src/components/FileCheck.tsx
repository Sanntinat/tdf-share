import { FileSearch, LoaderCircle, Upload } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { ApiError, type Classification, classifyFile } from '../api'
import { Result } from './Result'

type State =
  | { status: 'idle' }
  | { status: 'checking'; file: File }
  | { status: 'done'; file: File; result: Classification }
  | { status: 'error'; file: File; message: string }

export function FileCheck({ token }: { token: string }) {
  const [state, setState] = useState<State>({ status: 'idle' })
  const [dragging, setDragging] = useState(false)
  const inputRef = useRef<HTMLInputElement>(null)
  const abortRef = useRef<AbortController | null>(null)

  useEffect(() => () => abortRef.current?.abort(), [])

  async function check(file: File) {
    abortRef.current?.abort()
    const ctrl = new AbortController()
    abortRef.current = ctrl
    setState({ status: 'checking', file })
    try {
      const result = await classifyFile(file, token, ctrl.signal)
      setState({ status: 'done', file, result })
    } catch (err) {
      if (ctrl.signal.aborted) return
      const message =
        err instanceof ApiError
          ? err.status === 401
            ? 'Your session expired. Sign in again to keep going.'
            : err.message
          : 'Could not reach the server. Check that the backend is running.'
      setState({ status: 'error', file, message })
    }
  }

  function onFiles(files: FileList | null) {
    const file = files?.[0]
    if (file) void check(file)
  }

  const busy = state.status === 'checking'

  return (
    <section className="filecheck" aria-labelledby="filecheck-title">
      <div className="filecheck-head">
        <h1 id="filecheck-title">Check a file</h1>
        <p className="lede">
          Drop a document to see how sensitive it is and which policy it would get. The file is read once and not kept.
        </p>
      </div>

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
          ref={inputRef}
          type="file"
          className="visually-hidden"
          disabled={busy}
          onChange={(e) => {
            onFiles(e.target.files)
            e.target.value = ''
          }}
        />
        {busy ? (
          <LoaderCircle className="spin" size={28} aria-hidden="true" />
        ) : (
          <Upload size={28} aria-hidden="true" />
        )}
        <span className="dropzone-title">
          {busy ? `Reading ${state.file.name}` : 'Drop a file here, or choose one'}
        </span>
        <span className="dropzone-hint">Text, CSV, JSON and Markdown are inspected. Up to 50 MB.</span>
      </label>

      <div aria-live="polite">
        {state.status === 'done' && <Result fileName={state.file.name} result={state.result} />}
        {state.status === 'error' && (
          <p className="notice notice-error" role="alert">
            <FileSearch size={18} aria-hidden="true" />
            {state.message}
          </p>
        )}
      </div>
    </section>
  )
}
