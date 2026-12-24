# Changelog

All notable changes to Riwaq are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.2.0] - unreleased

### Added

- **Riwaq Meet**, optional, from the Application Center or the setup wizard: instant and scheduled meetings, repeats
  and calendar invitations; guests, a waiting room and a lobby test of camera, microphone and connection; screen
  sharing, chat, reactions, hands, polls and breakout rooms; host and co-host controls enforced on the server.
- Media that chooses its own way: directly between two people, through a participant's device or through the media
  server, with a relay for networks that block direct connections. More media servers can be added, with groups,
  limits, draining and maintenance, and meetings move when a server stops, and go on by
  themselves when none was left and one is back.
- Layouts for a meeting: automatic, grid and speaker, with pages for large ones; pinning somebody for oneself, a
  spotlight for everyone, full screen, and a video kept on top of other windows. A layout of its own for phones.
- Backgrounds: blur or one of four drawings, made on the person's own device.
- Connection details with what is really measured, and receiving smaller videos or sound only without changing what
  the others get.
- The organization's limits on camera, shared screen and upload hold on each device, and who may send what is
  enforced by the media server too: somebody removed from a meeting is cut off there at once.
- End-to-end encryption for a meeting, with a code people can compare.
- Recording into the organizer's Riwaq Drive, under the organization's rules.
- Live captions in Arabic and English on the organization's own server, with models an administrator chooses.
- Meet in Admin: live meetings, reports, media servers and relays, policies, supervised viewing that people in the
  meeting are told about, and an audit record of each.
- Removing an installed app from the Application Center, keeping its data or deleting it, with a backup first.
- Speech models for captions can be copied to a server without internet; they are checked before they are used.
- Turning off Meet warns running meetings five minutes before they end.

### Fixed

- The dark bar in Drive and Meet shows the other apps the person may open. Before, it showed only the app itself and
  Portal.
- In Arabic, a long password no longer runs under the button that shows it.
- After a power cut the sign-in service started about 20 seconds late and took itself for part of a broken cluster. It
  now runs as the single server it is.
- Restoring a backup made before an app was installed takes that app away again. Before, its services kept running
  without their settings.
- An app that does not start is reported with the name of the service that failed.
- Monitoring shows a service that keeps crashing as not healthy. Before, it said "Starting" for as long as it did.
- Portal shows an app that somebody is given, or that is turned off, on the page that is open. Before, a new person kept
  reading "No apps yet" until they loaded it again.
- Admin's first page shows the server's processor, memory and disk, the last backup, and an update that is ready. Before,
  it said that nothing measures them. Four other pages no longer say so either.
- Arabic page titles were cut at their beginning on narrow screens, and the selected tab could be out of sight.
- Four Admin pages kept a single column on wide screens.
- Restarting a service whose name has a hyphen showed its internal name.

### Security

- The identity of a person from a directory is always worked out from the directory. Before, an identity stored on
  their account by an administrator of Keycloak itself would have been believed.
- Keycloak 26.8.4, with its makers' fixes for sixteen published vulnerabilities, and newer builds of Valkey and ClamAV.

### Changed

- Offline packages are split only when they are larger than GitHub accepts. Meet's media
  server and live captions have packages of their own; the recorder is pulled from its maker.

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

[Unreleased]: https://github.com/op-3/Riwaq/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/op-3/Riwaq/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/op-3/Riwaq/releases/tag/v0.1.0
