# Self-hosting tdf-share

The `docker-compose.yml` in the repo root is meant for real use, not only for trying things out. This guide covers what to change before the stack is reachable by anyone else.

## Requirements

- Docker Engine 24+ with Compose v2.
- About 4 GB of RAM for the base stack. Add 3 to 4 GB if you run Ollama.
- amd64 or arm64. Every image in the stack has an arm64 build, so an ARM VM (for example an Oracle Cloud Ampere A1 instance or an AWS Graviton one) works.

## What runs

| Service | What it does | Port |
| --- | --- | --- |
| `web` | React app behind nginx; proxies `/api` to the backend | 3000 |
| `backend` | tdf-share API, sharing the `opentdf` network namespace | internal |
| `keycloak` | Identity provider (OpenID Connect) | 8888 |
| `opentdf` / `opentdf-server` | OpenTDF platform: policy, key access server, entity resolution from token claims | 8080 |
| `opentdf-db` | Postgres for the platform, Keycloak in production, and tdf-share's catalog and audit log (`tdf_share` database) | internal |
| `tdf-share-db` | Creates the `tdf_share` role and database, then exits | none |
| `opentdf-keys` | Generates the KAS keys on first start, then exits | none |
| `opentdf-provision` | Creates the Keycloak realm, clients, groups and users, then exits | none |
| `tdf-share-setup` | Creates the OpenTDF attributes and subject mappings, then exits | none |
| `ollama`, `ollama-pull` | Optional local model, with `--profile llm` | internal |

## Before exposing it

The compose file on its own is for one machine: plain HTTP, ports 3000, 8080 and 8888, sample users with known passwords. For a server that other people reach, add the production override in `deploy/prod/`. It puts everything behind one domain with automatic HTTPS:

| Path on `https://DOMAIN` | Goes to |
| --- | --- |
| `/auth/*` | Keycloak |
| `/kas`, `/policy.*`, `/authorization*`, `/.well-known/opentdf-configuration` and the rest of the platform API | OpenTDF |
| everything else | the web app, which proxies `/api` to the backend |

It also runs Keycloak in production mode with its data in Postgres, stops publishing the internal ports, and renders the platform config and the Keycloak realm for your domain with fresh secrets, so nothing in the repository has to be edited.

```bash
# A name that points at this server, and ports 80 and 443 open
deploy/scripts/new-env.sh files.example.org > .env    # random secrets
less .env                                              # check LLM settings, departments
deploy/scripts/up.sh                                   # pull and start
deploy/scripts/health.sh                               # wait until every service answers
```

`up.sh` uses both compose files for you. To run compose commands by hand, use `docker compose -f docker-compose.yml -f deploy/prod/compose.prod.yml ...`, or set `COMPOSE_FILE=docker-compose.yml:deploy/prod/compose.prod.yml`.

The sample users `alice`, `bob` and `carol` still exist, with the random `DEMO_PASSWORD` from `.env`. Remove them in the Keycloak admin console (`https://DOMAIN/auth/admin`, user `admin`, password `KEYCLOAK_ADMIN_PASSWORD`) once you have real accounts. The provisioning step skips objects that already exist, so later realm changes belong in the admin console, not in the template.

[deploy.md](deploy.md) covers the cloud side: Terraform for AWS and Oracle Cloud, and the workflows that deploy, back up and move the site between them.

## Who can open what

Access comes from Keycloak groups. Put people in their department group (`legal`, `hr`, `engineering`, `finance`, or whatever you set in `DEPARTMENTS`) and, for sensitive files, in `clearance-confidential` or `clearance-restricted`. Everyone with the `opentdf-standard` realm role can open internal and public files. Groups reach OpenTDF through the `groups` claim of the access token, so a change applies from the person's next sign-in.

To add a department, create the Keycloak group, add it to `DEPARTMENTS` in `.env` and run `docker compose up -d tdf-share-setup backend`. Setup only adds what is missing and never touches a subject mapping that already exists, so you can adjust mappings with `otdfctl` without it undoing your changes.

## Backups

Three volumes hold state:

- `opentdf-keys`: the key access server's private keys. **Every TDF file is encrypted to these keys. If you lose them, every stored file becomes unreadable, permanently.** Back this volume up first, keep the copy encrypted, and keep it somewhere other than the server.
- `opentdf-db`: attributes, subject mappings and other policy data, plus the `tdf_share` database with the file catalog (names, owners, policies) and the audit log. File names may be sensitive on their own.
- `tdf-share-files`: the encrypted files. They are useless without the keys, so this backup can live in cheaper, less trusted storage.

Installs from before the audit log kept the catalog as JSON files in `tdf-share-files/catalog/`. The backend copies them into Postgres on its first start and renames the folder to `catalog.imported`, so an old backup still restores.

`deploy/scripts/backup.sh` writes all three to stdout as one tar (a full `pg_dumpall`, both volumes and a manifest), while the stack keeps running. `restore.sh` reads one from stdin, replaces the data and starts the stack:

```bash
deploy/scripts/backup.sh > tdf-share-$(date +%F).tar
age -r age1... -o tdf-share-$(date +%F).tar.age tdf-share-$(date +%F).tar   # encrypt before it leaves the host

# on the same host or a new one, with the same .env
deploy/scripts/restore.sh < tdf-share-2026-12-09.tar
```

`restore.sh` refuses to run on a host that already has KAS keys, since that would replace them. Set `FORCE=1` when that is what you want, for example to roll back. The same `.env` matters as much as the backup: the client secrets in it are the ones stored in Keycloak's database.

Both scripts work with the plain compose file too: set `COMPOSE_FILE=docker-compose.yml`.

## Choosing a classifier

| `LLM_PROVIDER` | Where documents go | Notes |
| --- | --- | --- |
| empty or `none` | nowhere | Rules only. Fast and private. |
| `ollama` | your own server | Default model `llama3.2:3b`. Start with `--profile llm`. |
| `openai` | the API you configure | Works with OpenAI, Azure OpenAI, vLLM, LM Studio, LiteLLM, OpenRouter. Set `LLM_BASE_URL`, `LLM_MODEL`, `LLM_API_KEY`. |
| `anthropic` | Anthropic's API | Set `LLM_API_KEY`. `LLM_MODEL` defaults to `claude-opus-5-5`. |

Only the first 12,000 characters of a document are sent to the model. When you use a hosted provider, those characters leave your server, so pick the provider with the sensitivity of your documents in mind. The rules always run locally first, and the model can only raise the level they found.

## Upgrading

Pin `TDF_SHARE_VERSION`, `OPENTDF_VERSION` and `KEYCLOAK_VERSION` in `.env`, back up, then run `deploy/scripts/up.sh` (or `docker compose pull && docker compose up -d` for the plain stack).

## Troubleshooting

- **Sign-in loops back to the start page:** the browser and the backend disagree on the issuer. `PUBLIC_AUTH_URL` must be exactly the URL the browser uses to reach Keycloak. With the production override both sides come from `DOMAIN`, so this usually means the name does not point at the server yet, or Caddy has no certificate (`docker compose logs caddy`).
- **Keycloak exits with code 134 on Apple Silicon M4:** set `JAVA_OPTS_APPEND=-XX:UseSVE=0` in `.env`.
- **The backend logs "identity provider not ready":** normal during the first minute; it retries for three minutes while Keycloak starts.
