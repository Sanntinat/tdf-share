import { Download, FileCheck2, LoaderCircle, ShieldAlert, ShieldCheck } from 'lucide-react'
import { useEffect, useState } from 'react'
import {
  type AuditAction,
  type AuditEvent,
  type AuditQuery,
  errorMessage,
  type ExportFormat,
  exportAudit,
  listAudit,
  type Verification,
  verifyAudit,
} from '../api'
import { departmentLabel } from '../describe'

const actionLabels: Record<AuditAction, string> = {
  upload: 'Encrypted and stored',
  download: 'Opened',
  access_denied: 'Access denied',
  policy_change: 'Changed who can open it',
  delete: 'Deleted',
  classify: 'Checked for sensitive data',
  audit_export: 'Exported the audit log',
}

const dateFmt = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' })

interface Props {
  token: string
  me: string
}

export function Activity({ token, me }: Props) {
  const [query, setQuery] = useState<AuditQuery>({})
  const [events, setEvents] = useState<AuditEvent[]>()
  const [next, setNext] = useState<number>()
  const [auditor, setAuditor] = useState(false)
  const [error, setError] = useState<string>()
  const [busy, setBusy] = useState<string>()
  const [verification, setVerification] = useState<Verification>()

  // Changing a filter clears the list right away; the effect refills it.
  function filter(change: (q: AuditQuery) => AuditQuery) {
    setEvents(undefined)
    setError(undefined)
    setQuery(change)
  }

  useEffect(() => {
    const ctrl = new AbortController()
    listAudit(query, token, ctrl.signal).then(
      (page) => {
        setEvents(page.events)
        setNext(page.next)
        setAuditor(page.auditor)
      },
      (err: unknown) => {
        if (!ctrl.signal.aborted) setError(errorMessage(err))
      },
    )
    return () => ctrl.abort()
  }, [query, token])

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

  const loadMore = () =>
    run('more', async () => {
      const page = await listAudit({ ...query, before: next }, token)
      setEvents((prev) => [...(prev ?? []), ...page.events])
      setNext(page.next)
    })

  const save = (format: ExportFormat) => run(format, () => exportAudit(query, format, token))

  const verify = () =>
    run('verify', async () => {
      setVerification(await verifyAudit(token))
    })

  return (
    <section className="activity" aria-labelledby="activity-title">
      <div className="workspace-head">
        <h1 id="activity-title">Activity</h1>
        <p className="lede">
          {auditor
            ? 'Every action on every file, as the audit log recorded it. Entries cannot be edited or removed, and each one is chained to the one before it, so tampering shows.'
            : 'What you did, and what others did with the files you own. People in the auditors group see everyone’s activity.'}
        </p>
      </div>

      <form className="filters" onSubmit={(e) => e.preventDefault()} aria-label="Filter the activity">
        <label>
          <span>Action</span>
          <select
            value={query.action ?? ''}
            onChange={(e) => filter((q) => ({ ...q, action: e.target.value as AuditAction | '' }))}
          >
            <option value="">All actions</option>
            {Object.entries(actionLabels).map(([value, label]) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </select>
        </label>
        <label>
          <span>From</span>
          <input
            type="date"
            value={query.since ?? ''}
            onChange={(e) => filter((q) => ({ ...q, since: e.target.value || undefined }))}
          />
        </label>
        <label>
          <span>To</span>
          <input
            type="date"
            value={query.until ?? ''}
            onChange={(e) => filter((q) => ({ ...q, until: e.target.value || undefined }))}
          />
        </label>
        <label className="filters-check">
          <input
            type="checkbox"
            checked={query.outcome === 'denied'}
            onChange={(e) => filter((q) => ({ ...q, outcome: e.target.checked ? 'denied' : undefined }))}
          />
          <span>Only denied</span>
        </label>
      </form>

      <div className="activity-tools">
        <span className="activity-tools-label">Export what is shown:</span>
        {(['csv', 'cef', 'ndjson'] as const).map((f) => (
          <button key={f} type="button" className="btn btn-quiet" disabled={!!busy} onClick={() => void save(f)}>
            {busy === f ? <LoaderCircle size={16} className="spin" aria-hidden="true" /> : <Download size={16} aria-hidden="true" />}
            {f.toUpperCase()}
          </button>
        ))}
        {auditor && (
          <button type="button" className="btn btn-quiet" disabled={!!busy} onClick={() => void verify()}>
            {busy === 'verify' ? (
              <LoaderCircle size={16} className="spin" aria-hidden="true" />
            ) : (
              <FileCheck2 size={16} aria-hidden="true" />
            )}
            Verify the chain
          </button>
        )}
      </div>
      <p className="activity-hint">
        CEF goes straight into Wazuh, Splunk, QRadar or Sentinel. CSV opens in a spreadsheet.
      </p>

      {verification && <VerificationNotice v={verification} />}
      {error && (
        <p className="notice notice-error" role="alert">
          {error}
        </p>
      )}
      {!events && !error && <p className="library-empty">Loading activity…</p>}
      {events && events.length === 0 && <p className="library-empty">No activity matches these filters.</p>}
      {events && events.length > 0 && (
        <ol className="events">
          {events.map((e) => (
            <EventRow key={e.id} event={e} me={me} />
          ))}
        </ol>
      )}
      {next !== undefined && next > 0 && (
        <button type="button" className="btn btn-quiet activity-more" disabled={!!busy} onClick={() => void loadMore()}>
          {busy === 'more' && <LoaderCircle size={16} className="spin" aria-hidden="true" />}
          Show older activity
        </button>
      )}
    </section>
  )
}

function VerificationNotice({ v }: { v: Verification }) {
  if (v.ok) {
    return (
      <p className="notice notice-ok" role="status">
        <ShieldCheck size={18} aria-hidden="true" />
        All {v.checked} entries check out: none was changed or removed.
      </p>
    )
  }
  return (
    <p className="notice notice-error" role="alert">
      <ShieldAlert size={18} aria-hidden="true" />
      The chain breaks at entry {v.broken_at}: {v.problem}. Someone changed the log outside tdf-share.
    </p>
  )
}

function EventRow({ event: e, me }: { event: AuditEvent; me: string }) {
  const denied = e.outcome === 'denied'
  const who = e.actor === me ? 'You' : e.actor
  const level = e.details?.level
  const departments = e.details?.departments
  return (
    <li className={`event${denied ? ' is-denied' : ''}`}>
      <p className="event-what">
        <span className="event-action">{actionLabels[e.action] ?? e.action}</span>
        {e.file_name && <span className="event-file">{e.file_name}</span>}
      </p>
      <p className="event-meta">
        <span>{who}</span>
        <time dateTime={e.time}>{dateFmt.format(new Date(e.time))}</time>
        {e.remote_ip && <span>from {e.remote_ip}</span>}
        {level && <span className={`level level-${level}`}>{level}</span>}
        {departments && <span>{departments.split(',').map(departmentLabel).join(', ')}</span>}
        {e.action === 'policy_change' && e.details?.previous_level && <span>was {e.details.previous_level}</span>}
        {e.action === 'audit_export' && e.details && (
          <span>
            {e.details.events} entries as {e.details.format?.toUpperCase()}
          </span>
        )}
      </p>
      <p className="event-hash" title={`Entry ${e.id}. Hash of the previous entry plus this one.`}>
        #{e.id} · {e.hash.slice(0, 16)}
      </p>
    </li>
  )
}
