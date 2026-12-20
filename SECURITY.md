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

Riwaq has not been released yet. Until the first release, fixes go into the `main` branch only. After it, security
fixes go into the latest release.

## Scope

In scope: the code in this repository (Admin, the sign-in theme and configuration, Portal, Drive, Riwaq Agent and
the installer) and the container images built from it.

Out of scope: vulnerabilities in third-party software Riwaq runs (Keycloak, PostgreSQL, Valkey, RustFS, Caddy,
ClamAV, Prometheus), which should be reported to those projects, unless Riwaq configures them insecurely.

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
- Riwaq has not been audited by an independent party.
