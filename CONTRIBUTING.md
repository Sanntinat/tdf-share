# Contributing to tdf-share

Thanks for taking the time. Bug reports, fixes, new classifier rules, docs and translations are all welcome.

## Before you start

- For anything bigger than a small fix, open an issue first so we can agree on the approach. It saves you from writing code that won't be merged.
- Issues labeled `good first issue` are a good place to start.
- Security problems go through [SECURITY.md](SECURITY.md), never through public issues.

## Setting up

You need Go 1.26+, Node.js 22+ and Docker with Compose v2.

```bash
cp .env.example .env
docker compose up -d opentdf-server tdf-share-setup   # Keycloak and OpenTDF
OIDC_ISSUER=http://localhost:8888/auth/realms/opentdf make -C backend run
cd frontend && npm install && npm run dev          # http://localhost:5173
```

Sign in as `alice` / `alice`, `bob` / `bob` or `carol` / `carol`. To run everything in containers instead, use `docker compose up -d --build`.

## Checks

Run these before opening a pull request. CI runs the same ones.

```bash
make -C backend test lint sec
cd frontend && npm run lint && npm run build
```

If you touched the API, run the Postman collection against the stack too (`docker compose up -d --build`, then `postman/run.sh`). A new endpoint or status code needs a request there; [postman/README.md](postman/README.md) explains how to add one.

New behavior needs tests. For the classifier, add cases to the table tests in `backend/internal/classify`, including at least one value that looks right but should not match.

## Common changes

**Adding a detection rule.** Add a `detector` to the list in `backend/internal/classify/rules.go` with its kind, category and level. If the data has a checksum, validate it, as the CUIT and card rules do, to keep false positives down. Add a readable label for the new kind in `frontend/src/components/Result.tsx`.

**Adding an LLM provider.** Implement the `Completer` interface in `backend/internal/classify/providers.go`, register it in `NewCompleter`, document it in `.env.example` and `docs/self-hosting.md`, and test the request it sends with `httptest`. Prefer the provider's official Go SDK when one exists.

## Style

- Go: `gofumpt` and `goimports` formatting, errors wrapped with `%w`, no new dependencies without a reason. Never log document contents or matched values.
- TypeScript: strict mode, no `any`. Components stay small and the styles live in `src/index.css`.
- Commits: short imperative subject in the style of [Conventional Commits](https://www.conventionalcommits.org) (`feat:`, `fix:`, `docs:`, `ci:`...). One logical change per commit.

## Pull requests

Keep them focused, describe what changed and how you tested it, and link the issue. Maintainers review as soon as they can. By contributing you agree that your work is licensed under the [Apache License 2.0](LICENSE), and that you follow the [Code of Conduct](CODE_OF_CONDUCT.md).
