import { useCallback, useEffect, useState } from "react";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Button, ChoiceCard, Dialog, Field, Icon, IconTile, PasswordInput, Select, Spinner, Switch, TextInput, TwoLine, useToast, cx } from "@riwaq/ui";
import { api, GIVEN, linkAddress, type Access, type AccessRequest, type Found, type Grant, type Item, type LinkView, type Principal, type Role } from "../lib/api";
import { useMe } from "../lib/place";

/** The end of a chosen day, in the person's own time, as the server reads times. */
export const endOfDay = (day: string) => (day ? new Date(`${day}T23:59:59`).toISOString() : null);
const dayOf = (iso: string | null) => (iso ? new Date(iso).toLocaleDateString("en-CA") : "");
const today = () => new Date().toLocaleDateString("en-CA");

export function useFail() {
  const { t } = useI18n();
  const toast = useToast();
  return useCallback((err: unknown) => {
    const code = err instanceof ApiError ? err.code : "network";
    toast({ tone: "bad", text: t(`errors.${code}`) === `errors.${code}` ? t("errors.other") : t(`errors.${code}`) });
  }, [t, toast]);
}

/** The icon or initials of a person or group. */
export function Who({ g, size = 40 }: { g: Pick<Grant, "kind" | "name">; size?: number }) {
  return g.kind === "group" ? <IconTile icon="users" size={size} /> : <Avatar name={g.name || "?"} size={size} />;
}

/** The quieter line under a person or group: their email or title, or a group's size. */
export function useSub() {
  const { t, format } = useI18n();
  return (g: { kind: string; email?: string; detail?: string; members?: number; known?: boolean }) =>
    g.known === false ? t("share.unknown") : g.kind === "group" ? t("share.people", { count: g.members ?? 0, n: format.number(g.members ?? 0) }) : g.detail || g.email || "";
}

/** Who has access to an item, and for those who may share it: giving, changing and taking back roles, its link, and requests. */
export function ShareDialog({ item, onClose }: { item: Item; onClose: () => void }) {
  const { t, format } = useI18n();
  const me = useMe();
  const toast = useToast();
  const fail = useFail();
  const sub = useSub();
  const [access, setAccess] = useState<Access | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [mode, setMode] = useState<"list" | "add" | "link">("list");
  const [removing, setRemoving] = useState<Grant | null>(null);
  const load = useCallback(() => api.get<Access>(`/items/${item.id}/access`).then(setAccess, setError), [item.id]);
  useEffect(() => { void load(); }, [load]);

  const manage = access?.role === "manager" || access?.role === "owner";
  const change = async (g: Grant, role: string) => {
    if (role === "none") return setRemoving(g);
    try {
      setAccess(await api.post<Access>(`/items/${item.id}/shares`, { to: [{ kind: g.kind, id: g.id }], role, until: g.until }));
      toast({ text: t("share.changed") });
    } catch (err) { fail(err); }
  };

  if (mode === "add" && access) return <AddPeople item={item} onBack={() => setMode("list")} onDone={(a) => { setAccess(a); setMode("list"); }} />;
  if (mode === "link" && access) return <LinkDialog item={item} link={access.link} onBack={() => setMode("list")} onDone={() => { void load(); setMode("list"); }} />;
  if (removing) {
    return (
      <Dialog tone="bad" icon="user-x" width={440} title={t("share.removeTitle", { name: removing.name || t("share.unknown") })} description={t(item.kind === "folder" ? "share.removeHintFolder" : "share.removeHint")}
        onClose={() => setRemoving(null)} onSubmit={async () => {
          try {
            setAccess(await api.delete<Access>(`/items/${item.id}/shares/${removing.kind}/${removing.id}`));
            toast({ text: t("share.removed") });
          } catch (err) { fail(err); }
          setRemoving(null);
        }}
        footer={<><Button kind="secondary" onClick={() => setRemoving(null)}>{t("dialogs.cancel")}</Button><Button type="submit" kind="danger">{t("share.remove")}</Button></>} />
    );
  }

  return (
    <Dialog width={560} title={t("share.title", { name: item.name })} onClose={onClose}
      footer={<Button onClick={onClose}>{t("share.done")}</Button>}>
      {error ? <p className="text-small text-bad">{error instanceof ApiError && error.status === 404 ? t("errors.not_found") : t("errors.other")}</p>
        : !access ? <div className="flex justify-center p-24"><Spinner /></div>
        : (
          <>
            {manage && (
              <button type="button" onClick={() => setMode("add")} className="flex h-48 items-center gap-10 rounded-pill bg-canvas px-16 text-start text-small text-muted hover:bg-line">
                <Icon name="search" />{t("share.addPlaceholder")}
              </button>
            )}
            {access.requests.length > 0 && <Requests list={access.requests} onDone={() => void load()} />}
            <section aria-labelledby="who" className="flex flex-col gap-4">
              <h3 id="who" className="text-small text-muted">{t("share.who")}</h3>
              <ul className="flex flex-col">
                {access.owner && (
                  <li className="flex items-center justify-between gap-12 py-8">
                    <TwoLine lead={<Who g={access.owner} />} title={access.owner.id === me.id ? t("share.you", { name: access.owner.name }) : access.owner.name || t("share.unknown")} sub={sub(access.owner)} />
                    <span className="text-small text-muted">{t("roles.owner")}</span>
                  </li>
                )}
                {access.drive && (
                  <li className="flex items-center justify-between gap-12 py-8">
                    <TwoLine lead={<IconTile icon="square-stack" size={40} />} title={t("share.driveMembers", { name: access.drive.name })} sub={t("share.members", { count: access.drive.members, n: format.number(access.drive.members) })} />
                    <span className="text-small text-muted">{t("share.byMembership")}</span>
                  </li>
                )}
                {access.grants.map((g) => (
                  <li key={`${g.kind}${g.id}${g.from?.id ?? ""}`} className="flex items-center justify-between gap-12 py-8">
                    <TwoLine lead={<Who g={g} />}
                      title={g.id === me.id ? t("share.you", { name: g.name }) : g.name || t("share.unknown")}
                      sub={[sub(g), g.until && t("share.until", { date: format.date(g.until) }), g.inherited && (g.from ? t("share.from", { name: g.from.name }) : t("share.fromAbove"))].filter(Boolean).join(" \u00b7 ")} />
                    {manage && !g.inherited ? (
                      <label className="w-150 shrink-0">
                        <span className="sr-only">{t("share.roleFor", { name: g.name })}</span>
                        <Select value={g.role} onChange={(e) => void change(g, e.target.value)}
                          options={[...GIVEN.map((r) => ({ value: r, label: t(`roles.${r}`) })), { value: "none", label: t("share.remove") }]} />
                      </label>
                    ) : <span className="shrink-0 text-small text-muted">{t(`roles.${g.role}`)}</span>}
                  </li>
                ))}
              </ul>
            </section>
            {item.kind === "file" && <LinkRow link={access.link} manage={manage} onSettings={() => setMode("link")} />}
            {item.kind === "folder" && <p className="text-caption text-muted">{t("share.folderHint")}</p>}
          </>
        )}
    </Dialog>
  );
}

/** The file's link: who it works for, with Copy, and its settings for those who may share. */
function LinkRow({ link, manage, onSettings }: { link: LinkView | null; manage: boolean; onSettings: () => void }) {
  const { t, format } = useI18n();
  const me = useMe();
  const toast = useToast();
  const org = (document.documentElement.lang === "ar" ? me.organization.nameAr : me.organization.nameEn) || me.organization.nameEn;
  const [title, hint, icon] = !link ? [t("share.linkNone"), t("share.linkNoneHint"), "lock" as const]
    : link.audience === "organization" ? [t("share.linkOrg", { org }), t("share.linkOrgHint"), "building-2" as const]
    : [t("share.linkOutside"), t("share.linkOutsideHint"), "globe" as const];
  const extra = link && [link.expiresAt && t("share.linkEnds", { date: format.date(link.expiresAt) }), link.hasPassword && t("share.linkPassword"), !link.download && t("share.linkNoDownload")].filter(Boolean).join(" \u00b7 ");
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(linkAddress(link!.token!));
      toast({ text: t("share.copied") });
    } catch { toast({ tone: "bad", text: t("share.copyFailed") }); }
  };
  return (
    <div className="flex flex-wrap items-center gap-12 rounded-lg bg-canvas p-16">
      <IconTile icon={icon} tone="neutral" size={44} />
      <div className="min-w-0 flex-1 text-small"><p className="font-medium">{title}</p><p className="text-muted">{hint}</p>{extra && <p className="text-caption text-muted">{extra}</p>}</div>
      <div className="flex gap-8">
        {link?.token && <Button kind="secondary" icon="link" onClick={() => void copy()}>{t("share.copyLink")}</Button>}
        {manage && <Button kind={link ? "ghost" : "secondary"} icon={link ? "settings" : "link"} onClick={onSettings}>{link ? t("share.linkSettings") : t("share.makeLink")}</Button>}
      </div>
    </div>
  );
}

/** Find people and groups in the directory, choose some, and give them one role. */
function AddPeople({ item, onBack, onDone }: { item: Item; onBack: () => void; onDone: (a: Access) => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const fail = useFail();
  const [chosen, setChosen] = useState<Found[]>([]);
  const [role, setRole] = useState<Role>("viewer");
  const [until, setUntil] = useState("");
  const [busy, setBusy] = useState(false);
  const share = async () => {
    setBusy(true);
    try {
      const a = await api.post<Access>(`/items/${item.id}/shares`, { to: chosen.map(({ kind, id }): Principal => ({ kind, id })), role, until: endOfDay(until) });
      toast({ text: t("share.shared", { count: chosen.length, n: chosen.length, name: chosen[0]!.name }) });
      onDone(a);
    } catch (err) { fail(err); } finally { setBusy(false); }
  };
  return (
    <Dialog width={560} title={t("share.title", { name: item.name })} onClose={onBack} onSubmit={() => void share()}
      footer={<><Button kind="secondary" onClick={onBack}>{t("dialogs.cancel")}</Button><Button type="submit" icon="send" loading={busy} disabled={!chosen.length}>{t("share.share")}</Button></>}>
      <PeoplePicker chosen={chosen} onChange={setChosen} />
      <div className="grid gap-16 md:grid-cols-2">
        <Field label={t("share.role")}><Select value={role} onChange={(e) => setRole(e.target.value as Role)} options={GIVEN.map((r) => ({ value: r, label: t(`roles.${r}`) }))} /></Field>
        <Field label={t("share.untilLabel")} hint={t("share.untilHint")}><TextInput type="date" ltr min={today()} value={until} onChange={(e) => setUntil(e.target.value)} /></Field>
      </div>
      <p className="text-caption text-muted">{t(`share.roleHint.${role}`)}</p>
    </Dialog>
  );
}

/** Find active people and groups in the directory and choose several. */
/** Finds people and groups who may use Drive; with `people`, people only. */
export function PeoplePicker({ chosen, onChange, people, focus = true }: { chosen: Found[]; onChange: (f: Found[]) => void; people?: boolean; focus?: boolean }) {
  const { t } = useI18n();
  const [q, setQ] = useState("");
  const [found, setFound] = useState<Found[]>([]);
  const setChosen = onChange;
  useEffect(() => {
    if (!q.trim()) return setFound([]);
    const ctl = new AbortController();
    const timer = setTimeout(() => api.get<{ items: Found[] }>("/directory", { q }, ctl.signal).then((x) => setFound(people ? x.items.filter((f) => f.kind === "person") : x.items), () => {}), 200);
    return () => { clearTimeout(timer); ctl.abort(); };
  }, [q, people]);
  const pick = (f: Found) => { if (!chosen.some((c) => c.id === f.id)) setChosen([...chosen, f]); setQ(""); };
  return (
    <>
      <div className="flex flex-wrap items-center gap-8 rounded-lg p-8 ring-2 ring-lav-deep">
        {chosen.map((c) => (
          <span key={c.id} className="flex h-36 items-center gap-6 rounded-pill bg-canvas ps-4 pe-6 text-small">
            <Who g={c} size={28} /><bdi>{c.name}</bdi>
            <button type="button" aria-label={t("share.unchoose", { name: c.name })} onClick={() => setChosen(chosen.filter((x) => x.id !== c.id))} className="flex size-24 items-center justify-center rounded-pill hover:bg-line"><Icon name="x" size={14} /></button>
          </span>
        ))}
        <input autoFocus={focus} data-autofocus={focus || undefined} value={q} onChange={(e) => setQ(e.target.value)} aria-label={t("share.addPlaceholder")} placeholder={chosen.length ? "" : t("share.addPlaceholder")}
          dir="auto" className="h-36 min-w-120 flex-1 bg-transparent px-8 text-small outline-none" />
      </div>
      {q.trim() && (
        <ul aria-label={t("share.found")} className="flex flex-col rounded-lg p-4 ring-1 ring-line">
          {found.length === 0 && <li className="p-12 text-small text-muted">{t("share.nobody")}</li>}
          {found.map((f) => (
            <li key={f.id}>
              <button type="button" onClick={() => pick(f)} className="flex w-full items-center gap-12 rounded-md p-10 text-start hover:bg-lav-soft">
                <TwoLine lead={<Who g={f} />} title={f.name} sub={f.kind === "group" ? t("share.people", { count: f.members ?? 0, n: f.members ?? 0 }) : f.detail || f.email} />
              </button>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

/** Who a file's link works for, until when, with or without a password, and whether it may be downloaded. */
function LinkDialog({ item, link, onBack, onDone }: { item: Item; link: LinkView | null; onBack: () => void; onDone: () => void }) {
  const { t, format } = useI18n();
  const me = useMe();
  const toast = useToast();
  const fail = useFail();
  const org = (document.documentElement.lang === "ar" ? me.organization.nameAr : me.organization.nameEn) || me.organization.nameEn;
  const [audience, setAudience] = useState<"none" | "organization" | "outside">(link?.audience ?? "organization");
  const [password, setPassword] = useState("");
  const [removePassword, setRemovePassword] = useState(false);
  // The organization may forbid downloads by link, and ask for a password on every link for people outside.
  const [download, setDownload] = useState((link?.download ?? true) && me.links.download);
  const passwordNeeded = audience === "outside" && me.links.password;
  const [warn, setWarn] = useState(false);
  const [busy, setBusy] = useState(false);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const days = me.links.days;
  // The last day whose end is still within the organization's days: a link ends at the end of the day chosen.
  const latest = days ? new Date(Date.now() + (days - 1) * 86400000).toLocaleDateString("en-CA") : undefined;
  // A new link where the organization sets an end starts at the latest day allowed; the person may choose sooner.
  const [ends, setEnds] = useState(link ? dayOf(link.expiresAt ?? null) : latest ?? "");

  const save = async () => {
    setErrors({});
    if (audience === "outside" && link?.audience !== "outside" && !warn) return setWarn(true);
    setWarn(false);
    setBusy(true);
    try {
      if (audience === "none") {
        if (!link) return onBack();
        await api.delete(`/items/${item.id}/link`);
        toast({ text: t("share.linkRemoved") });
      } else {
        const v = await api.put<LinkView>(`/items/${item.id}/link`, {
          audience, download, expiresAt: endOfDay(ends),
          password: removePassword ? "" : password || undefined, // nothing typed keeps the password the link has
        });
        if (!link && v.token) await navigator.clipboard.writeText(linkAddress(v.token)).then(() => toast({ text: t("share.linkMadeCopied") }), () => toast({ text: t("share.linkMade") }));
        else toast({ text: t("share.linkSaved") });
      }
      onDone();
    } catch (err) {
      if (err instanceof ApiError && err.problem.fields) setErrors(err.problem.fields);
      else fail(err);
    } finally { setBusy(false); }
  };

  if (warn) {
    return (
      <Dialog tone="warn" icon="triangle-alert" width={480} title={t("share.outsideTitle")} description={t("share.outsideHint")} onClose={() => setWarn(false)} onSubmit={() => void save()}
        footer={<><Button kind="secondary" onClick={() => setWarn(false)}>{t("share.back")}</Button><Button type="submit" loading={busy}>{t("share.outsideConfirm")}</Button></>}>
        <ul className="flex list-disc flex-col gap-4 ps-20 text-small">
          <li>{t("share.outsidePoint1")}</li>
          <li>{password || link?.hasPassword ? t("share.outsidePoint2Pass") : t("share.outsidePoint2")}</li>
          <li>{ends ? t("share.outsidePoint3", { date: format.date(endOfDay(ends)!) }) : t("share.outsidePoint3None")}</li>
        </ul>
      </Dialog>
    );
  }
  return (
    <Dialog width={560} title={t("share.linkSettings")} description={<bdi>{item.name}</bdi>} onClose={onBack} onSubmit={() => void save()}
      footer={<><Button kind="secondary" onClick={onBack}>{t("share.back")}</Button><Button type="submit" loading={busy}>{t("share.save")}</Button></>}>
      <div role="radiogroup" aria-label={t("share.linkWho")} className="flex flex-col gap-12">
        <ChoiceCard name="audience" icon="lock" checked={audience === "none"} onChange={() => setAudience("none")} title={t("share.linkNone")} hint={link ? t("share.linkNoneRemove") : t("share.linkNoneHint")} />
        <ChoiceCard name="audience" icon="building-2" checked={audience === "organization"} onChange={() => setAudience("organization")} title={t("share.linkOrg", { org })} hint={t("share.linkOrgHint")} />
        <ChoiceCard name="audience" icon="globe" disabled={!me.links.outside} checked={audience === "outside"} onChange={() => setAudience("outside")} title={t("share.linkOutside")}
          hint={me.links.outside ? t("share.linkOutsideHint") : t("share.linkOutsideOff", { org })} />
      </div>
      {audience !== "none" && (
        <>
          <div className="grid gap-16 md:grid-cols-2">
            <Field label={t("share.linkEndsLabel")} error={errors.expiresAt && t(`share.ends.${errors.expiresAt}`, { days })} hint={days ? t("share.linkDays", { org, days: format.number(days) }) : t("share.linkNoEnd")}>
              <TextInput type="date" ltr min={today()} max={latest} required={days > 0} value={ends} onChange={(e) => setEnds(e.target.value)} />
            </Field>
            <Field label={passwordNeeded ? t("share.linkPassword") : t("share.passwordLabel")} error={errors.password && (errors.password === "required" ? t("share.passwordRequired", { org }) : t("share.passwordShort"))}
              hint={link?.hasPassword && !password ? (removePassword ? t("share.passwordWillGo") : t("share.passwordKept")) : passwordNeeded ? t("share.passwordRequired", { org }) : t("share.passwordHint")}>
              <PasswordInput autoComplete="new-password" value={password} disabled={removePassword} required={passwordNeeded && !link?.hasPassword} onChange={(e) => setPassword(e.target.value)} />
            </Field>
          </div>
          {link?.hasPassword && !passwordNeeded && (
            <label className="flex items-center gap-8 text-small"><input type="checkbox" checked={removePassword} onChange={(e) => { setRemovePassword(e.target.checked); setPassword(""); }} className="size-16 accent-ink" />{t("share.passwordRemove")}</label>
          )}
          <div className="flex items-center justify-between gap-16">
            <div className="text-small"><p className="font-medium">{t("share.download")}</p>
              <p className="text-muted">{!me.links.download ? t("share.downloadPolicy", { org }) : download ? t("share.downloadOn") : t("share.downloadOff")}</p></div>
            <Switch checked={download} onChange={setDownload} label={t("share.download")} disabled={!me.links.download} />
          </div>
          <p className={cx("text-caption text-muted", !download && "text-warn")}>{t("share.downloadNote")}</p>
        </>
      )}
    </Dialog>
  );
}

/** Requests for access waiting for the person: give a role, or deny. */
export function Requests({ list, onDone }: { list: AccessRequest[]; onDone: () => void }) {
  const { t, format } = useI18n();
  const toast = useToast();
  const fail = useFail();
  const [roles, setRoles] = useState<Record<string, Role>>({});
  const decide = async (r: AccessRequest, approve: boolean) => {
    try {
      await api.post(`/requests/${r.id}`, { approve, role: roles[r.id] ?? "viewer" });
      toast({ text: approve ? t("requests.approved", { name: r.requester.name }) : t("requests.denied") });
      onDone();
    } catch (err) { fail(err); }
  };
  return (
    <section aria-labelledby="requests" className="flex flex-col gap-8 rounded-lg bg-lav-soft p-16">
      <h3 id="requests" className="text-small font-medium">{t("requests.title", { count: list.length, n: format.number(list.length) })}</h3>
      <ul className="flex flex-col gap-12">
        {list.map((r) => (
          <li key={r.id} className="flex flex-col gap-8">
            <TwoLine lead={<Who g={r.requester} />} title={r.requester.name || t("share.unknown")}
              sub={t("requests.asks", { item: r.item.name, when: format.when(r.createdAt) })} />
            {r.message && <p dir="auto" className="rounded-md bg-surface p-10 text-small">{r.message}</p>}
            <div className="flex flex-wrap items-center gap-8">
              <label className="w-150"><span className="sr-only">{t("share.roleFor", { name: r.requester.name })}</span>
                <Select value={roles[r.id] ?? "viewer"} onChange={(e) => setRoles({ ...roles, [r.id]: e.target.value as Role })} options={GIVEN.map((x) => ({ value: x, label: t(`roles.${x}`) }))} />
              </label>
              <Button icon="check" onClick={() => void decide(r, true)}>{t("requests.approve")}</Button>
              <Button kind="secondary" onClick={() => void decide(r, false)}>{t("requests.deny")}</Button>
            </div>
          </li>
        ))}
      </ul>
    </section>
  );
}
