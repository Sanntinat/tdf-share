# API tests with Postman

`tdf-share.postman_collection.json` exercises the whole API against a running stack: Keycloak, the OpenTDF platform and its key access server, the backend and the web app. Nothing is mocked. When bob gets a 403 here, it's the key access server refusing to hand him the key, the same as in the web app.

CI runs it on every pull request with [Newman](https://github.com/postmanlabs/newman) (the `API tests` workflow), and the deploy workflow runs the `Smoke` folder against the live site after each deploy.

## What it covers

| Folder | Requests | What it checks |
|---|---|---|
| Smoke | 6 | The web app, its security headers and runtime config, OIDC and OpenTDF discovery, and that the API turns away calls with no token or a forged one. Needs no account, so it's safe against production. |
| Identity and policy | 3 | What `/me` returns for alice and bob, and the policy scheme the web app builds its forms from. |
| Classifier | 4 | Plain notes come out internal, a contract with two CUITs confidential, a CSV with card numbers restricted, and the matched values are never echoed back. |
| Sharing lifecycle | 19 | One file from upload to deletion. alice uploads a contract for legal; bob can't list it, look it up or open it by its link; carol can't open it until alice shares it with finance. Then alice raises it to restricted, which locks her out as well (owning a file is not an entitlement), and she can no longer change its policy. carol still can open it, can't delete it, and alice can. |
| Audit log | 10 | Read back after the lifecycle deleted its file. alice still sees bob's denied attempt on it, without his IP address; bob sees only his own events; carol sees nothing she didn't do. dana, the auditor, sees the whole story in order, verifies the hash chain, and exports it as CEF; alice can't verify, gets her own events as CSV, and finds that export in the log. |
| Input validation | 4 | Unknown departments and levels get a 400 that names them, an unknown file id a 404, and rejected uploads leave nothing behind. |

On top of the per-request tests, every API response is checked for the `nosniff` and `no-store` headers, and every response for an answer under 10 seconds.

The documents the classifier reads are in [fixtures/](fixtures). The CUITs and card numbers in them are made up but pass their check digits, which is what the rules look for.

## Running it

Start the stack and run every folder:

```bash
docker compose up -d --build
WAIT_SECONDS=300 postman/run.sh
```

`run.sh` installs Newman from `package.json` the first time, waits for the API if `WAIT_SECONDS` is set, and writes a JUnit report to `postman/results/junit.xml`. Any other argument goes straight to Newman:

```bash
postman/run.sh --folder Classifier
postman/run.sh --folder "Sharing lifecycle" --verbose
```

Against a deployed site, only the smoke tests make sense:

```bash
ENVIRONMENT=production BASE_URL=https://tdf.example.org postman/run.sh --folder Smoke
```

## In the Postman app

Import the collection and `local.postman_environment.json`, pick the environment and send any request. You don't need to log in first: the collection's pre-request script sees which user a request is for (`{{alice_token}}`, `{{bob_token}}`, `{{carol_token}}` or `{{dana_token}}`), signs that user in and keeps the token until it expires.

Uploads point at files in `fixtures/`, relative to this folder. Set Postman's working directory (Settings, General, Working directory) to the `postman` folder of your clone, or pick the file again in the request body.

## How sign-in works

The web app signs in with the authorization code flow and PKCE, which needs a browser. For the tests, the local Keycloak realm also allows the password grant on the `tdf-share-web` client, so Newman can get a token for alice, bob, carol or dana with a single request. The backend only accepts tokens issued to `tdf-share-web`, so a separate test client wouldn't work.

The production realm in `deploy/prod/templates` keeps the password grant off, which is why only the `Smoke` folder runs there.

If your local Keycloak was created before this change, the existing client keeps its old settings. Either start from scratch with `docker compose down -v`, or turn on "Direct access grants" for `tdf-share-web` in the Keycloak admin console (http://localhost:8888/auth/admin, realm `opentdf`).

## Adding a request

Add it in the Postman app, in the folder it belongs to, with Bearer auth set to the token variable of the user it runs as. Write the checks in its Tests tab with `pm.test`. Then export the collection (format v2.1) over `tdf-share.postman_collection.json` and run `postman/run.sh` before opening the pull request.
