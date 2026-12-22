import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, ButtonLink, Card, Checkbox, Icon, Segmented, Select, SettingRow, Switch, TextInput } from "@riwaq/ui";
import { loadGroups, MeetProblem, MeetTop, Radios, SaveBar, SideMenu, Tags, useMayMeet, useMinutes } from "../components/meet-parts";
import { api, type GroupRow } from "../lib/api";
import { fromMeet, type MeetPolicy, type MeetSettings, type Overview } from "../lib/meet";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/meet-policies";

export async function clientLoader({ request: { signal } }: Route.ClientLoaderArgs) {
  const [loaded, groups] = await Promise.all([
    fromMeet(async () => {
      const [settings, overview] = await Promise.all([api.get<MeetSettings>("/meet/settings", undefined, signal), api.get<Overview>("/meet/overview", undefined, signal)]);
      return { policy: settings.policy, captions: overview.services.captions };
    }),
    loadGroups(signal),
  ]);
  return { loaded, groups };
}

const SECTIONS = ["joining", "guests", "recording", "limits", "encryption", "captions"] as const;
type Section = (typeof SECTIONS)[number];
const FIELDS: Record<Section, (keyof MeetPolicy)[]> = {
  joining: ["creators", "creatorGroups", "linkJoin", "repeatMonths"], guests: ["orgWaitingRoom"], recording: ["recorders", "recorderGroups", "recordingAccess", "recordingMonths"],
  limits: ["share", "chat", "maxMinutes", "maxPeople"], encryption: ["e2ee", "e2eeGroups"], captions: ["captionLangs", "captionPeople"],
};

export default function MeetPolicies({ loaderData: { loaded, groups }, params }: Route.ComponentProps) {
  const { t } = useI18n();
  const section = SECTIONS.find((s) => s === params.section) ?? "joining";
  return (
    <>
      <title>{`${t("meet.policies")} · Riwaq Admin`}</title>
      <MeetTop title={t("meet.policies")} />
      {loaded.data ? <Editor saved={loaded.data.policy} captions={loaded.data.captions} groups={groups} section={section} /> : <MeetProblem problem={loaded.problem} />}
    </>
  );
}

const withCurrent = (values: number[], current: number) => [...new Set([...values, current])].sort((a, b) => a - b);

function Editor({ saved, captions, groups, section }: { saved: MeetPolicy; captions: string; groups: GroupRow[]; section: Section }) {
  const { t } = useI18n();
  const minutes = useMinutes();
  const may = useMayMeet()("change");
  const [p, setP] = useState(saved);
  const [people, setPeople] = useState(String(saved.maxPeople));
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const input = { ...p, maxPeople: Number(people) || 0 };
  const changed = JSON.stringify(input) !== JSON.stringify(saved);
  const set = <K extends keyof MeetPolicy>(key: K, value: MeetPolicy[K]) => { touch(key); setP((x) => ({ ...x, [key]: value })); };
  const error = (key: keyof MeetPolicy) => fieldError(key) && <p role="alert" className="mt-6 text-small text-bad">{t(`meet.errors.${key}`)}</p>;
  const elsewhere = SECTIONS.filter((s) => s !== section && FIELDS[s].some((f) => fieldError(f)));
  const toggle = (key: "startWithoutHost" | "guests" | "guestsWait" | "recording" | "recordingLinks" | "reactions" | "captions", hint?: string) => (
    <SettingRow title={t(`meet.p.${key}`)} hint={hint}><Switch label={t(`meet.p.${key}`)} checked={p[key]} disabled={!may} onChange={(v) => set(key, v)} /></SettingRow>
  );
  const months = (key: "repeatMonths" | "recordingMonths", list: number[], none: string) => (
    <Select aria-label={t(`meet.p.${key}`)} className="w-180" disabled={!may} value={String(p[key])} onChange={(e) => set(key, Number(e.target.value))} options={withCurrent(list, p[key]).map((n) => ({ value: String(n), label: n === 0 ? none : t("meet.months", { count: n }) }))} />
  );
  const groupTags = (key: "creatorGroups" | "recorderGroups" | "e2eeGroups") => <Tags label={t(`meet.p.${key}`)} add={t("meet.addGroup")} disabled={!may} value={p[key]} onChange={(v) => set(key, v)} options={groups.map((g) => ({ value: g.id, label: g.name }))} />;
  const choose = <K extends "linkJoin" | "recordingAccess" | "share" | "chat" | "captionPeople">(key: K, values: MeetPolicy[K][]) => (
    <Select aria-label={t(`meet.p.${key}`)} className="w-280 max-md:w-full" disabled={!may} value={p[key]} onChange={(e) => set(key, e.target.value as MeetPolicy[K])} options={values.map((v) => ({ value: v, label: t(`meet.p.${key}_${v}`) }))} />
  );
  return (
    <SideMenu label={t("meet.policies")} items={SECTIONS.map((s) => ({ to: s === "joining" ? "/meet/policies" : `/meet/policies/${s}`, label: t(`meet.sections.${s}`), end: true }))}>
      {!may && <Alert title={t("meet.viewOnly")}>{t("meet.viewOnlyHint")}</Alert>}
      {failure}
      {elsewhere.length > 0 && <Alert tone="bad" title={t("meet.alsoIn", { where: elsewhere.map((s) => t(`meet.sections.${s}`)).join(" · ") })} />}
      <Card>
        {section === "joining" && (
          <>
            <SettingRow title={t("meet.p.creators")} hint={t("meet.p.creatorsHint")}>
              <div className="flex flex-col items-end gap-8 max-md:items-start">
                {may ? <Segmented label={t("meet.p.creators")} value={p.creators} onChange={(v) => set("creators", v)} options={[{ value: "everyone", label: t("meet.p.creators_everyone") }, { value: "groups", label: t("meet.p.creators_groups") }]} /> : <span className="text-small">{t(`meet.p.creators_${p.creators}`)}</span>}
                {p.creators === "groups" && groupTags("creatorGroups")}
                {error("creatorGroups")}
              </div>
            </SettingRow>
            <SettingRow title={t("meet.p.linkJoin")}>{choose("linkJoin", ["org_and_guests", "org", "invited"])}</SettingRow>
            {toggle("startWithoutHost", t("meet.p.startWithoutHostHint"))}
            <SettingRow title={t("meet.p.repeatMonths")} hint={t("meet.p.repeatMonthsHint")}>{months("repeatMonths", [0, 3, 6, 12, 24], t("meet.p.noLimit"))}</SettingRow>
          </>
        )}
        {section === "guests" && (
          <>
            {toggle("guests", t("meet.p.guestsHint"))}
            {toggle("guestsWait", t("meet.p.guestsWaitHint"))}
            <SettingRow title={t("meet.p.orgWaitingRoom")}><Radios label={t("meet.p.orgWaitingRoom")} disabled={!may} value={p.orgWaitingRoom} onChange={(v) => set("orgWaitingRoom", v)} options={(["organizer", "always", "never"] as const).map((v) => ({ value: v, label: t(`meet.p.orgWaitingRoom_${v}`) }))} /></SettingRow>
            <SettingRow title={t("meet.p.guestsCan")}>
              <div className="flex flex-col gap-8">{(["guestChat", "guestShare", "guestRecordings"] as const).map((k) => <Checkbox key={k} label={t(`meet.p.${k}`)} disabled={!may || !p.guests} checked={p[k]} onChange={(v) => set(k, v)} />)}</div>
            </SettingRow>
          </>
        )}
        {section === "recording" && (
          <>
            {toggle("recording")}
            <SettingRow title={t("meet.p.recorders")} hint={t("meet.p.recordersHint")}>
              <div className="flex flex-col items-end gap-10 max-md:items-start">
                <Radios label={t("meet.p.recorders")} disabled={!may || !p.recording} value={p.recorders} onChange={(v) => set("recorders", v)} options={(["hosts", "hosts_and_groups", "groups"] as const).map((v) => ({ value: v, label: t(`meet.p.recorders_${v}`) }))} />
                {p.recorders !== "hosts" && groupTags("recorderGroups")}
                {error("recorderGroups")}
              </div>
            </SettingRow>
            <SettingRow title={t("meet.p.recordingAccess")} hint={t("meet.p.recordingAccessHint")}>{choose("recordingAccess", ["meeting", "organizer", "organization"])}</SettingRow>
            <SettingRow title={t("meet.p.recordingMonths")} hint={t("meet.p.recordingMonthsHint")}>{months("recordingMonths", [0, 1, 3, 6, 12, 24, 60], t("meet.p.untilDeleted"))}</SettingRow>
            <SettingRow title={t("meet.p.tellRecording")} hint={t("meet.p.tellRecordingHint")}><span className="flex items-center gap-8"><Icon name="lock" size={14} className="text-muted" /><Switch label={t("meet.p.tellRecording")} checked disabled onChange={() => undefined} /></span></SettingRow>
            {toggle("recordingLinks", t("meet.p.recordingLinksHint"))}
          </>
        )}
        {section === "limits" && (
          <>
            <SettingRow title={t("meet.p.share")} hint={t("meet.p.shareHint")}>{choose("share", ["everyone", "hosts"])}</SettingRow>
            <SettingRow title={t("meet.p.chat")}>{choose("chat", ["everyone", "hosts", "off"])}</SettingRow>
            {toggle("reactions")}
            <SettingRow title={t("meet.p.maxMinutes")} hint={t("meet.p.maxMinutesHint")}>
              <Select aria-label={t("meet.p.maxMinutes")} className="w-180" disabled={!may} value={String(p.maxMinutes)} onChange={(e) => set("maxMinutes", Number(e.target.value))} options={withCurrent([60, 120, 240, 480, 720, 1440], p.maxMinutes).map((n) => ({ value: String(n), label: minutes(n) }))} />
            </SettingRow>
            <SettingRow title={t("meet.p.maxPeople")} hint={t("meet.p.maxPeopleHint")}>
              <div><TextInput ltr aria-label={t("meet.p.maxPeople")} aria-invalid={Boolean(fieldError("maxPeople"))} inputMode="numeric" className="w-120" disabled={!may} value={people} onChange={(e) => { touch("maxPeople"); setPeople(e.target.value.replace(/\D/g, "")); }} />{error("maxPeople")}</div>
            </SettingRow>
          </>
        )}
        {section === "encryption" && (
          <>
            <SettingRow title={t("meet.p.e2ee")} hint={t("meet.p.e2eeHint")}><Radios label={t("meet.p.e2ee")} disabled={!may} value={p.e2ee} onChange={(v) => set("e2ee", v)} options={(["off", "available", "required"] as const).map((v) => ({ value: v, label: t(`meet.p.e2ee_${v}`) }))} /></SettingRow>
            {p.e2ee === "available" && <SettingRow title={t("meet.p.e2eeGroups")} hint={t("meet.p.e2eeGroupsHint")}>{groupTags("e2eeGroups")}</SettingRow>}
            <div className="mt-14"><Alert tone="warn" title={t("meet.p.e2eeStops")}>{t("meet.p.e2eeStopsHint")}</Alert></div>
          </>
        )}
        {section === "captions" && (
          <>
            {toggle("captions", t("meet.p.captionsHint"))}
            <SettingRow title={t("meet.p.captionLangs")}>
              <div className="flex flex-col gap-8">
                {(["ar", "en"] as const).map((l) => <Checkbox key={l} label={t(`meet.langs.${l}`)} disabled={!may || !p.captions} checked={p.captionLangs.includes(l)} onChange={(on) => set("captionLangs", (["ar", "en"] as const).filter((x) => (x === l ? on : p.captionLangs.includes(x))))} />)}
                {error("captionLangs")}
              </div>
            </SettingRow>
            <SettingRow title={t("meet.p.captionPeople")}>{choose("captionPeople", ["everyone", "members"])}</SettingRow>
          </>
        )}
      </Card>
      {section === "captions" && <Alert title={t("meet.p.captionsNeed")} action={<ButtonLink kind="secondary" to="/meet/captions">{t("meet.tabs.captions")}</ButtonLink>}>{t(`meet.p.captionsNeed_${captions}`)}</Alert>}
      <SaveBar show={may && changed} busy={busy} onReset={() => { setP(saved); setPeople(String(saved.maxPeople)); }} onSave={() => void run(() => api.put("/meet/settings/policy", input), t("meet.policySaved"))} />
    </SideMenu>
  );
}
