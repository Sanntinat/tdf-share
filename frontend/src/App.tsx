import { LogOut } from 'lucide-react'
import { useEffect, useState, useSyncExternalStore } from 'react'
import { errorMessage, getPolicyScheme, listFiles, type PolicyScheme, type StoredFile } from './api'
import { useAuth, userManager } from './auth'
import { Activity } from './components/Activity'
import { AddFile } from './components/AddFile'
import { Library } from './components/Library'
import { SignIn } from './components/SignIn'
import { Wordmark } from './components/Wordmark'

type View = 'files' | 'activity'

function subscribeHash(onChange: () => void) {
  window.addEventListener('hashchange', onChange)
  return () => window.removeEventListener('hashchange', onChange)
}

function useView(): View {
  const hash = useSyncExternalStore(subscribeHash, () => window.location.hash)
  return hash === '#/activity' ? 'activity' : 'files'
}

export default function App() {
  const auth = useAuth()
  const view = useView()

  if (auth.status === 'loading') {
    return <div className="boot" aria-busy="true" />
  }
  if (auth.status === 'signed-out') {
    return <SignIn error={auth.error} />
  }

  const profile = auth.user.profile
  const name = profile.preferred_username ?? profile.email ?? profile.sub
  const groups = Array.isArray(profile.groups) ? (profile.groups as string[]) : []

  return (
    <div className="app">
      <header className="topbar">
        <Wordmark />
        <nav className="topnav" aria-label="Sections">
          <a href="#/" aria-current={view === 'files' ? 'page' : undefined}>
            Files
          </a>
          <a href="#/activity" aria-current={view === 'activity' ? 'page' : undefined}>
            Activity
          </a>
        </nav>
        <div className="topbar-user">
          <span className="topbar-name">{name}</span>
          <button type="button" className="btn btn-quiet" onClick={() => void userManager.signoutRedirect()}>
            <LogOut size={16} aria-hidden="true" />
            <span className="signout-label">Sign out</span>
          </button>
        </div>
      </header>
      <main className="page">
        {view === 'activity' ? (
          <Activity token={auth.user.access_token} me={name} />
        ) : (
          <Workspace token={auth.user.access_token} groups={groups} />
        )}
      </main>
    </div>
  )
}

function Workspace({ token, groups }: { token: string; groups: string[] }) {
  const [scheme, setScheme] = useState<PolicyScheme>()
  const [files, setFiles] = useState<StoredFile[]>()
  const [error, setError] = useState<string>()
  const [highlight, setHighlight] = useState<string>()

  useEffect(() => {
    let current = true
    Promise.all([getPolicyScheme(token), listFiles(token)]).then(
      ([s, f]) => {
        if (!current) return
        setScheme(s)
        setFiles(f)
        setError(undefined)
      },
      (err: unknown) => current && setError(errorMessage(err)),
    )
    return () => {
      current = false
    }
  }, [token])

  return (
    <div className="workspace">
      <div className="workspace-head">
        <h1>Share files that protect themselves</h1>
        <p className="lede">
          Every file is encrypted with OpenTDF and carries its own access policy. The key server checks that policy each
          time someone opens it.
        </p>
      </div>
      {scheme && (
        <AddFile
          token={token}
          scheme={scheme}
          myDepartments={groups}
          onStored={(f) => {
            setHighlight(f.id)
            setFiles((prev) => [f, ...(prev ?? [])])
          }}
        />
      )}
      {(scheme || error) && (
        <Library
          token={token}
          scheme={scheme ?? { namespace: '', levels: [], departments: [] }}
          files={files}
          loadError={error}
          highlight={highlight}
          onChanged={(f) => setFiles((prev) => prev?.map((x) => (x.id === f.id ? f : x)))}
          onDeleted={(id) => setFiles((prev) => prev?.filter((x) => x.id !== id))}
        />
      )}
    </div>
  )
}
