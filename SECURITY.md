# Security policy

## Reporting a vulnerability

Please do not report security problems in public issues, discussions or pull requests.

Report them privately through GitHub: open the repository's **Security** tab and choose
**[Report a vulnerability](https://github.com/op-3/Riwaq/security/advisories/new)**. Only the maintainers see the
report, and the fix can be prepared privately with you.

Please include:

- what you found and where (component, file or endpoint),
- how to reproduce it, with the commit you tested,
- what an attacker could gain, and under which conditions.

We will acknowledge the report, keep you informed, and credit you in the advisory unless you prefer otherwise.

## Supported versions

Security fixes go into the latest release, currently 0.2.0, and into the `main` branch. Older releases are not
patched: update to the latest one.

## Scope

In scope: the code in this repository (Admin, the sign-in theme and configuration, Portal, Drive, Meet, Riwaq Agent and
the installer) and the container images built from it.

Out of scope: vulnerabilities in third-party software Riwaq runs (Keycloak, PostgreSQL, Valkey, RustFS, Caddy,
ClamAV, Prometheus, LiveKit, coturn, whisper.cpp, llama.cpp), which should be reported to those projects, unless Riwaq configures them insecurely.

## What Riwaq promises, and what it does not

- Riwaq is one organization on one server. Whoever controls the server and its backups controls the data; Riwaq
  does not protect against the administrator of the machine it runs on.
- Sign-in is Keycloak, with the authorization code flow and PKCE. Riwaq does not implement its own authentication,
  and keeps no token in the browser.
- Every API endpoint checks permissions on the server. Only Riwaq Agent can reach Docker, and it has no network.
- Releases are signed (Ed25519), and images are pulled by digest. The installer and the Agent refuse anything they
  cannot verify.
- TLS certificate checks are never switched off, by any setting.
- The audit log cannot be edited through Riwaq, and the application's database account cannot change its records.
- Passwords, tokens, keys and file contents are never written to logs.
- In Riwaq Meet, sound and picture are encrypted on the network. The media server, the recorder and the caption service
  handle them in the clear on the organization's own server, except in a meeting with end-to-end encryption: there the
  server carries only what it can't read. That protects against somebody who reads the server, not against one who
  changes the pages it serves, and people should compare the meeting's security code.
- People who are in a direct or device-hosted meeting can learn each other's network addresses. An administrator can
  allow only the media server.
- Nobody can watch a meeting unseen: a supervisor needs a role of its own, people in the meeting are told, and it is
  recorded in the audit log.
- Riwaq has not been audited by an independent party.
