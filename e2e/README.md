# Browser tests

Playwright tests that drive the web app of a running stack, as the sample users.

| File | What it covers |
|---|---|
| `tests/sharing.spec.ts` | One file from upload to deletion. alice signs in through Keycloak, picks a file, reviews the classifier's verdict (confidential, legal picked for her, lower levels disabled) and encrypts it. Her download matches the original byte for byte, and the `.tdf` is a zip with no plain text in it. bob doesn't see it, and the API refuses him the content even with the right id. carol only sees it after alice shares it with finance, and can open but not change or delete it. dana, the auditor, finds the upload, the downloads, bob's denied attempt and the policy change in the Activity page, filters to the denied ones and verifies the hash chain. Then alice deletes it and it's gone for carol. |
| `tests/headers.spec.ts` | The Content-Security-Policy is there, has no `unsafe-inline` or `unsafe-eval`, and the browser refuses an injected inline script. |

Every signed-in page is watched for console errors and uncaught exceptions, and a test fails on any of them. That includes requests or scripts the Content-Security-Policy blocks, so a change that breaks the policy shows up here before it reaches production.

## Running

```bash
docker compose up -d --build        # from the repository root
cd e2e
npm ci
npx playwright install chromium
npx playwright test
```

The tests share one file and run in order, one at a time. They create a file with a unique name and delete it at the end, so they can run more than once against the same stack.

| Variable | Default | |
|---|---|---|
| `BASE_URL` | `http://localhost:3000` | where the web app is |
| `DEMO_PASSWORD` | the user name | password of the sample users on a deployed site |
| `PW_CHROMIUM_PATH` | | use a Chromium already installed instead of Playwright's |

In CI they run in the `Browser (Playwright) and ZAP` job of the `API tests` workflow, against a stack built from the pull request. The HTML report, the JUnit file and the ZAP report are uploaded as an artifact.
