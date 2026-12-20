# tdf-share

Self-hosted file sharing where every file carries its own access policy. Files are encrypted with [OpenTDF](https://opentdf.io), a classifier reads each document to decide how sensitive it is, and every access is written to an audit log. It runs on your laptop with one `docker compose up`, and on a small cloud VM with the same files.

[![CI](https://github.com/Sanntinat/tdf-share/actions/workflows/ci.yml/badge.svg)](https://github.com/Sanntinat/tdf-share/actions/workflows/ci.yml)
[![API tests](https://github.com/Sanntinat/tdf-share/actions/workflows/api-tests.yml/badge.svg)](https://github.com/Sanntinat/tdf-share/actions/workflows/api-tests.yml)
![Go](https://img.shields.io/badge/Go_1.26-00ADD8?style=flat-square&logo=go&logoColor=white)
![React](https://img.shields.io/badge/React_19-61DAFB?style=flat-square&logo=react&logoColor=black)
![OpenTDF](https://img.shields.io/badge/OpenTDF-1f3a34?style=flat-square)
![Docker](https://img.shields.io/badge/Docker_Compose-2496ED?style=flat-square&logo=docker&logoColor=white)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue?style=flat-square)](LICENSE)

`Go` `React 19` `TypeScript` `Vite` `OpenTDF` `Keycloak` `OpenID Connect` `PostgreSQL` `Docker` `Ollama` `GitHub Actions` `Postman` `Newman` `Playwright` `OWASP ZAP`

![Uploading a contract: the classifier rates it confidential and alice picks who can open it](docs/images/upload-review.png)

## Why I built it

Most file sharing tools protect the place where a file lives. Once someone downloads it, the protection is gone. OpenTDF flips that around: the file is encrypted, and the policy that says who may open it is bound to the file itself, so it travels with every copy. Each time someone tries to open it, a key access server checks the policy and logs the attempt.

I'm taking Cisco's Junior Cybersecurity Analyst path, and I wanted a project that puts data-centric security to real use. The part nobody wants to do by hand is deciding which policy a document needs, so tdf-share reads the document and suggests one: a contract with tax IDs is confidential, a spreadsheet with card numbers is restricted.

## What it does today

You drop a file, tdf-share reads it and suggests a classification, you pick the departments that should see it, and the file is stored encrypted with that policy inside. When someone tries to open it, the OpenTDF key access server checks the policy against who they are and logs the attempt.

- **Encryption with OpenTDF.** Every upload becomes a TDF file bound to two attributes: a classification (public, internal, confidential, restricted, as a hierarchy) and the departments it is shared with (any of legal, hr, engineering, finance, configurable). A `setup` command creates the attributes and maps Keycloak groups to them on first start, and only adds what is missing on later runs.
- **The platform decides, not the backend.** The backend calls OpenTDF with the person's own access token, for encrypting, for opening and for listing. It holds no credential that could open a file on its own, and the key access server's log names the real person. Files nobody shared with you don't show up in your list, and a direct link still ends in a 403 from the key access server, written to the audit log.
- **Changing who has access.** The owner can raise the level or add and remove departments. A TDF's policy is bound to its key, so the file is decrypted and encrypted again under the new policy. The level can go up from what the classifier found, never down.
- **The encrypted file is yours too.** Anyone who can see a file can download the `.tdf` itself. It stays protected outside tdf-share: any OpenTDF client can open it, under the same policy.
- **Document classification.** Text, CSV, JSON and Markdown files are read and rated. Payment cards are checked with Luhn, CUIT/CUIL and CBU with their check digits, DNI numbers only count next to the word DNI, and private keys and AWS access keys are flagged as restricted. A fuzz test keeps odd input from breaking anything.
- **An optional language model on top.** Ollama (local, the default), any OpenAI compatible API, or Anthropic. The model can raise the level the rules found but never lower it, so a prompt hidden inside a document can't talk its way down to public. If the model is down, the rules still answer.
- **An audit log you can query.** Uploads, downloads, denied attempts, policy changes, deletions and exports go to an append-only table in Postgres. The table refuses `UPDATE`, `DELETE` and `TRUNCATE` through triggers, and each row stores the SHA-256 of the previous row's hash plus its own content, so even someone who gets past the triggers leaves a break that `tdf-share verify-audit` (or the Verify button) points to. Everyone sees what they did and what others did with the files they own, including a colleague's denied attempt; people in the `auditors` group see everything. Exports come as CSV, NDJSON or CEF for Wazuh, Splunk, QRadar or Sentinel, and the same events still go to stdout as JSON lines. Events hold metadata only: the matched values never leave the classifier.

![The library: alice's files with their level and who can open them](docs/images/library.png)

![The activity page as dana, the auditor: a denied attempt in red, the chain verified, and export buttons](docs/images/activity.png)

## Roadmap

1. **Foundation** (done): sign-in, classifier, compose stack with OpenTDF, CI and multi-arch images.
2. **Encrypt and share** (done): classification and department attributes in OpenTDF, Keycloak groups mapped to entitlements, encrypted uploads, sharing by department, and downloads checked by the key access server.
3. **Audit log you can query** (done): an append-only, hash-chained table in Postgres (the file catalog moved there too), a page to browse and filter it, and export to CSV, NDJSON and CEF. Still open: denials that happen when someone opens a downloaded `.tdf` with another OpenTDF client only show up in the key access server's own log.
4. **Better classification:** text extraction for PDF and DOCX, Amazon Bedrock as a provider, and a labeled set of documents to measure how often the classifier gets it right.
5. **Deploy anywhere, move anytime** (done): a production override with one domain and automatic HTTPS through Caddy, Terraform for an AWS Graviton instance and an Oracle Cloud Always Free VM, scripts to back up and restore Postgres, the stored files and the KAS keys, and GitHub Actions that deploy every push to `main`, back up every night to S3 (encrypted with age), and move the live site from one cloud to the other with its data, rolling back if anything fails. Budget alerts on both clouds. [docs/deploy.md](docs/deploy.md) has the details.

## How it works

```mermaid
flowchart LR
    user([Browser]) -->|sign in, PKCE| kc[Keycloak]
    user -->|HTTPS| web[web<br/>nginx + React]
    web -->|/api| api[backend<br/>Go]
    api -->|verify token| kc
    api --> cls[classifier<br/>rules + optional LLM]
    cls -.-> llm[(Ollama / OpenAI /<br/>Anthropic)]
    api -->|user's token: encrypt,<br/>decide, rewrap| otdf[OpenTDF platform<br/>policy + KAS]
    setup[tdf-share setup] -->|attributes and<br/>subject mappings| otdf
    otdf --> db[(Postgres)]
    api -->|catalog +<br/>audit log| db
    api --> files[(TDF files)]
```

Access is decided by two attributes and a few subject mappings:

| Attribute | Rule | Who gets it |
|---|---|---|
| `classification/internal` (and `public`) | hierarchy | everyone with the `opentdf-standard` role |
| `classification/confidential` | hierarchy | Keycloak group `clearance-confidential` |
| `classification/restricted` | hierarchy | Keycloak group `clearance-restricted` |
| `department/<name>` | any of | Keycloak group with the same name |

The platform resolves entitlements from the claims in the person's token (groups and realm roles), so there is no service account with admin rights over Keycloak. With the sample users, alice (legal, confidential clearance) can open a confidential legal contract, bob (engineering) can't, and carol (finance, restricted clearance) can once alice shares it with finance.

The backend is plain `net/http` with no framework. The classifier is two small interfaces, so adding a rule or a model provider doesn't touch the rest of the code:

```go
type Classifier interface {
    Classify(ctx context.Context, doc Document) (Result, error)
}

// One per LLM provider: Ollama, OpenAI compatible, Anthropic.
type Completer interface {
    Name() string
    Complete(ctx context.Context, system, user string) (string, error)
}
```

One detail took a while to get right: tokens carry the issuer the browser sees (`http://localhost:8888`), and every TDF names the key access server the browser sees (`http://localhost:8080`), but inside Docker `localhost` is the container itself. The compose file runs a tiny socat proxy that owns a network namespace shared by the platform and the backend: there, `localhost:8888` is forwarded to Keycloak and `localhost:8080` is the platform itself. The same URLs then work inside and outside the containers, with no `/etc/hosts` edits.

## Quick start

You need Docker with Compose v2 and about 4 GB of free RAM (Keycloak and the OpenTDF platform take most of it).

```bash
git clone https://github.com/Sanntinat/tdf-share.git
cd tdf-share
cp .env.example .env
docker compose up -d --build
```

The first start takes a couple of minutes while Keycloak boots and the realm is created. Then open http://localhost:3000 and sign in as `alice` / `alice` (legal, confidential clearance), `bob` / `bob` (engineering) or `carol` / `carol` (finance, restricted clearance). Upload something as alice, then sign in as bob or carol to see what they can open. `dana` / `dana` is in the `auditors` group: she can't open any file, but her Activity page shows everyone's.

To add the local language model:

```bash
docker compose --profile llm up -d       # downloads llama3.2:3b the first time
# then set LLM_PROVIDER=ollama and LLM_BASE_URL=http://ollama:11434 in .env
docker compose up -d backend
```

Using OpenAI, an OpenAI compatible server or Anthropic instead is a matter of setting `LLM_PROVIDER`, `LLM_MODEL` and `LLM_API_KEY`. Every setting is described in [.env.example](.env.example).

The passwords and client secrets in this setup are development defaults. Read [docs/self-hosting.md](docs/self-hosting.md) before putting it on a network: it covers changing them, running behind a domain with TLS, backups, and why losing the KAS keys means losing every file.

## Development

```bash
# Backend: API on :8081 (needs Keycloak and the OpenTDF platform from the compose stack)
docker compose up -d opentdf-server tdf-share-setup
OIDC_ISSUER=http://localhost:8888/auth/realms/opentdf make -C backend run

# Frontend: http://localhost:5173, proxies /api to the backend
cd frontend && npm install && npm run dev
```

```bash
make -C backend test   # unit tests with the race detector
make -C backend lint   # go vet and golangci-lint
make -C backend sec    # gosec and govulncheck
make -C backend fuzz   # fuzz the rule classifier for 30 seconds
```

CI runs all of that, plus the frontend lint, build and `npm audit`, and builds both images for amd64 and arm64. Images are published to GitHub Container Registry from `main` (`edge`) and from version tags.

### API tests

The unit tests mock OpenTDF. A Postman collection in [postman/](postman) does the opposite: it starts from a real stack and walks through what people actually do. alice uploads a contract and the classifier rates it confidential, bob tries to open it through a direct link and the key access server refuses, carol gets in once alice shares it with finance, and alice locks herself out by raising it to restricted. Then the audit log is read back as each of them, and as dana the auditor. 46 requests and about 180 assertions, including the hardening headers on every API response.

```bash
docker compose up -d --build
WAIT_SECONDS=300 postman/run.sh                # every folder, with Newman
postman/run.sh --folder Classifier             # just one
```

The `API tests` workflow runs it on every pull request against a stack built from that commit, and the deploy workflow runs the smoke folder against the live site after each deploy. [postman/README.md](postman/README.md) covers importing it into the Postman app and adding requests.

### Browser tests and security scan

Postman checks the rules at the API. [e2e/](e2e) checks the same story through the web app with Playwright, which is what a person actually sees: signing in through Keycloak, choosing a file, the classifier's verdict and the review step, the decrypted download matching the original byte for byte and the `.tdf` holding no plain text, bob and carol not seeing the file until it's shared, dana reading the denied attempt in the Activity page and verifying the hash chain, and the file gone for everyone once alice deletes it. Every page has to run without a console error, so a script or request the Content-Security-Policy blocks fails the test.

After the browser tests the same workflow runs an [OWASP ZAP](https://www.zaproxy.org) baseline scan of the web app. Its first run found that the web app was served without a Content-Security-Policy; nginx now sends one that only allows the app's own scripts and styles and names the identity provider for the sign-in. The rules are in [.zap/rules.tsv](.zap/rules.tsv): a few are ignored, each with the reason next to it, and a finding from any other listed rule fails the job.

```bash
docker compose up -d --build
(cd e2e && npm ci && npx playwright install chromium && npx playwright test)
mkdir -p zap && cp .zap/rules.tsv zap/ && chmod 777 zap
docker run --rm --network host -v "$PWD/zap:/zap/wrk" zaproxy/zap-stable zap-baseline.py -t http://localhost:3000 -c rules.tsv -r report.html
```

## Project layout

```
backend/
  cmd/tdf-share/      entry point and wiring
  internal/auth/      OIDC token validation and middleware
  internal/classify/  rule engine, LLM classifier and providers
  internal/audit/     audit events, hash chain, filters and CSV/NDJSON/CEF export
  internal/policy/    attribute scheme and the setup that creates it in OpenTDF
  internal/opentdf/   encrypt, decrypt and access decisions with the user's token
  internal/catalog/   file names, owners and policies (interface + JSON files for development)
  internal/pgstore/   Postgres: catalog, audit log and embedded migrations
  internal/storage/   encrypted object storage (local disk today)
  internal/httpapi/   routes, validation, security headers
frontend/             React + TypeScript (Vite), served by nginx
postman/              API test collection, environments and fixtures (Newman)
e2e/                  browser tests (Playwright) against the running stack
.zap/                 OWASP ZAP baseline rules
deploy/opentdf/       platform config and Keycloak realm for compose
deploy/prod/          production override: Caddy, one domain, config templates
deploy/scripts/       up, health, backup, restore, DNS and CI helpers
deploy/terraform/     AWS and Oracle Cloud hosts
deploy/host/          cloud-init shared by both hosts
docs/                 self-hosting and deploy guides
```

## Contributing

Issues and pull requests are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to set things up, where to start, and how to add a classifier rule or an LLM provider. Please report security problems privately as described in [SECURITY.md](SECURITY.md).

## Author

Santiago Natalichio Bestosini · [Portfolio](https://santiago-natalichio.vercel.app) · [LinkedIn](https://www.linkedin.com/in/santiago-natalichio-bestosini/) · [GitHub](https://github.com/Sanntinat)

Licensed under the [Apache License 2.0](LICENSE).
