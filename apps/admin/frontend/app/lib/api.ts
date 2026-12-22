import { ApiError, createClient, type Problem } from "@riwaq/api-client";

const base = import.meta.env.BASE_URL;

// Several requests fail together when a session ends. Each extra redirect would cancel the one before
// and replace its login state, so only the first counts. The back button can bring this page back.
let leaving = false;
if (typeof window !== "undefined") addEventListener("pageshow", () => { leaving = false; });

/** Returns to the same page after signing in. `fresh` asks for the password again. */
export function signIn(fresh = false) {
  if (leaving) return;
  leaving = true;
  const next = location.pathname + location.search;
  const lang = document.documentElement.lang;
  location.assign(`${base}auth/login?${new URLSearchParams({ next, lang, ...(fresh ? { fresh: "1" } : {}) })}`);
}

export const api = createClient(`${base}api/v1`, () => signIn());

/** Saves a file the server makes. Fails like any other request, so a refusal can be explained. */
export async function download(path: string, query: Record<string, string | null | undefined>) {
  const params = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) if (v) params.set(k, v);
  const res = await fetch(`${base}api/v1${path}?${params}`, { credentials: "same-origin", headers: { "X-Riwaq-Request": "1" } });
  if (!res.ok) {
    if (res.status === 401) signIn();
    throw new ApiError(((await res.json().catch(() => null)) as Problem | null) ?? { title: res.statusText, status: res.status, code: "unexpected" });
  }
  const link = document.createElement("a"), url = URL.createObjectURL(await res.blob());
  link.href = url;
  link.download = /filename="([^"]+)"/.exec(res.headers.get("Content-Disposition") ?? "")?.[1] ?? "export.csv";
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 60_000);
}

export async function signOut() {
  const res = await fetch(`${base}auth/logout`, { method: "POST", credentials: "same-origin", headers: { "X-Riwaq-Request": "1" } });
  const body = (await res.json().catch(() => null)) as { redirect?: string } | null;
  location.assign(body?.redirect ?? base);
}

export type Action = "view" | "change" | "create" | "delete";
export type Me = { id: string; name: string; email: string; permissions: Record<string, Partial<Record<Action, "all" | "department">>>; freshUntil: string };

export type Organization = {
  nameEn: string; nameAr: string; legalName: string; domain: string; supportEmail: string; defaultLang: "en" | "ar"; timeZone: string; quotaBytes: number | null; createdAt: string;
};
export type Department = { id: string; nameEn: string; nameAr: string; parentId: string | null; managerId: string | null; managerName: string; quotaBytes: number | null; people: number; children: number };
export type Role = { id: string; key: string | null; name: string; assignments: number };
export type RoleDetail = Role & { requireFreshSignin: boolean; trustedNetworkOnly: boolean; permissions: { area: string; action: Action; scope: "all" | "department" }[] };
export type Assignment = {
  id: string; roleId: string; roleKey: string | null; roleName: string; userId: string | null; groupId: string | null; departmentId: string | null;
  endsAt: string | null; reason: string; holder: string;
};
export type Group = {
  id: string; name: string; description: string; kind: "everyone" | "manual" | "department"; departmentId: string | null; parentId: string | null;
  quotaBytes: number | null; canRequestMore: boolean;
};
export type GroupRow = Group & { people: number };
export type Member = { id: string; firstName: string; lastName: string; email: string; jobTitle: string; role: "" | "member" | "manager" };
export type PersonDetail = Omit<PersonRow, "roles"> & { statusReason: string; quotaBytes: number | null; createdAt: string; signInState: "synced" | "pending" | "failing"; invitation: { state: "sending" | "failing" | "sent" | "expired"; expiresAt: string } | null };
export type MailSettings = { host: string; port: number; security: "starttls" | "tls" | "none"; username: string; fromAddress: string; fromName: string; configured: boolean; hasPassword: boolean };
/** A part is null when the viewer may not see it. */
export type Access = {
  groups: { id: string; name: string; kind: Group["kind"]; role: "" | "member" | "manager" }[] | null;
  roles: { id: string; roleId: string; roleKey: string | null; roleName: string; departmentId: string | null; endsAt: string | null; groupId: string | null; groupName: string | null }[] | null;
  permissions: { roleId: string; area: string; action: Action; scope: "all" | "department" }[] | null;
  apps: { id: string; state: "on" | "off" | "maintenance"; allowed: boolean; own: "" | "own" | "blocked"; until: string | null }[] | null;
};
export type Network = { id: string; kind: "trusted" | "blocked"; name: string; cidr: string; enabled: boolean; addedAt: string; addedBy: string };
export type Networks = { trusted: Network[]; blocked: Network[]; yourAddress: string; yourNetwork: string | null; required: boolean };
export type Alert = {
  id: string; kind: "failed_signins"; level: "high" | "medium" | "low"; userId: string; ip: string; count: number; locked: boolean; firstAt: string; lastAt: string; closedAt: string | null;
  person: string; email: string; personStatus: string; departmentEn: string; departmentAr: string; closedByName: string;
};
export type AlertDetails = Alert & { events: { at: string; result: string; ip: string; app: string }[]; seenBefore: boolean; yourAddress: boolean };
export type System = { version: string; license: string; database: string; runtime: string; platform: string; processors: number; startedAt: string };
export type SecurityOverview = {
  checks: { id: "two_step" | "super_admins" | "review" | "records"; met: boolean }[]; twoStepFor: string; people: number; withTwoStep: number; superAdmins: number;
  failedSignIns: number; refused: number; blockedAddresses: number; reviewOpen: boolean; keepDays: number;
};
export type Overview = {
  health: { id: string; ok: boolean; ms: number }[] | null;
  people: { active: number; invited: number; suspended: number } | null;
  signedIn: { day: string; people: number }[] | null;
  failed: { failed: number; accounts: number } | null;
  apps: InstalledApp[] | null;
  activity: { id: string; at: string; actorName: string; action: string; resourceName: string; outcome: "ok" | "denied" | "failed" }[] | null;
};
export type ReviewItem = {
  assignmentId: string; roleId: string; roleKey: string | null; roleName: string; userId: string | null; groupId: string | null; departmentId: string | null;
  decision: "keep" | "remove" | null; outcome: string | null; holder: string; holderStatus: string; holderDepartment: string | null;
  assigned: boolean; lastUsedAt: string | null; assignedAt: string | null; suggestion: "keep" | "remove_inactive" | "remove_unused";
};
export type ReviewState = {
  open: { id: string; due: string; startedAt: string; overdue: boolean; decided: number; items: ReviewItem[] } | null;
  last: { id: string; due: string; finishedAt: string; finishedBy: string | null; kept: number; removed: number; refused: number; gone: number } | null;
  measuredSince: string;
};
export type AuditEvent = {
  id: string; at: string; app: string; actorId: string | null; actorName: string; action: string; resourceType: string; resourceId: string; resourceName: string;
  outcome: "ok" | "denied" | "failed"; ip: string | null; before: unknown; after: unknown; context: Record<string, unknown>;
};
export type PersonStatus = "invited" | "active" | "suspended" | "deleted";
export type PersonRow = {
  id: string; email: string; firstName: string; lastName: string; jobTitle: string; status: PersonStatus; source: "local" | "directory";
  departmentId: string | null; departmentEn: string | null; departmentAr: string | null; roles: string[]; lastSignInAt: string | null;
};

export type Directory = {
  id: string; name: string; kind: "ad" | "ldap"; host: string; port: number; tls: boolean; startTls: boolean; baseDn: string; bindDn: string; filter: string; enabled: boolean; syncMinutes: number; suspendMissing: boolean; useDepartments: boolean;
  people: number; syncedAt: string | null; triedAt: string | null; waiting: boolean; lastError: "" | "unreachable" | "credentials" | "enter_again" | "refused" | "last_super_admin" | "failed"; skipped: number; missing: number;
  groups: { dn: string; groupId: string }[]; seenGroups: string[]; groupsRefused: number;
};
export type ProviderInput = {
  name: string; kind: "oidc" | "saml"; enabled: boolean; secondStep: boolean; main: boolean;
  issuer: string; authUrl: string; tokenUrl: string; userInfoUrl: string; keysUrl: string; signOutUrl: string; clientId: string;
  entityId: string; signInUrl: string; certificates: string[]; nameId: "" | "email" | "persistent"; emailAttribute: string;
};
export type Provider = ProviderInput & {
  id: string; host: string; status: "off" | "unused" | "working" | "failing"; people: number | null; lastOkAt: string | null; lastErrorAt: string | null; lastError: string;
  signing: { subject: string; notBefore: string; notAfter: string; fingerprint: string }[];
  give: { redirectUrl?: string; entityId?: string; replyUrl?: string; metadataUrl?: string };
};
export type InstalledApp = { id: string; version: string; state: "on" | "off" | "maintenance"; core: boolean; url: string; address: string; installedAt: string; people: number | null };
export type AppDetails = InstalledApp & {
  needs: { id: string; version: string; met: boolean | null }[];
  groups: { id: string; name: string; kind: string; people: number; allow: boolean }[];
  persons: { id: string; firstName: string; lastName: string; email: string; status: PersonStatus; allow: boolean; until: string | null; expired: boolean }[];
};
export type ConnectedAppInput = {
  name: string; kind: "oidc" | "oauth" | "saml"; enabled: boolean; public: boolean; redirectUrls: string[]; tokenMinutes: number; keepMinutes: number;
  entityId: string; replyUrl: string; nameId: "email" | "persistent"; certificate: string; encrypt: boolean; encryptWith: string; signOutUrl: string;
  shareProfile: boolean; shareDepartment: boolean; shareGroups: boolean; sharePhone: boolean; who: "everyone" | "group" | "no_one"; groupId: string | null; secondStep: boolean;
};
type CertificateDetails = { subject: string; notBefore: string; notAfter: string; fingerprint: string };
export type ConnectedApp = ConnectedAppInput & {
  id: string; clientId: string; host: string; groupName: string; status: "active" | "off"; builtIn: boolean; secret?: string; secretAt: string | null;
  signing: CertificateDetails | null; encryption: CertificateDetails | null; updatedAt: string;
  give: { issuer?: string; discovery?: string; authUrl?: string; tokenUrl?: string; userInfoUrl?: string; keysUrl?: string; entityId?: string; signInUrl?: string; metadataUrl?: string; certificate?: string; signOutUrl: string; sent: string[] };
};
export type AppMetadata = Pick<ConnectedAppInput, "entityId" | "replyUrl" | "signOutUrl" | "nameId" | "certificate" | "encryptWith">;
export type Device = { browser: string; system: string; kind: "desktop" | "tablet" | "phone" };
export type Who = { id: string; email: string; firstName: string; lastName: string; photoVersion: number };
export type Session = { id: string; person: Who; apps: string[]; ip: string; device: Device | null; startedAt: string; lastSeenAt: string; current: boolean };
export type Attempt = { id: string; at: string; person: Who | null; app: string; ip: string; result: "ok" | "wrong" | "locked" | "suspended" | "interrupted"; device: Device | null };
export type Coverage = { people: number; twoStep: number; otp: number; securityKey: number; passkey: number; recoveryCodes: number };
type Policy = {
  methods: { otp: boolean; securityKey: boolean; recoveryCodes: boolean; passkey: boolean };
  password: { minLength: number; maxAgeDays: number; history: number; blockCommon: boolean };
  sessions: { maxMinutes: number; idleMinutes: number }; lockout: { attempts: number; minutes: number }; resetByEmail: boolean;
};
export type SignInSettings = Policy & { twoStepFor: "everyone" | "administrators" | "no_one"; defaults: Policy; coverage: Coverage };
export type Notice = { id: string; createdAt: string; unread: boolean } & (
  | { topic: "security"; kind: "failed_signins" | "account_locked"; data: { alertId: string; person: string; count: number } }
  | { topic: "updates" | "backup"; kind: "update_available" | "update_failed" | "update_rolled_back" | "backup_failed" | "restore_failed"; data: { ref: string; version: string; code: string; scope: string } });
export type NotificationPanel = { items: Notice[]; unread: number; topics: string[] };
type Channels = { inApp: boolean; email: boolean };
export type NotificationSettings = { security: Channels; updates: Channels; backup: Channels };
export type Delivery = { id: string; kind: string; toAddress: string; subject: string; state: "waiting" | "sent" | "failed"; attempts: number; lastError: string; createdAt: string; sentAt: string | null; runAfter: string };
export type MailTemplateText = { subject: string; title: string; text: string; button: string; custom: boolean };
export type MailTemplate = { id: "invitation" | "password_reset"; langs: { en: MailTemplateText; ar: MailTemplateText } };
export type MailTemplates = { templates: MailTemplate[] };
export type WebhookLast = { state: "waiting" | "sent" | "failed"; status: number | null; error: string; at: string };
export type Webhook = { id: string; name: string; url: string; events: string[]; enabled: boolean; createdAt: string; last?: WebhookLast };
export type WebhookList = { items: Webhook[]; total: number; events: string[] };
export type WebhookDetail = Webhook & { deliveries: { id: string; event: string; state: "waiting" | "sent" | "failed"; attempts: number; status: number | null; ms: number | null; lastError: string; createdAt: string; doneAt: string | null; runAfter: string }[] };
export type ApiKey = { id: string; name: string; tail: string; roleId: string; roleName: string; roleKey: string | null; createdBy: string; createdAt: string; expiresAt: string; lastUsedAt: string | null };
export type ApiKeys = { enabled: boolean; keys: ApiKey[] };
export type ApiKeyCreated = { key: string; id: string; expiresAt: string };
export type UnknownAccount = { id: string; username: string; email: string; enabled: boolean; directory: boolean };
export type Reconciliation = { at: string; people: number; accounts: number; missing: number; wrongState: number; wrongDetails: number; waiting: number; unknown: UnknownAccount[]; unknownTotal: number };
export type SignInOverview = { signIns: number; people: number; failed: number; hours: { hour: number; signIns: number }[]; coverage: Coverage; locked: (Who & { failures: number; ip: string })[] };
export type PersonSignIn = {
  methods: { id: string; type: "otp" | "webauthn" | "webauthn-passwordless" | "recovery-authn-codes"; label: string; createdAt: string; left: number | null; total: number | null }[];
  passwordSetAt: string | null; locked: boolean; failures: number; asked: string[]; sessions: number;
  links: { providerId: string; provider: string; account: string }[];
};

/** What Riwaq Agent reports. Anything it does not measure is null, and the page says so. */
export type AgentConnection = { state: "connected" | "unreachable" | "absent"; version?: string; name?: string; startedAt?: string };
export type ManagedService = { name: string; state: "running" | "starting" | "unhealthy" | "stopped"; health: string; since: string; restarts: number; exitCode: number | null; restartable: boolean; followers: string[] };
export type Resources = {
  at: string; cpu: { usedPercent: number; cores: number } | null; memory: { totalBytes: number; availableBytes: number } | null;
  disk: { totalBytes: number; availableBytes: number } | null; network: { receivedBytesPerSecond: number; sentBytesPerSecond: number } | null;
};
export type Operation = {
  id: string; kind: string; params: Record<string, string> | null; actor: { id: string; name: string }; state: "waiting" | "running" | "done" | "failed";
  steps: { name: string; state: "waiting" | "running" | "done" | "failed"; detail?: string; startedAt?: string; endedAt?: string }[];
  failure?: { code: string; detail: string }; retryOf?: string; createdAt: string; startedAt?: string; endedAt?: string;
  log: { at: string; level: "info" | "warn" | "error"; text: string }[] | null;
};
/** A product the installed release can install (Application Center). */
export type CatalogApp = {
  id: string; component: string; core: boolean; name: Record<string, string>; summary: Record<string, string>; path: string;
  needs?: string[]; services: string[]; database?: string; version: string; size: number; installed: boolean;
  /** The address offered in the layout with an address per product. */
  suggested?: string;
};
export type CatalogView = {
  agent: AgentConnection; release: { version: string; published: string } | null;
  requirements: { cpus: number; memoryMB: number; diskMB: number; docker: string; downtime: string; duration: string };
  resources: Resources | null; layout: "single-domain" | "subdomains" | ""; address?: string; mediaAddress?: string;
  apps: CatalogApp[]; last: Operation | null;
};
export type HealthHistory = { available: boolean; from: string; services: Record<string, (number | null)[]>; median: Record<string, number> };
export type Point = { at: string; value: number };
export type MetricsHistory = { available: boolean; from: string; stepSeconds: number; cpu: Point[]; memoryUsed: Point[]; memoryTotal: number | null; diskUsed: Point[]; diskTotal: number | null; network: Point[] };
export type Health = { agent: AgentConnection; checkedAt: string | null; services: ManagedService[]; resources: Resources | null; running: Operation | null };
export type AgentView = { agent: AgentConnection; running: Operation | null };
export type Authorities = { agent: AgentConnection; running: Operation | null; managed: boolean; authorities: import("../components/authority").Authority[] };

export type ReleaseNote = { title: string; detail?: string; kind?: "feature" | "fix" | "security" };
export type Release = {
  version: string; channel: "stable" | "candidate"; published: string; verified: boolean; problem?: string; notes?: Record<string, ReleaseNote[]>;
  changes?: { component: string; from: string; to: string }[]; download: number; migrations: boolean; recovery?: string; upgradeFrom?: string;
  requirements?: { cpus: number; memoryMB: number; diskMB: number; docker: string; downtime: string; duration: string };
};
export type InstalledRelease = { version: string; channel: string; published: string; commit: string; components: Record<string, { version: string; id: string }> };
export type UpdateSettings = { channel: "stable" | "candidate"; automatic: boolean; windowDay: number; windowAt: string; windowHours: number; look?: boolean };
export type UpdatesView = {
  configured: boolean; repository?: string; check: { state: string; at: string | null; retryAfter: string | null }; agent: AgentConnection;
  installed: InstalledRelease | null; latest: Release | null; releases: Release[] | null; settings: UpdateSettings; planned: { version: string; at: string } | null; running: Operation | null;
};
export type PackageUpload = { id: string; size: number; offset: number; created: string };

export type BackupCopy = { state: string; at: string; detail?: string };
export type Backup = {
  id: string; created: string; ended: string; reason: "manual" | "scheduled" | "update" | "restore"; scope: "everything" | "database"; schedule?: string; note?: string;
  version: string; databases: string[] | null; rows?: Record<string, Record<string, number>>; files: number; objects: number; size: number; sha256: string; keyId: string;
  verifiedAt?: string; copies: Record<string, BackupCopy> | null; operation?: string;
};
export type BackupSchedule = { id: string; scope: "everything" | "database"; every: "day" | "hours" | "week" | "month"; hours?: number; at?: string; weekday?: number; on: boolean };
export type BackupSettings = { schedules: BackupSchedule[]; keep: { daily: number; weekly: number; monthly: number; manual: number }; second: boolean; timeZone: string };
export type BackupDestination = { id: "local" | "second"; path: string; ready: boolean; reason?: string; space?: { total: number; free: number }; count: number };
export type BackupsView = {
  agent: AgentConnection; running: Operation | null; backups: Backup[]; settings: BackupSettings | null; destinations: BackupDestination[]; keyId: string;
  due: { schedule: string; last: string }[] | null;
};
export type LogLine = { at: string; stream: "stdout" | "stderr"; text: string };

export type DrivePolicy = {
  outsideLinks: boolean; linkDays: number; linkPassword: boolean; linkDownload: boolean; maxFileBytes: number | null; blockedExtensions: string[];
  trashDays: number; versionsKept: number; versionDays: number; scan: "off" | "required"; updatedAt: string;
};
export type DrivePerson = { id: string; name: string; usedBytes: number; quotaBytes: number | null; rule: "" | "person" | "group" | "department"; ruleId: string; ruleName: string };
export type SharedDriveUsage = { id: string; name: string; quotaBytes: number | null; usedBytes: number; members: number; managers: { id: string; name: string }[]; outsideLinks: number; createdAt: string };
export type DriveReport = {
  at: string; files: number; filesAdded30: number; currentBytes: number; trashBytes: number; versionBytes: number; previewBytes: number; usedBytes: number; reservedBytes: number;
  sharedDrives: number; links: number; outsideLinks: number; linksWithoutEnd: number; shares: number;
  byType: { type: string; bytes: number; files: number }[]; people: DrivePerson[]; drives: SharedDriveUsage[]; growth: { day: string; bytes: number; files: number }[];
  storage: { host: string; bucket: string; reachable: boolean; pingMs: number }; auditWaiting: number;
  scan: { required: boolean; configured: boolean; reachable: boolean; engine: string; pending: number; infected: number; failed: number; clean: number; oldestPending: string | null };
  locked: LockedFile[];
};
export type LockedFile = {
  itemId: string; name: string; version: number; size: number; state: "infected" | "failed"; result: string; at: string | null;
  owner: { id: string; name: string }; by: { id: string; name: string }; drive: string; inTrash: boolean;
};
