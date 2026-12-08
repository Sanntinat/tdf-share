// Runtime settings. They come from /config.js instead of build-time env vars
// so one Docker image works for every deployment.
export interface AppConfig {
  apiUrl: string
  oidcAuthority: string
  oidcClientId: string
  attributeNamespace: string
}

declare global {
  interface Window {
    __TDF_SHARE__?: Partial<AppConfig>
  }
}

const runtime = window.__TDF_SHARE__ ?? {}

export const config: AppConfig = {
  apiUrl: (runtime.apiUrl ?? '').replace(/\/$/, ''),
  oidcAuthority: runtime.oidcAuthority ?? 'http://localhost:8888/auth/realms/opentdf',
  oidcClientId: runtime.oidcClientId ?? 'tdf-share-web',
  attributeNamespace: runtime.attributeNamespace ?? 'tdf-share.local',
}
