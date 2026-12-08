import { useEffect, useState } from 'react'
import { type User, UserManager, WebStorageStateStore } from 'oidc-client-ts'
import { config } from './config'

// Authorization code flow with PKCE against any OIDC provider. Tokens live
// in sessionStorage, so closing the tab signs the user out.
export const userManager = new UserManager({
  authority: config.oidcAuthority,
  client_id: config.oidcClientId,
  redirect_uri: `${window.location.origin}/`,
  post_logout_redirect_uri: `${window.location.origin}/`,
  response_type: 'code',
  scope: 'openid profile email',
  automaticSilentRenew: true,
  userStore: new WebStorageStateStore({ store: window.sessionStorage }),
})

type AuthState =
  | { status: 'loading' }
  | { status: 'signed-out'; error?: string }
  | { status: 'signed-in'; user: User }

function isCallback(): boolean {
  const params = new URLSearchParams(window.location.search)
  return params.has('code') && params.has('state')
}

export function useAuth(): AuthState {
  const [state, setState] = useState<AuthState>({ status: 'loading' })

  useEffect(() => {
    let cancelled = false
    const set = (s: AuthState) => {
      if (!cancelled) setState(s)
    }

    async function init() {
      try {
        if (isCallback()) {
          const user = await userManager.signinRedirectCallback()
          window.history.replaceState({}, '', window.location.pathname)
          set({ status: 'signed-in', user })
          return
        }
        const user = await userManager.getUser()
        set(user && !user.expired ? { status: 'signed-in', user } : { status: 'signed-out' })
      } catch (err) {
        set({ status: 'signed-out', error: err instanceof Error ? err.message : String(err) })
      }
    }
    void init()

    const onLoaded = (user: User) => set({ status: 'signed-in', user })
    const onUnloaded = () => set({ status: 'signed-out' })
    userManager.events.addUserLoaded(onLoaded)
    userManager.events.addUserUnloaded(onUnloaded)
    return () => {
      cancelled = true
      userManager.events.removeUserLoaded(onLoaded)
      userManager.events.removeUserUnloaded(onUnloaded)
    }
  }, [])

  return state
}
