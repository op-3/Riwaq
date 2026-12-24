# Third-party notices

Riwaq's own source code is licensed under the GNU Affero General Public License, version 3 (see [`LICENSE`](LICENSE)).
This file lists the material in this repository that Nahj Tech did not create, the software Riwaq's container
images and installation bundles contain or run, and the licence of each. Licence texts that must travel with the
material are kept beside it.

## The Riwaq name, logo and brand artwork

The Riwaq name (رِواق), the logo, the app icons, the folder drawings and the artwork in `packages/assets/brand/`, the
backgrounds in `apps/meet/frontend/app/backgrounds/`, and
the images in `.github/assets/`, belong to Nahj Tech. They are **not** licensed under the AGPL, and no licence to
use them is granted by this repository. The AGPL licence of the code does not grant the right to use the Riwaq name
or logo for a modified version. Ask Nahj Tech for permission.

## Assets included in this repository

| Material | Where | Source | Licence | Licence text |
|---|---|---|---|---|
| Readex Pro typeface (Arabic and Latin) | `packages/assets/fonts/` | The Readex Pro Project Authors | SIL Open Font License 1.1 | `packages/assets/LICENSES/ReadexPro-OFL-1.1.txt`, `packages/assets/fonts/OFL.txt` |
| Interface icons | `packages/assets/icons/`, `packages/assets/sprite.svg` | Lucide 0.460.0 | ISC; icons from Feather: MIT | `packages/assets/LICENSES/Lucide-ISC.txt`, `Feather-MIT.txt` |
| Illustrations for empty pages and messages | `packages/assets/illustrations/` | Adapted and recoloured from GitLab SVGs | MIT | `packages/assets/LICENSES/GitLab-SVGs-MIT.txt` |
| List of common passwords | `infrastructure/keycloak/password-blacklists/common.txt` | SecLists, from the UK NCSC "100k most used passwords" | MIT | `infrastructure/keycloak/password-blacklists/LICENSE-SecLists-MIT.txt` |

## Software Riwaq runs

Riwaq's images and installation bundles include, or start, the following programs unchanged. Each keeps its own
licence; their source is available from the projects named.

| Software | Used for | Licence |
|---|---|---|
| Keycloak 26.8.4 | Sign-in (Riwaq SSO) | Apache-2.0 |
| PostgreSQL 18 | Databases | PostgreSQL License |
| Valkey 9.2 | Sessions | BSD-3-Clause |
| RustFS 1.0.7 | Drive's object storage | Apache-2.0 |
| Caddy 2.11 | Web server and HTTPS | Apache-2.0 |
| Prometheus 3.17 | Metrics history | Apache-2.0 |
| ClamAV 1.5 (optional) | Malware scanning | GPL-2.0 |
| LibreOffice (writer, calc and impress parts) | Converting office documents for previews | MPL-2.0 |
| LiveKit Server 1.14.1 (optional) | Meet's media server | Apache-2.0 |
| LiveKit Egress 1.16.0 (optional) | Recording meetings; its image contains Google Chrome and GStreamer | Apache-2.0; Chrome and GStreamer under their own terms |
| coturn 4.19.2 (optional) | Meet's relay | BSD-3-Clause |
| whisper.cpp and its Silero voice detection model (optional) | Live captions | MIT |
| llama.cpp (optional) | Live captions | MIT |
| Docker Compose | Run by Riwaq Agent | Apache-2.0 |
| Debian and Alpine base images | Base of the images | Licences of their packages |

The speech models for live captions are not in any image or package of Riwaq. An administrator chooses and installs
them, and accepts their terms, in Admin:

| Model | Licence |
|---|---|
| Whisper small (OpenAI) | MIT |
| Audar ASR V1 Flash (AudarAI) | AudarAI Open License v1.0 |

## Libraries

Riwaq's direct dependencies, at the versions pinned in `go.mod`, `go.sum` and `package-lock.json`. Their own
dependencies are listed in those files; all of them are under permissive licences (MIT, Apache-2.0, BSD, ISC,
MPL-2.0 and similar).

**Go**

| Module | Licence |
|---|---|
| github.com/go-chi/chi/v5 | MIT |
| github.com/jackc/pgx/v5 | MIT |
| github.com/pressly/goose/v3 | MIT |
| github.com/aws/aws-sdk-go-v2 (core, credentials, service/s3), github.com/aws/smithy-go | Apache-2.0 |
| github.com/coreos/go-oidc/v3 | Apache-2.0 |
| github.com/go-jose/go-jose/v4 | Apache-2.0 |
| github.com/google/uuid | BSD-3-Clause |
| github.com/coder/websocket | ISC |
| github.com/valkey-io/valkey-go | Apache-2.0 |
| github.com/prometheus/client_golang | Apache-2.0 |
| go.opentelemetry.io/otel | Apache-2.0 |
| github.com/moby/moby/api | Apache-2.0 |
| golang.org/x/crypto, golang.org/x/oauth2 | BSD-3-Clause |
| github.com/testcontainers/testcontainers-go (tests only) | MIT |

**JavaScript**, in the pages people use

| Package | Licence |
|---|---|
| react, react-dom | MIT |
| react-router, @react-router/node | MIT |
| pdfjs-dist | Apache-2.0 |
| livekit-client | Apache-2.0 |
| @mediapipe/selfie_segmentation, with its model (Meet backgrounds; it runs in the browser) | Apache-2.0 |
| @hpke/core | MIT |

Used only to build and test: Vite, Tailwind CSS, TypeScript, Vitest, Testing Library, jsdom, ESLint and
typescript-eslint (MIT or Apache-2.0), and Playwright (Apache-2.0).
