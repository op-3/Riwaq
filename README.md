<p align="center">
  <img src=".github/assets/hero.png" alt="Riwaq: your workspace, your rules" width="100%">
</p>

<p align="center">
  <b>English</b> · <a href="README.ar.md">العربية</a>
</p>

<p align="center">
  <a href="LICENSE"><img alt="License: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-5747A6"></a>
  <img alt="Status: pre-release" src="https://img.shields.io/badge/status-pre--release-1E1E20">
  <a href="https://github.com/op-3/Riwaq/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/op-3/Riwaq/actions/workflows/ci.yml/badge.svg"></a>
</p>

# Riwaq — Your workspace. Your rules.

An Omani, open-source, self-hosted digital workspace built for organizations that want control over their digital
infrastructure and data.

Riwaq (رِواق) runs on one server that the organization owns, for one organization. Accounts, sign-in, apps and files
stay on that server, and every screen works in Arabic and English from the same implementation.

> [!IMPORTANT]
> **Riwaq is pre-release software.** No version has been released yet. It has not been independently audited and
> is not yet recommended for production use. The code is published so it can be read, built, tested and discussed.

<p align="center">
  <img src=".github/assets/admin.png" alt="Riwaq Admin: the overview of an organization" width="100%">
</p>

## What is in it

<p align="center">
  <img src=".github/assets/ecosystem.png" alt="Riwaq Admin, Riwaq SSO, Riwaq Portal and Riwaq Drive, on Riwaq Agent and the installer" width="100%">
</p>

| | |
|---|---|
| **Riwaq Admin** (لوحة الإدارة) | The organization's control panel: departments, people, groups and roles; sign-in policies, directories (LDAP and Active Directory) and identity providers; who may use each app; security alerts, an audit log that cannot be edited, monitoring and logs; updates and encrypted backups. |
| **Riwaq SSO** | One sign-in for every app, built on Keycloak with Riwaq's own sign-in pages in both languages: two-step verification, password policies, directories and connected apps. |
| **Riwaq Portal** | The page people start from. It shows each person the apps they may open, and nothing else. |
| **Riwaq Drive** | Files for the organization: folders, resumable uploads, versions, previews of documents, images and PDFs, sharing with people and groups, links, Shared Drives, quotas, the organization's sharing rules, and optional malware scanning. |

Underneath them, **Riwaq Agent** and **the installer** install Riwaq from signed releases, apply updates with an
automatic rollback, and take and restore backups. The Agent is the only part that can reach Docker.

## Screenshots

All screenshots show a real Riwaq installation, set up for a fictional organization.

<table>
  <tr>
    <td width="50%"><img src=".github/assets/drive.png" alt="Riwaq Drive: files and folders in a grid"><br><sub><b>Drive</b>: files and folders</sub></td>
    <td width="50%"><img src=".github/assets/drive-preview.png" alt="Riwaq Drive: a PDF preview"><br><sub><b>Drive</b>: previews in the browser</sub></td>
  </tr>
  <tr>
    <td><img src=".github/assets/drive-share.png" alt="Riwaq Drive: sharing a file with a group and a person"><br><sub><b>Drive</b>: sharing with people and groups</sub></td>
    <td><img src=".github/assets/people.png" alt="Riwaq Admin: people and their departments"><br><sub><b>Admin</b>: people, departments and roles</sub></td>
  </tr>
  <tr>
    <td><img src=".github/assets/monitoring.png" alt="Riwaq Admin: monitoring the server and services"><br><sub><b>Admin</b>: monitoring</sub></td>
    <td><img src=".github/assets/apps.png" alt="Riwaq Admin: application access"><br><sub><b>Admin</b>: who may open each app</sub></td>
  </tr>
  <tr>
    <td><img src=".github/assets/portal.png" alt="Riwaq Portal"><br><sub><b>Portal</b>: the apps each person may open</sub></td>
    <td><img src=".github/assets/sign-in.png" alt="Riwaq SSO: the sign-in page"><br><sub><b>SSO</b>: one sign-in for every app</sub></td>
  </tr>
  <tr>
    <td><img src=".github/assets/installer.png" alt="The setup wizard"><br><sub><b>Installer</b>: the setup wizard</sub></td>
    <td><img src=".github/assets/admin-ar.png" alt="Riwaq Admin in Arabic"><br><sub><b>Arabic</b>: every screen, right to left</sub></td>
  </tr>
</table>

## Principles

- **Your server, your data.** Riwaq runs on infrastructure the organization controls and sends no usage data
  anywhere. Its outside connections, such as checking for updates, renewing certificates or fetching malware
  signatures, are ones the organization sets up, and updates can also be installed from offline packages.
- **Arabic and English, equally.** One implementation for both directions; the organization chooses its default and
  each person chooses theirs.
- **Secure by default.** Every endpoint checks permissions on the server. Sessions stay in the server, not the
  browser. Releases are signed and images are pinned by digest. Certificate checks are never switched off.
- **Honest screens.** Riwaq shows what it measures and says plainly what it does not. It has no sample data, no
  invented numbers and no buttons that do nothing.

## Installing

There is no published release yet, so there is nothing to install from GitHub Releases at the moment. Once there is,
installing will take one command on a fresh server, followed by the setup wizard in the browser:

```sh
sudo ./install.sh        # from the unpacked, signature-checked release bundle
```

The installer checks the server, installs Docker from Docker's signed repository if needed, and prints a one-time
setup code for the wizard.

**Server requirements**

| | |
|---|---|
| System | Ubuntu 22.04, 24.04 or 26.04, or Debian 12 or 13 |
| Processor | x86-64 or ARM64, 2 cores or more |
| Memory | 4 GB or more |
| Disk | 20 GB free or more, plus room for files and backups |
| Network | Ports 80 and 443, and a domain name for the organization |

Until then, you can run Riwaq from source with the development environment described in
[CONTRIBUTING.md](CONTRIBUTING.md).

## Built with

| | |
|---|---|
| Server | Go (Chi, pgx, sqlc, Goose), PostgreSQL 18, Valkey, RustFS (S3-compatible storage), Keycloak, Caddy |
| Browser | React Router (framework mode), TypeScript, Tailwind CSS 4 |
| Operations | Docker Compose, Prometheus, OpenTelemetry, structured logs |
| Delivery | GitHub Actions, GitHub Container Registry, signed release manifests, SBOMs |

```
apps/admin, apps/portal, apps/drive   one Go service, one database and one web interface each
services/agent                        Riwaq Agent
packages/                             shared interface components, translations, design tokens, assets, Go libraries
infrastructure/                       Compose, the installer, Caddy, Keycloak, PostgreSQL and Prometheus configuration
api/                                  OpenAPI 3.1 descriptions of the Admin, Portal and Drive APIs
tests/                                browser, installation, routing and update tests
```

## Contributing

Contributions are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to run Riwaq locally, how the code is
organized and what a change needs. Please follow the [Code of Conduct](CODE_OF_CONDUCT.md).

## Security

Please do not open public issues for security problems. Report them privately through
[GitHub's vulnerability reporting](https://github.com/op-3/Riwaq/security/advisories/new). See
[SECURITY.md](SECURITY.md).

## License

Riwaq's source code is licensed under the [GNU Affero General Public License v3.0](LICENSE). Third-party
components keep their own licences, listed in [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md).

The Riwaq name, logo and brand artwork belong to Nahj Tech and are not covered by the AGPL.

<br>

<p align="center">
  <img src="packages/assets/brand/logo/riwaq-mark-dark.svg" alt="" width="40"><br>
  <sub>Riwaq is made by <b>Nahj Tech</b> in Oman.</sub>
</p>
