// Local development defaults. The Docker image replaces this file at start
// with values from environment variables (see frontend/docker-entrypoint.sh).
window.__TDF_SHARE__ = {
  apiUrl: '',
  oidcAuthority: 'http://localhost:8888/auth/realms/opentdf',
  oidcClientId: 'tdf-share-web',
  attributeNamespace: 'tdf-share.local',
}
