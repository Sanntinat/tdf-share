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
| `opentdf-db` | Postgres for the platform | internal |
| `opentdf-keys` | Generates the KAS keys on first start, then exits | none |
| `opentdf-provision` | Creates the Keycloak realm, clients, groups and users, then exits | none |
| `tdf-share-setup` | Creates the OpenTDF attributes and subject mappings, then exits | none |
| `ollama`, `ollama-pull` | Optional local model, with `--profile llm` | internal |

## Before exposing it

1. **Change every default secret.** In `.env`, set `KEYCLOAK_ADMIN_PASSWORD` and `OPENTDF_DB_PASSWORD`. In `deploy/opentdf/keycloak_data.yaml`, change the client secrets (`secret`) and remove or change the sample users `alice`, `bob` and `carol`. If you change the secret of the `tdf-share-setup` client, set `TDF_SHARE_SETUP_SECRET` in `.env` to match.
2. **Put it behind TLS.** Run a reverse proxy such as Caddy or Traefik in front of ports 3000, 8888 and 8080, and stop publishing those ports on the public interface. Keycloak must know its public URL: set `PUBLIC_AUTH_URL=https://auth.example.com/auth`.
3. **Update the URLs that point to localhost.** In `deploy/opentdf/keycloak_data.yaml`, replace `http://localhost:3000` in the web client's redirect URIs and web origins with your domain, and `serverBaseUrl` with the public URL of the platform. In `deploy/opentdf/opentdf.yaml`, update `registered_kas_uri`, `server.auth.audience`, `server.auth.issuer` and the CORS origins the same way, and set `PUBLIC_PLATFORM_URL` in `.env` to the same value as `registered_kas_uri`: it is written into every file.
4. **Make later realm changes in Keycloak itself.** The provisioning step skips objects that already exist, so edits to `keycloak_data.yaml` after the first start don't apply. Use the Keycloak admin console at `/auth/admin` instead.

## Who can open what

Access comes from Keycloak groups. Put people in their department group (`legal`, `hr`, `engineering`, `finance`, or whatever you set in `DEPARTMENTS`) and, for sensitive files, in `clearance-confidential` or `clearance-restricted`. Everyone with the `opentdf-standard` realm role can open internal and public files. Groups reach OpenTDF through the `groups` claim of the access token, so a change applies from the person's next sign-in.

To add a department, create the Keycloak group, add it to `DEPARTMENTS` in `.env` and run `docker compose up -d tdf-share-setup backend`. Setup only adds what is missing and never touches a subject mapping that already exists, so you can adjust mappings with `otdfctl` without it undoing your changes.

## Backups

Three volumes hold state:

- `opentdf-keys`: the key access server's private keys. **Every TDF file is encrypted to these keys. If you lose them, every stored file becomes unreadable, permanently.** Back this volume up first, keep the copy encrypted, and keep it somewhere other than the server.
- `opentdf-db`: attributes, subject mappings and other policy data.
- `tdf-share-files`: the encrypted files and, in `catalog/`, their names, owners and policies. The files are useless without the keys, so this backup can live in cheaper, less trusted storage. The catalog holds file names, which may be sensitive on their own.

A simple backup while the stack is running:

```bash
docker compose exec -T opentdf-db pg_dump -U postgres -Fc opentdf > opentdf.dump
docker run --rm -v tdf-share_opentdf-keys:/keys -v "$PWD":/out alpine \
  tar czf /out/opentdf-keys.tgz -C /keys .
docker run --rm -v tdf-share_tdf-share-files:/files -v "$PWD":/out alpine \
  tar czf /out/tdf-share-files.tgz -C /files .
```

A single backup and restore script that also moves the data between hosts is planned in the roadmap.

## Choosing a classifier

| `LLM_PROVIDER` | Where documents go | Notes |
| --- | --- | --- |
| empty or `none` | nowhere | Rules only. Fast and private. |
| `ollama` | your own server | Default model `llama3.2:3b`. Start with `--profile llm`. |
| `openai` | the API you configure | Works with OpenAI, Azure OpenAI, vLLM, LM Studio, LiteLLM, OpenRouter. Set `LLM_BASE_URL`, `LLM_MODEL`, `LLM_API_KEY`. |
| `anthropic` | Anthropic's API | Set `LLM_API_KEY`. `LLM_MODEL` defaults to `claude-opus-5-5`. |

Only the first 12,000 characters of a document are sent to the model. When you use a hosted provider, those characters leave your server, so pick the provider with the sensitivity of your documents in mind. The rules always run locally first, and the model can only raise the level they found.

## Upgrading

Pin `TDF_SHARE_VERSION`, `OPENTDF_VERSION` and `KEYCLOAK_VERSION` in `.env`, back up, then:

```bash
docker compose pull
docker compose up -d
```

## Troubleshooting

- **Sign-in loops back to the start page:** the browser and the backend disagree on the issuer. `PUBLIC_AUTH_URL` must be exactly the URL the browser uses to reach Keycloak.
- **Keycloak exits with code 134 on Apple Silicon M4:** set `JAVA_OPTS_APPEND=-XX:UseSVE=0` in `.env`.
- **The backend logs "identity provider not ready":** normal during the first minute; it retries for three minutes while Keycloak starts.
