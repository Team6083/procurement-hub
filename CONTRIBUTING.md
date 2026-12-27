# Contributing

Thanks for helping with procurement-hub. This guide covers the development setup, the checks CI runs, and the rules for changing the API.

## Development setup

You need:

- **Go**: the version in [`server/go.mod`](server/go.mod). It is the only place the Go version is written; CI and the Dockerfile read it from there.
- **Node.js**: the version range in [`web/package.json`](web/package.json) `engines` (currently Node 26). There is no `.nvmrc`; use your version manager's support for `engines`, or install it directly.
- **Docker**: the server's integration tests start MongoDB in a container.
- For running the app: a MongoDB replica set and an OIDC provider. [`examples/docker-compose.yml`](examples/docker-compose.yml) gives you MongoDB; [`docs/keycloak.md`](docs/keycloak.md) describes the provider setup.

The [README](README.md#development) shows how to start the backend and the SPA. [`docs/configuration.md`](docs/configuration.md) lists every environment variable.

## Checks

CI ([`.github/workflows/ci.yml`](.github/workflows/ci.yml)) runs the following on every pull request and push to `main`. [`docker-publish.yml`](.github/workflows/docker-publish.yml) builds the container image the same way for both: a pull request only builds it, `main` and release tags also publish it. Run them locally before opening a pull request.

Vulnerability checks are split in two. A pull request fails only on vulnerabilities it introduces (`actions/dependency-review-action`, high severity and above). `govulncheck` and `npm audit --audit-level=high` scan the whole dependency tree on pushes to `main` and weekly ([`vulnerabilities.yml`](.github/workflows/vulnerabilities.yml)), so a newly published advisory does not block unrelated pull requests. Run them locally when you change dependencies.

### Server (`server/`)

```sh
gofmt -l .                      # must print nothing
go vet ./...
golangci-lint run ./...         # v2.15.0, configured in server/.golangci.yml (staticcheck enabled)
HTTP_COVERAGE_STRICT=1 go test -race ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...   # main and weekly CI only
```

Use the golangci-lint version pinned in `ci.yml` (`GOLANGCI_LINT_VERSION`), for example from the [official release binaries](https://github.com/golangci/golangci-lint/releases) or with `go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0 run ./...`.

**Tests need Docker.** Integration and HTTP tests start a `mongo:8` single-node replica set per package with testcontainers-go and fail with a clear message when Docker is unavailable. `TEST_MONGODB_URI` points them at an existing replica set instead (they create and drop `ph_*` databases there), and `SKIP_INTEGRATION=1` skips them; do not rely on skipping for a pull request.

### Web (`web/`)

```sh
npm ci                 # also generates the API client (postinstall: npm run gen:api)
npm run typecheck
npm run lint
npm test
npm run build
npm audit --audit-level=high      # main and weekly CI only
```

**`package-lock.json` is the source of truth for versions.** `package.json` uses caret ranges (`^`), so always install with `npm ci`, never `npm install`, and commit the lockfile with any dependency change. Two exceptions stay pinned: `@team6083/ui` is an exact version (see "Web UI package" below), and `typescript` is `~6.0.x` (see `.github/dependabot.yml`).

End-to-end tests (Playwright against Keycloak, MongoDB, the server image and the production build; needs Docker):

```sh
npx playwright install chromium   # once
npm run e2e:ci                    # start the environment, run the tests, tear it down
```

`npm run e2e` runs the tests against an environment already started with `npm run e2e:up` (stop it with `npm run e2e:down`). [`web/README.md`](web/README.md#end-to-end-tests) describes the environment and the test users. CI runs the suite ([`e2e.yml`](.github/workflows/e2e.yml)) on `main`, and on a pull request only when it has the `e2e` label (it is slow, so other pull requests skip it; add the label to run it, for example on a Dependabot update of Playwright or a runtime dependency) and uploads the HTML report, traces and service logs when it fails. Add a flow to `web/e2e/` when a change affects sign-in, permissions or a multi-user workflow; keep tests independent of run order across files, use unique names per run, and wait with Playwright assertions instead of sleeps.

**Keep the e2e tests in step with the UI.** Selectors use visible labels, button names and status text, so renaming a label, changing a button or reworking a filter breaks them; update `web/e2e` in the same pull request. The tests inside one file run serially and build on each other, so one failure makes the rest report "did not run": fix the first failure and rerun to see the next. Selector conventions: the page title is the `h1` (`TitleBar` level 1); match text with `exact: true`, because an `EmptyState` title is also a heading (for example "No batches found." matches `name: 'Batches'`); the update banner has the test id `app-outdated-banner`; the account menu button is named after the user.

`npm run build:cloudflare` additionally needs `APP_CONFIG` (see [`web/README.md`](web/README.md)). Lint is ESLint with typescript-eslint and the full `eslint-plugin-react-hooks` recommended set; `react-hooks/exhaustive-deps` is an error.

A production build (`NODE_ENV=production` or `CI=true`) fails when no commit SHA can be found; it uses the first of `APP_COMMIT`, `CF_PAGES_COMMIT_SHA`, `WORKERS_CI_COMMIT_SHA` and `git rev-parse HEAD`.

### Image

CI also builds the image from [`server/Dockerfile`](server/Dockerfile) without pushing it, and checks that the Dockerfile's `GO_VERSION` default matches `server/go.mod`. When you bump Go in `go.mod`, update that default too.

## API contract rules

[`api/openapi.yaml`](api/openapi.yaml) is the single source of truth for the HTTP API. Handlers in `server/internal/httpapi` are written by hand and tests keep them in line with it:

1. **Change the contract first.** Every new or changed endpoint, parameter, request or response field, status code and error code goes into `openapi.yaml` in the same pull request.
2. **Route coverage.** A test fails if a registered route is missing from `openapi.yaml` or an operation in `openapi.yaml` has no route.
3. **HTTP-level tests.** Add tests in `server/internal/app/http_*_test.go`. They go through the real router and middleware with JWTs signed by the test JWKS, and validate every request and response against `openapi.yaml` with kin-openapi. With `HTTP_COVERAGE_STRICT=1` an operation that no HTTP test exercises fails the run. Service-level tests alone do not cover an endpoint. A test that deliberately sends an invalid request sets `skipRequestValidation`.
4. **Regenerate the frontend client.** Run `npm run gen:api` in `web/` and update the web code to the new client. The generated files (`web/src/api/schema.d.ts`, `web/src/api/generated/`) are not committed; `npm ci`, `npm run dev` and `npm run build` generate them.
5. **OpenAPI 3.1 nullability.** Write nullable fields as `type: [string, "null"]` or with `oneOf: [..., {type: "null"}]`; an empty schema `{}` is not treated as nullable.
6. **Error codes** are lowercase `snake_case` and listed in the `ErrorCode` enum; add frontend translations for new codes in both `en` and `zh-TW` (field codes are under `fieldCodes` in `errors.json`).

## Web UI package

The web app's frame, theme and standard pages come from the package `@team6083/ui` on npm. Its design rules are in the package README (`node_modules/@team6083/ui/README.md`):

- One `TitleBar` level 1 per page, with the status as its badge; sections use `TitleBar` level 2 with the count as a badge and actions on the right; inside cards and dialogs use level 3 or 4.
- An empty list is an `EmptyState`, never a line of grey text; the first load shows skeletons, not a spinner.
- Grey by default; `brand` only for emphasis. Use semantic tokens (`fg.muted`, `brand.solid`), never hard-coded colours.
- One solid button per card or dialog.

Do not edit shared components inside this repository or in `node_modules`, and do not point the dependency at a local tarball (CI cannot install it). Change the package in its own repository, publish a prerelease, and update the exact version here. Needs specific to this app go in `web/src`.

## Design rules

These rules hold across the code; follow them in new code.

### Writes and concurrency

- Every state change runs in one MongoDB transaction together with its audit event and every computed value it affects (money totals, statuses derived from it).
- **A write bumps the `version` of every document it reads as a precondition**, in the same transaction and with a version condition, even when that document's content does not change. Two concurrent writes that affect each other then always conflict. For example: review decisions bump the batch (so they exclude confirming the review); matches, problem resolutions and line closing bump the order line (so the quantity rules cannot be bypassed concurrently); adding or removing an item's order line and marking an item unpurchasable bump the item and its batch; placing, unplacing, cancelling and uncancelling an order bump every linked item, their batches and every line.
- **Any write that changes a vendor order, its lines or its cost entries (including recomputed values, matches, problem resolutions and background recomputes) bumps the vendor order's `version`**, so its `ETag` always reflects its content.
- Conflicts inside the server (two people matching against the same line at once) are retried by the server, which re-checks the preconditions; only a stale `If-Match` from the client returns `412 version_conflict`.
- **`auditEvents` is append-only**: no code path may update or delete it. An undo is a new event with `.undone` appended to the action and the reason as its comment. Record all events of one operation in one `audit.Log.Record` call: they then share an `operationId`, and timelines show them as one entry.

### Undo

- Undoing returns to the state before the action and deletes nothing: records are marked `voided`. The exceptions (undoing a review confirmation removes draft order lines; deleting an item that was never submitted; deleting a proposal draft with its items) write the removed content to the audit log.
- Undo from the last dependent action backwards. When later actions block an undo, return `409 blocked_by_dependency` with `details.blockers`, one entry per object type: `{objectType, count, sample: [{id, label, parentId?}]}`, where `sample` holds the first five blocking objects and `parentId` is the vendor order a line-level blocker lives on (clients link to it).
- Every undo requires a `reason` in the request body. Automatic changes caused by an undo (a batch moving back from `completed`, a line reopening) are audited with the actor `system:derive`.

### HTTP API conventions

In addition to the [API contract rules](#api-contract-rules):

- Base path `/api/v1`; JSON fields and query parameters are camelCase; enum values are lowercase `snake_case`; dates are RFC 3339 UTC; decimal values are strings.
- **People.** Wherever a response names a person, it carries `displayName` and, when known, `profile`: the name claims of their newest token under their OIDC names (`given_name`, `name_preference`; the only snake_case fields). Use `personRef` for new fields. The server never applies the display rule (preference, name order); clients do. `displayName` is for logs, CSV and other text no client renders.
- **`PUT` replaces** every editable field (missing fields are cleared); **`PATCH`** is only for real partial updates. An endpoint implemented as a full replacement is a `PUT`.
- **Paging.** Lists that keep growing (batches, audit timelines, vendor orders) use cursor paging (`?cursor=&limit=`, response `{items, nextCursor}`, opaque cursor, `limit` default 50 and clamped to the endpoint's maximum, below 1 or non-numeric is `400 invalid_request`). Lists that are bounded by nature (teams, members, subgroups, role mappings, items of a batch) are not paged: they return `{items}` and the contract declares no `limit`, `cursor` or `nextCursor`.
- **`If-Match`.** Changing an existing resource requires `If-Match` with the resource's version as one quoted strong ETag (`"3"`). Missing or `*`: `428 if_match_required`. Unquoted (`3`), malformed or a list of several ETags: `400 invalid_request` with a `details.fields` entry whose `field` is `If-Match`. Stale, or a weak ETag (`W/"3"`, which never matches under strong comparison): `412 version_conflict`. Action endpoints (`place`, `void`, `resolve`, `close`, every `undo`) require it too. Order lines and cost entries use the **vendor order's** version; delivery lines and matches use the **delivery's** version; problems and items use their own. Creating a new top-level resource needs none.
- **Create-or-replace `PUT`** (a resource addressed by a natural key, such as `PUT /reference-rates/{currency}`) states the intent in a header. `If-None-Match: *` creates (`201`, with the `ETag`; `412 version_conflict` when the resource already exists); `If-Match` replaces (`200`; `412` when stale). Neither header: `428 if_match_required`. Any other `If-None-Match` value, or both headers together: `400 invalid_request` with a `details.fields` entry for `If-None-Match`. List `If-None-Match` in the CORS allowed request headers.
- **Batch writes** (one request that changes many resources, such as `POST /batches/{id}/reviews`) take no `If-Match`; each element carries the `version` of the resource it changes, required in the schema. An element without it fails the whole request with `428 if_match_required`. The versions are checked in the same transaction as the writes, before any write: when any is stale nothing is written and the answer is `412 version_conflict` with `details.items`, one `{itemId, stale}` entry per element in request order, so the client can show which ones changed.
- `404 not_found` also covers resources the caller is not allowed to see.
- Errors are `{"error": {"code", "message", "details"}}`; extra data goes in `details`; a 500 reveals nothing internal.
- **Status codes for conflicts.** `412 version_conflict` is only a stale or weak `If-Match` or `If-None-Match` failure, never an internal conflict; an endpoint without a conditional header (such as `POST /deliveries`) answers a concurrent change the server could not retry with `409 version_conflict`. `409` is for business conflicts: `invalid_transition`, `blocked_by_dependency` and `subgroup_name_conflict`.
- **Field errors.** `400 invalid_request` lists problems in `details.fields`, an array of `{field, code, message}`. `field` is a JSON path (`items[2].name`; a header or query parameter uses its own name, such as `If-Match` or `limit`), `message` is an English fallback and clients translate by `code`. Codes: `required`, `invalid`, `too_long`, `too_short`, `out_of_range`, `surrounding_whitespace`, `not_found`, `duplicate`, `unknown_field`; use `invalid` when none fits. An unknown body field is still `400 invalid_request`, with an `unknown_field` entry naming the key. Validation in `service` uses `Invalid(field, message)` (the code is derived from the message in `fieldCode`) or `InvalidCode` / `InvalidText` when the code is known; add new messages with wording `fieldCode` recognises, or pass the code explicitly.

### Money

- All calculations are pure functions in `server/internal/domain` with table-driven tests. The invariant "the order's `netBase` equals the sum of its lines' `totalBase`" is a test (`TestOrderCostInvariant`).
- A computed value is null only when the data **it** needs is missing, never the whole order at once; `totals.incomplete` names what is missing. A restricted viewer gets one generic reason (`not_visible`) for anything they cannot see.
- **The API returns only values with a meaning in the domain**, computed by the server: line amounts, order totals, each separately paid entry's base amount, each line's `costBase`, `sharedBase`, `separateBase`, `totalBase` and the provisional flags. It does not return intermediate allocations (an entry's share of one line). Clients never recompute the cost split; only the estimates on request and review screens are computed in the client from the public reference rates.

### Web UI

- New API calls use the generated client (`web/src/api/generated`, see [`web/README.md`](web/README.md#api-client)), not the untyped `api.get/post/...` helpers.
- Every text goes through an i18n key in both `en` and `zh-TW`; no hard-coded strings.
- User content is shown as plain text; never use `dangerouslySetInnerHTML`.
- The whole app uses one page width; do not change the width for one page or section.

## Gotchas

- **Amounts are strings without fixed decimals** (`"12.5"`, `"100"`). Never compare them as strings; only CSV export uses a fixed number of decimals.
- **"Edited since it was returned"** is `item.version > review.atVersion`. Do not compare timestamps: the review write itself is a few microseconds later than `review.at`, so the comparison is always true. A write that can hit a returned item without changing what was requested (matching its vendor, clearing its relation) passes its fields through `notAnEdit`, which moves `review.atVersion` along, so the item does not look edited.
- **`omitempty` has no effect on `bson.ObjectID`**: an unset id is written as `"000000000000000000000000"`.

## Repository rules

- Documentation in the repository (README, `docs/`) is written in English. Code, identifiers, API fields and error codes are English.
- Nothing organization-specific goes into the repository: no organization names, domains, OIDC provider addresses, account IDs, role-mapping rules, secrets or cluster manifests. Use `example.org` placeholders. The GitHub owner name appears only in the Go module path, the image name and repository links.
- No deployment manifests (Kubernetes or otherwise); deployments live in a separate repository.
- Write commit subjects in the imperative mood ("Add …", "Fix …").
- Workflows use GitHub's own `actions/*` by version tag and pin every other action to a full commit SHA with the version in a comment (`uses: owner/action@<sha> # vX.Y.Z`); Dependabot updates both.

## Releases

Maintainers release by publishing a GitHub Release in the web UI, not by pushing a tag:

1. Releases > Draft a new release > create the tag `vX.Y.Z` on `main` (strict semver, no leading zeros; the workflow rejects anything else). For a pre-release use `vX.Y.Z-rc.N` and tick "Set as a pre-release".
2. Press "Generate release notes", then add breaking changes and upgrade notes (for example "run `migrate` before `serve`") to the description. The project keeps no `CHANGELOG.md`.
3. Publish. The tag starts [`docker-publish.yml`](.github/workflows/docker-publish.yml), which publishes the image (`X.Y.Z`, `X.Y`, `latest`; a pre-release gets only `X.Y.Z-rc.N`) and, for a release that is not a pre-release, force-updates the `release` branch to the tagged commit so Git-integrated frontend hosting builds the released code. Do not create a branch named `release/...`: it cannot coexist with the `release` branch.

Image signing and SBOMs are enabled by setting the repository variable `ENABLE_SIGNING` to `true`.
