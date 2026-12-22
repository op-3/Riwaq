# Contributing to Riwaq

Thank you for your interest in Riwaq. This guide explains how the repository is organized, how to run it locally,
and what a change needs before it can be merged.

By contributing, you agree that your contribution is licensed under the GNU Affero General Public License,
version 3, like the rest of Riwaq's code. Please follow the [Code of Conduct](CODE_OF_CONDUCT.md). Security problems
are reported privately, as described in [SECURITY.md](SECURITY.md).

## Repository

```
apps/admin/backend       Riwaq Admin: Go (Chi, pgx, sqlc, Goose); migrations/, queries/, internal/<area>/
apps/admin/frontend      Admin's pages: React Router (framework mode, SPA build), TypeScript, Tailwind CSS 4
apps/portal/             Riwaq Portal: backend and frontend
apps/drive/              Riwaq Drive: backend (and cmd/preview, the document converter) and frontend
apps/meet/               Riwaq Meet: backend (and cmd/captions, the live caption service) and frontend
services/agent           Riwaq Agent: installation, updates, backups (Go); release/ reads and checks manifests
packages/go-common       Go shared by the products: sign-in sessions, the directory reader, HTTP helpers,
                         metrics and tracing, trust stores
packages/ui              Interface components    packages/i18n           translation and formatting
packages/design-tokens   Colours, type, spacing  packages/assets         icons, fonts, brand files
packages/api-client      The browser's API client
infrastructure/          compose/, caddy/, docker/ (one Dockerfile per image), installer/, media-node/ (another
                         media server for Meet), keycloak/ (theme and
                         common passwords), postgres/, prometheus/
api/                     OpenAPI 3.1 files of Admin, Portal, Drive and Meet
release/                 What maintainers write about a release, and the pinned images only some servers run
scripts/                 The development environment and the tests that need Docker
tests/                   Browser tests (e2e/), media benchmarks (media/), the installation, routing and update tests
```

`go.work` ties the six Go modules together; npm workspaces tie the TypeScript packages together.

## Running Riwaq locally

You need Go 1.27, Node.js 24 or newer, Docker with Compose, `sqlc`, `make`, `openssl` and a POSIX shell (Git Bash
on Windows).

```sh
npm install
make dev        # PostgreSQL, Valkey, Keycloak, RustFS and Prometheus in Docker, then the Admin, Portal,
                # Drive and Meet backends. Secrets are generated into .dev/ (never committed)
make dev-web    # in a second terminal: the four frontends
```

Then open <http://localhost:5181/admin/> (Admin), <http://localhost:5182/> (Portal),
<http://localhost:5183/drive/> (Drive) and <http://localhost:5184/meet/> (Meet). The first start has no organization; create it once from a JSON file kept
outside the repository:

```sh
scripts/dev.sh setup < setup.json
```

`setup.json` holds `organizationEn`, `organizationAr`, `domain`, `lang` (`en` or `ar`), `timeZone`, and the first
administrator's `firstName`, `lastName`, `email` and `password`. Delete it afterwards.

Everything the development environment creates in Docker is named `riwaq-dev-…`; `make dev-stop` stops it and keeps
its data. The development environment has no Riwaq Agent: pages that need it say so. `make help` lists every command.

## Checks

| Check | Command | Needs |
|---|---|---|
| Lint (ESLint, staticcheck) | `make lint` | |
| Types | `make typecheck` | |
| TypeScript unit tests | `make test-web` | |
| Go tests | `make test-go` | Docker: they start real PostgreSQL, Valkey, Keycloak, OpenLDAP, Samba AD and RustFS. About half an hour |
| Browser tests | `make test-e2e` | `make dev` and `make dev-web` running |
| Address layouts | `make test-routing` | Docker |
| Riwaq Agent against real Docker | `make test-agent` | Docker |
| A fresh installation on a disposable server | `make test-install` | Docker, ports 80 and 443 on 127.0.0.1 |
| Updates, backup and restore on a disposable server | `make test-upkeep` | Docker, ports 80 and 443 on 127.0.0.1 |

Run the server tests one at a time, and not while the browser tests run. CI runs lint, types, unit tests, Go tests,
secret scanning, image builds with a vulnerability scan, and an API compatibility check on pull requests.

## How the code is written

- **A change is a whole slice**: migration, query, service, API, interface, authorization and tests, as it needs.
- **Every endpoint authorizes on the server.** A hidden button is not a permission. Every administrative change is
  written to the audit log in the same transaction.
- **Each product owns its database.** No product reads or writes another's; products learn about people and access
  from Admin's directory feed, through `packages/go-common/directory`.
- **Database**: Goose migrations in `apps/<product>/backend/migrations`, applied by `<product> migrate` as the database
  owner; the running service uses a role that cannot change the schema. Queries live in `queries/`; run
  `make generate` after changing them (sqlc writes `internal/db`, which is never edited by hand). A released
  migration is never changed; add a new one.
- **API**: everything under `/api/v1` answers JSON, and errors are RFC 9457 problems with a stable `code`. Changing
  requests need the page's own `Origin` and the `X-Riwaq-Request` header. Sessions are HttpOnly cookies; tokens
  never reach the browser. Update the file in `api/` with any API change: `TestOpenAPI` in each product holds it to
  the router.
- **Interface**: components come from `packages/ui`. Tailwind spacing is 1px based (`p-16` is 16 pixels);
  breakpoints are `md` (768px) and `lg` (1100px). No emoji, and no invented data, numbers or success messages: if
  Riwaq does not measure something, the interface says so.
- **Two languages, one implementation**: texts live in each app's `app/messages.ts`, English and Arabic side by side.
  Use logical CSS properties (`ms-`, `pe-`, `start-`), `<bdi>` around mixed text, and Western digits in Arabic.
  The brand is always written رِواق.
- **Never log** passwords, tokens, keys or file contents.
- **Tests are not weakened to pass.** A test that needs PostgreSQL, Keycloak or a directory server starts a real one.
- Go code is formatted with `gofmt`.

## Pull requests

1. Open an issue first for anything larger than a small fix, so the approach can be agreed.
2. Keep a pull request to one change, with tests, and describe how you tested it.
3. Fill in the pull request checklist.

## Releases

A maintainer pushes a tag `vX.Y.Z`. The release workflow then runs the tests and builds the images for amd64 and
arm64. It pushes them to GHCR by digest, builds and signs a manifest per architecture, and makes the installer
bundles, offline packages, SBOMs and checksums. Finally it prepares a draft GitHub release for a maintainer to publish.

The signing key lives only in the protected `release` environment. The public keys are built into the installer, the
Agent and Admin, which refuse anything they cannot verify.
