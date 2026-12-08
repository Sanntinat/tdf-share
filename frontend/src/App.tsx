import { LogOut } from 'lucide-react'
import { useAuth, userManager } from './auth'
import { FileCheck } from './components/FileCheck'
import { SignIn } from './components/SignIn'
import { Wordmark } from './components/Wordmark'

export default function App() {
  const auth = useAuth()

  if (auth.status === 'loading') {
    return <div className="boot" aria-busy="true" />
  }
  if (auth.status === 'signed-out') {
    return <SignIn error={auth.error} />
  }

  const profile = auth.user.profile
  const name = profile.preferred_username ?? profile.email ?? profile.sub

  return (
    <div className="app">
      <header className="topbar">
        <Wordmark />
        <div className="topbar-user">
          <span className="topbar-name">{name}</span>
          <button type="button" className="btn btn-quiet" onClick={() => void userManager.signoutRedirect()}>
            <LogOut size={16} aria-hidden="true" />
            Sign out
          </button>
        </div>
      </header>
      <main className="page">
        <FileCheck token={auth.user.access_token} />
      </main>
    </div>
  )
}
