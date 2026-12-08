# tdf-share

Self-hosted file sharing where every file carries its own access policy. Files are encrypted with [OpenTDF](https://opentdf.io), a classifier reads each document to decide how sensitive it is, and every access is written to an audit log. It runs on your laptop with one `docker compose up`, and on a small cloud VM with the same files.

[![CI](https://github.com/Sanntinat/tdf-share/actions/workflows/ci.yml/badge.svg)](https://github.com/Sanntinat/tdf-share/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/Go_1.26-00ADD8?style=flat-square&logo=go&logoColor=white)
![React](https://img.shields.io/badge/React_19-61DAFB?style=flat-square&logo=react&logoColor=black)
![OpenTDF](https://img.shields.io/badge/OpenTDF-1f3a34?style=flat-square)
![Docker](https://img.shields.io/badge/Docker_Compose-2496ED?style=flat-square&logo=docker&logoColor=white)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue?style=flat-square)](LICENSE)

`Go` `React 19` `TypeScript` `Vite` `OpenTDF` `Keycloak` `OpenID Connect` `PostgreSQL` `Docker` `Ollama` `GitHub Actions`

![Checking a file: a contract with a card number and a CUIT comes back as restricted](docs/images/check-a-file.png)

## Why I built it

Most file sharing tools protect the place where a file lives. Once someone downloads it, the protection is gone. OpenTDF flips that around: the file is encrypted, and the policy that says who may open it is bound to the file itself, so it travels with every copy. Each time someone tries to open it, a key access server checks the policy and logs the attempt.

I'm taking Cisco's Junior Cybersecurity Analyst path and contributing to [opentdf/platform](https://github.com/opentdf/platform), and I wanted a project that puts data-centric security to real use. The part nobody wants to do by hand is deciding which policy a document needs, so tdf-share reads the document and suggests one: a contract with tax IDs is confidential, a spreadsheet with card numbers is restricted.

## What it does today

This is the first stage. The pieces that everything else builds on are in place and tested end to end:

- **Sign-in with any OpenID Connect provider.** The compose stack ships Keycloak with two sample users. The web app uses the authorization code flow with PKCE, and the API validates every token.
- **Document classification.** Upload a text, CSV, JSON or Markdown file and get back a sensitivity level (public, internal, confidential, restricted), the categories found and the OpenTDF attribute the file would get.
- **Rules that know what they're looking for.** Payment cards are checked with Luhn, CUIT/CUIL and CBU with their check digits, DNI numbers only count next to the word DNI, and private keys and AWS access keys are flagged as restricted. A fuzz test keeps odd input from breaking anything.
- **An optional language model on top.** Ollama (local, the default), any OpenAI compatible API, or Anthropic. The model can raise the level the rules found but never lower it, so a prompt hidden inside a document can't talk its way down to public. If the model is down, the rules still answer.
- **Audit events** for every classification, as JSON lines on stdout that any log collector or SIEM can pick up. They hold metadata only: the matched values never leave the classifier.
- **The full OpenTDF platform** (policy, key access server, entity resolution) running in the same compose file, already accepting the users' tokens.

## Roadmap

1. **Foundation** (done): sign-in, classifier, compose stack with OpenTDF, CI and multi-arch images.
2. **Encrypt and share:** create the classification and department attributes in OpenTDF on first start, map Keycloak groups to entitlements, encrypt uploads into TDF files, and let people with the right attributes download and decrypt them.
3. **Audit log you can query:** an append-only table in Postgres, a page to browse it, denied attempts reported by the key access server, and export for a SIEM.
4. **Better classification:** text extraction for PDF and DOCX, Amazon Bedrock as a provider, and a labeled set of documents to measure how often the classifier gets it right.
5. **Deploy anywhere, move anytime:** Terraform for AWS and for an Oracle Cloud Always Free VM, running the same images and the same compose file; automatic TLS; one script to back up and restore Postgres, the stored files and the KAS keys; DNS that can point to either host; and budget alerts on both clouds. The idea is to keep a demo on the free VM and move it to AWS when I want to show the AWS setup, without losing data.

## How it works

```mermaid
flowchart LR
    user([Browser]) -->|sign in, PKCE| kc[Keycloak]
    user -->|HTTPS| web[web<br/>nginx + React]
    web -->|/api| api[backend<br/>Go]
    api -->|verify token| kc
    api --> cls[classifier<br/>rules + optional LLM]
    cls -.-> llm[(Ollama / OpenAI /<br/>Anthropic)]
    api -.->|encrypt, policy| otdf[OpenTDF platform<br/>policy + KAS + ERS]
    otdf --> kc
    otdf --> db[(Postgres)]
    api -.-> files[(encrypted files)]
```

Dashed lines are optional or arrive in the next stage.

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

One detail took a while to get right: tokens carry the issuer the browser sees (`http://localhost:8888`), but inside Docker `localhost` is the container itself, so the OpenTDF platform couldn't reach that URL to validate them. The compose file runs a tiny socat proxy that owns the platform's network namespace and forwards its `localhost:8888` to Keycloak. The same issuer then works inside and outside the containers, with no `/etc/hosts` edits. The backend solves the same problem with a separate discovery URL.

## Quick start

You need Docker with Compose v2 and about 4 GB of free RAM (Keycloak and the OpenTDF platform take most of it).

```bash
git clone https://github.com/Sanntinat/tdf-share.git
cd tdf-share
cp .env.example .env
docker compose up -d --build
```

The first start takes a couple of minutes while Keycloak boots and the realm is created. Then open http://localhost:3000 and sign in as `alice` / `alice` (group legal) or `bob` / `bob` (group engineering).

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
# Backend: API on :8081 (needs Keycloak from the compose stack)
docker compose up -d keycloak opentdf-provision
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

## Project layout

```
backend/
  cmd/tdf-share/      entry point and wiring
  internal/auth/      OIDC token validation and middleware
  internal/classify/  rule engine, LLM classifier and providers
  internal/audit/     audit events
  internal/storage/   encrypted object storage (local disk today)
  internal/httpapi/   routes, validation, security headers
frontend/             React + TypeScript (Vite), served by nginx
deploy/opentdf/       platform config and Keycloak realm for compose
docs/                 self-hosting guide
```

## Contributing

Issues and pull requests are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to set things up, where to start, and how to add a classifier rule or an LLM provider. Please report security problems privately as described in [SECURITY.md](SECURITY.md).

## Author

Santiago Natalichio Bestosini · [Portfolio](https://santiago-natalichio.vercel.app) · [LinkedIn](https://www.linkedin.com/in/santiago-natalichio-bestosini/) · [GitHub](https://github.com/Sanntinat)

Licensed under the [Apache License 2.0](LICENSE).
