# Channel Monitor V2 Playwright acceptance

This suite verifies the Channel Monitor V2 cards against the **real Go backend,
PostgreSQL and Redis**. Only the edge-case block uses Playwright network
interception, and it is clearly separated from the real-backend block.

## Prerequisites

- PostgreSQL, Redis, the Go backend and the Vite dev server are running.
- Google Chrome is installed (the project uses `channel: 'chrome'`).
- The monitor is enabled in V2 mode (`channel_monitor_enabled=true`,
  `channel_monitor_mode=v2`).
- The dev database contains at least one user, one API key and one account
  (the fixture reuses the first row of each; it never assumes a fixed id).

## Configuration

```bash
cp frontend/e2e/.env.example frontend/e2e/.env.e2e
# fill in the values; never commit .env.e2e
```

Required variables:

| Variable | Purpose |
| --- | --- |
| `E2E_BASE_URL` | Frontend origin, e.g. `http://127.0.0.1:5200` |
| `E2E_USER_EMAIL` / `E2E_USER_PASSWORD` | Ordinary viewer used for privacy assertions |
| `E2E_ADMIN_EMAIL` / `E2E_ADMIN_PASSWORD` | Admin used for request-count and filter assertions |
| `E2E_DB_DSN` | **Disposable dev database** DSN used only by the seed helper |
| `E2E_ALLOW_DB_SEED=1` | Explicit safety gate; the helper refuses to run without it |

The setup fails with a clear error if a variable is missing, the frontend/API
is unreachable, or the seeded groups are not visible through the monitor API.
It never silently skips the acceptance suite.

## Commands

From `frontend/`:

```bash
pnpm test:e2e          # headless acceptance
pnpm test:e2e:headed   # headed run for visual debugging
pnpm test:e2e:report   # open the HTML report
pnpm typecheck:e2e     # type-check the Playwright files
```

If the local pnpm version refuses to run scripts because `node_modules` was
created by another pnpm version, use the direct binary:

```bash
./node_modules/.bin/playwright test
```

## Test data lifecycle

- `e2e/global-setup.ts` calls `backend/cmd/monitor-e2e-seed seed`. The helper
  creates two public groups named `e2e-monitor-<run>-openai` and
  `e2e-monitor-<run>-gemini`, inserts usage/error rows at timestamps relative to
  `time.Now()`, and recomputes the last 30 days through the real repository.
- `e2e/global-teardown.ts` calls `monitor-e2e-seed cleanup --prefix <run-prefix>`.
  Cleanup deletes only groups whose name starts with `e2e-monitor-`, their
  usage/error rows and their monitor rows. It never clears the dev database.
- The setup also removes stale `e2e-monitor-` groups older than 30 minutes, so
  interrupted runs cannot accumulate data.
- Tests use the runtime group ids and bucket timestamps written to
  `e2e/.tmp/run.json`; they do not depend on fixed ids or fixed dates.

## Coverage

- Fixed bars: 90m=90, 24h=96, 7d=84, 30d=90; full-width strips; time axis;
  API range header; no page overflow.
- States: healthy, degraded, critical, no traffic, insufficient samples,
  pending aggregation, unavailable/partial history.
- Interaction: 2px gold hover ring, no layout shift, bounded non-modal tooltip,
  mouseleave/rapid-hover cleanup, no dialog/overlay.
- Permissions: admin sees real request counts and sample size; the user sees
  redacted counts but still sees traffic and insufficient-sample states.
- Responsive: 1920×1080, 1440×900, 1280×720, 768×1024, 390×844, 360×800 in
  light and dark themes; mobile touch opens and closes the tooltip.
- Edge cases (network interception only): empty data, API failure + reload,
  API timeout, partial backfill coverage.

## Artifacts

Screenshots are written to `frontend/test-results/screenshots/`; the HTML
report is in `frontend/playwright-report/`. Both directories, `e2e/.tmp/` and
`e2e/.env.e2e` are gitignored.
