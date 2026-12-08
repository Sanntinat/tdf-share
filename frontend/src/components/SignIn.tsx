import { LogIn } from 'lucide-react'
import { userManager } from '../auth'
import { Wordmark } from './Wordmark'

export function SignIn({ error }: { error?: string }) {
  return (
    <main className="signin">
      <div className="signin-inner">
        <Wordmark />
        <h1>Share files that carry their own access rules.</h1>
        <p className="lede">
          Every file is encrypted with OpenTDF before it is stored. Who can open it is decided by a policy that travels
          with the file, and every attempt to open it is logged.
        </p>
        <button type="button" className="btn btn-primary" onClick={() => void userManager.signinRedirect()}>
          <LogIn size={18} aria-hidden="true" />
          Sign in
        </button>
        {error && (
          <p className="notice notice-error" role="alert">
            Sign-in failed: {error}. Check that the identity provider is running and try again.
          </p>
        )}
      </div>
    </main>
  )
}
