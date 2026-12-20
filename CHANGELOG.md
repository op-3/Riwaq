# Changelog

All notable changes to Riwaq are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.0] - 2026-12-20

The first release of Riwaq. It has not been independently audited; the known limitations are listed in the
[README](README.md#known-limitations).

### Added

- **Riwaq Admin**: organization, departments, people, groups, roles and permission reviews; sign-in policies,
  directories (LDAP, Active Directory), identity providers and connected apps; app access; security overview,
  networks and alerts; audit log; monitoring and logs; notifications; updates; backup and restore; settings, API
  keys and webhooks; the setup wizard.
- **Riwaq SSO**: Keycloak with Riwaq's sign-in and email theme in English and Arabic, set up and kept in step by Admin.
- **Riwaq Portal**: the page people start from, listing the apps each person may open.
- **Riwaq Drive**: folders and files, resumable uploads, versions, previews, sharing, links, Shared Drives, trash,
  quotas, the organization's file and sharing rules, and optional malware scanning with ClamAV.
- **Riwaq Agent and the installer**: installation from signed releases, updates with automatic rollback, offline
  packages, encrypted backups and restores, and changing the installation's address.

[Unreleased]: https://github.com/op-3/Riwaq/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/op-3/Riwaq/releases/tag/v0.1.0
