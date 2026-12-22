import { useState } from "react";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, ButtonLink, Card, DataList, Dialog, Icon, IconTile, Menu, Progress, Select, SettingRow, StatTile, Switch, type Tone } from "@riwaq/ui";
import { MeetProblem, MeetTop, useMayMeet } from "../components/meet-parts";
import { useRefresh } from "../components/monitoring-parts";
import { api } from "../lib/api";
import { useCan } from "../lib/me";
import { fromMeet, type CaptionModel, type Captions, type CaptionSettings } from "../lib/meet";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/meet-captions";

export function clientLoader({ request: { signal } }: Route.ClientLoaderArgs) {
  // Without the optional caption service this is no error, and neither is one that doesn't answer: the page says which.
  return fromMeet(async () => {
    try {
      return { captions: await api.get<Captions>("/meet/captions", undefined, signal), missing: null };
    } catch (e) {
      if (e instanceof ApiError && (e.code === "not_installed" || e.code === "captions_unavailable")) return { captions: null, missing: e.code };
      throw e;
    }
  });
}

const MB = 1024 * 1024;
const STATE: Record<Captions["state"], Tone> = { ready: "ok", starting: "warn", failing: "bad", off: "neutral", no_model: "neutral" };
const INSTALL: Record<CaptionModel["state"], Tone> = { installed: "ok", downloading: "info", verifying: "info", failed: "bad", unverified: "warn", outdated: "warn", absent: "neutral" };
const size = (m: CaptionModel) => m.files.reduce((n, f) => n + f.size, 0);
const working = (m: CaptionModel) => m.state === "downloading" || m.state === "verifying";

export default function MeetCaptions({ loaderData: { data, problem } }: Route.ComponentProps) {
  const { t } = useI18n();
  const can = useCan();
  useRefresh(data?.captions?.models.some(working) || data?.captions?.state === "starting" ? 2_000 : 15_000);
  return (
    <>
      <title>{`${t("meet.c.title")} · Riwaq Admin`}</title>
      <MeetTop title={t("meet.c.title")} />
      {!data ? <MeetProblem problem={problem} /> : data.captions ? <Service c={data.captions} /> : data.missing === "captions_unavailable" ? <Alert tone="bad" title={t("meet.c.noAnswer")}>{t("meet.c.noAnswerHint")}</Alert> : (
        <Card>
          <div className="flex flex-wrap items-center gap-16">
            <IconTile icon="captions" size={54} />
            <div className="min-w-0 flex-1"><h2 className="text-section">{t("meet.c.optional")}</h2><p className="text-small text-muted">{t("meet.c.optionalHint")}</p></div>
            {can("apps", "view") && <ButtonLink icon="download" to="/apps/center">{t("meet.c.setUp")}</ButtonLink>}
          </div>
        </Card>
      )}
    </>
  );
}

function Service({ c }: { c: Captions }) {
  const { t, format } = useI18n();
  const may = useMayMeet();
  const { busy, run, failure } = useAction("inline");
  const [add, setAdd] = useState<CaptionModel | null>(null), [remove, setRemove] = useState<CaptionModel | null>(null);
  const adding = useAction("inline"), removing = useAction("inline");
  const ready = c.models.filter((m) => m.state === "installed");
  const save = (patch: Partial<CaptionSettings>) => void run(() => api.put("/meet/captions/settings", { ...c.settings, ...patch }), t("meet.c.saved"));
  // Turned on for the first time, each language gets the model recommended for it, if it is here.
  const turnOn = (on: boolean) => {
    const models = { ...c.settings.models };
    if (on) for (const lang of ["ar", "en"]) if (!models[lang]) { const m = ready.find((x) => x.default.includes(lang)) ?? ready.find((x) => x.languages.includes(lang)); if (m) models[lang] = m.id; }
    save({ enabled: on, models });
  };
  const choose = (lang: string, id: string) => { const models = { ...c.settings.models }; if (id) models[lang] = id; else delete models[lang]; save({ models, enabled: c.settings.enabled && Object.keys(models).length > 0 }); };
  const seconds = (ms: number) => t("meet.c.seconds", { n: Math.round(ms / 100) / 10 });
  const memory = (m: CaptionModel) => m.ramMB * c.settings.workers;
  const workers = Object.values(c.workers ?? {}).flat();
  const errors = [...new Set(workers.flatMap((w) => (w.error ? [w.error] : [])))];
  const short = add && (c.host.memAvailableMB < memory(add) || c.host.diskFreeMB * MB < size(add) * 1.1);
  return (
    <div className="flex flex-col gap-16">
      <div className="flex min-h-38 flex-wrap items-center gap-10">
        <Badge tone={STATE[c.state]}>{t(`meet.c.state_${c.state}`)}</Badge>
        <span className="text-small text-muted">{t(`meet.c.stateHint_${c.state}`)}</span>
        <span className="ms-auto flex items-center gap-12 text-small font-medium">{t("meet.c.title")}<Switch label={t("meet.c.title")} checked={c.settings.enabled} disabled={!may("change") || busy || (!c.settings.enabled && ready.length === 0)} onChange={turnOn} /></span>
      </div>
      {failure}
      {errors.length > 0 && <Alert tone="bad" title={t("meet.c.engine")}><bdi dir="ltr">{errors.join(" · ")}</bdi></Alert>}
      {c.behind > 0 && <Alert tone="warn" title={t("meet.c.behind")}>{t("meet.c.behindHint", { count: c.behind })}</Alert>}
      <div className="grid gap-12 md:grid-cols-3">
        <StatTile label={t("meet.c.streams")} value={format.number(c.streams)} note={t("meet.c.streamsHint")} />
        <StatTile label={t("meet.c.delay")} value={c.delay.measured > 0 ? seconds(c.delay.medianMs + c.delay.pauseMs) : <span className="text-muted">{t("meet.notMeasured")}</span>} note={c.delay.measured > 0 ? t("meet.c.delayNote", { slow: seconds(c.delay.p90Ms + c.delay.pauseMs), count: c.delay.measured }) : t("meet.c.delayNone")} />
        <StatTile label={t("meet.c.languages")} value={c.languages.length ? c.languages.map((l) => t(`meet.langs.${l}`)).join(t("meet.comma")) : "–"} />
      </div>
      <div className="grid items-start gap-12 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
        <Card title={t("meet.c.models")}>
          <ul>
            {c.models.map((m) => (
              <li key={m.id} className="flex items-start gap-14 border-b border-line py-14 first:pt-0 last:border-0 last:pb-0">
                <IconTile icon="captions" size={38} />
                <div className="min-w-0 flex-1">
                  <p className="flex flex-wrap items-center gap-8 text-small font-medium"><bdi>{m.name}</bdi>{m.default.length > 0 && <span className="text-caption font-normal text-muted">{t("meet.c.recommended", { langs: m.default.map((l) => t(`meet.langs.${l}`)).join(t("meet.comma")) })}</span>}</p>
                  <p className="text-caption text-muted">{[m.languages.map((l) => t(`meet.langs.${l}`)).join(t("meet.comma")), format.bytes(size(m)), t("meet.c.ram", { size: format.bytes(m.ramMB * MB) })].join(" · ")}</p>
                  {m.wordErrors && <p className="text-caption text-muted">{t("meet.c.errors")} {Object.entries(m.wordErrors).map(([k, v]) => t("meet.c.errorsIn", { what: t(`meet.c.set_${k}`), n: Math.round(v) })).join(t("meet.comma"))}</p>}
                  {working(m) && <Progress className="mt-8" tone="lav" label={t(`meet.c.model_${m.state}`)} value={(m.done / size(m)) * 100} />}
                  {m.state === "failed" && m.error && <p className="mt-4 text-caption text-bad"><bdi>{t("meet.c.failedWhy", { why: m.error })}</bdi></p>}
                </div>
                {m.state !== "absent" && <Badge tone={INSTALL[m.state]}>{t(`meet.c.model_${m.state}`)}</Badge>}
                {["absent", "failed", "unverified", "outdated"].includes(m.state) && may("create") && <Button kind="secondary" icon="download" onClick={() => setAdd(m)}>{t("meet.c.add")}</Button>}
                {(m.state === "installed" || working(m)) && may("delete") && <Menu label={t("meet.r.actionsFor", { name: m.name })} items={[{ label: t(working(m) ? "meet.c.stop" : "meet.remove"), icon: "trash-2", danger: true, onSelect: () => setRemove(m) }]} />}
              </li>
            ))}
          </ul>
        </Card>
        <Card title={t("meet.c.server")}>
          <DataList rows={[
            [t("meet.c.cpus"), format.number(c.host.cpus)],
            [t("meet.memory"), t("meet.c.freeOf", { free: format.bytes(c.host.memAvailableMB * MB), all: format.bytes(c.host.memTotalMB * MB) })],
            [t("meet.c.used"), workers.length ? format.bytes(workers.reduce((n, w) => n + w.rssMB, 0) * MB) : "–"],
            [t("meet.c.disk"), format.bytes(c.host.diskFreeMB * MB)], [t("meet.c.gpu"), t("meet.c.gpuNone")],
          ]} />
        </Card>
      </div>
      {ready.length > 0 && (
        <Card title={t("meet.c.settings")}>
          {(["ar", "en"] as const).map((lang) => (
            <SettingRow key={lang} title={t("meet.c.modelFor", { lang: t(`meet.langs.${lang}`) })}>
              <Select aria-label={t("meet.c.modelFor", { lang: t(`meet.langs.${lang}`) })} className="w-240" disabled={!may("change") || busy} value={c.settings.models[lang] ?? ""} onChange={(e) => choose(lang, e.target.value)} options={[{ value: "", label: t("meet.c.noModel") }, ...ready.filter((m) => m.languages.includes(lang)).map((m) => ({ value: m.id, label: m.name }))]} />
            </SettingRow>
          ))}
          <SettingRow title={t("meet.c.workers")} hint={t("meet.c.workersHint")}><Select aria-label={t("meet.c.workers")} className="w-120" disabled={!may("change") || busy} value={String(c.settings.workers)} onChange={(e) => save({ workers: Number(e.target.value) })} options={[1, 2, 3, 4, 5, 6, 7, 8].map((n) => ({ value: String(n), label: format.number(n) }))} /></SettingRow>
          <SettingRow title={t("meet.c.threads")} hint={t("meet.c.threadsHint", { count: c.host.cpus })}><Select aria-label={t("meet.c.threads")} className="w-120" disabled={!may("change") || busy} value={String(c.settings.threads)} onChange={(e) => save({ threads: Number(e.target.value) })} options={[...new Set([1, 2, 4, 6, 8, 12, 16, c.settings.threads])].sort((a, b) => a - b).map((n) => ({ value: String(n), label: format.number(n) }))} /></SettingRow>
        </Card>
      )}
      <p className="flex items-center gap-8 text-caption text-muted"><Icon name="info" size={14} />{t("meet.c.private")}</p>
      {add && (
        <Dialog icon="download" width={520} title={t("meet.c.addTitle", { name: add.name })} description={t("meet.c.addHint")} onClose={() => setAdd(null)} onSubmit={() => void adding.run(() => api.post(`/meet/captions/models/${add.id}`), t("meet.c.adding")).then((ok) => ok && setAdd(null))}
          footer={<><Button kind="ghost" onClick={() => setAdd(null)}>{t("shell.cancel")}</Button><Button type="submit" icon="download" loading={adding.busy}>{t("meet.c.addDo")}</Button></>}>
          {adding.failure}
          <DataList rows={[
            [t("meet.c.download"), format.bytes(size(add))], [t("meet.c.disk"), format.bytes(c.host.diskFreeMB * MB)], [t("meet.c.needsMemory"), t("meet.c.freeNow", { needs: format.bytes(memory(add) * MB), free: format.bytes(c.host.memAvailableMB * MB) })],
            [t("meet.c.license"), <a key="l" className="underline" href={add.licenseUrl} target="_blank" rel="noreferrer"><bdi>{add.license}</bdi></a>],
          ]} />
          {short && <Alert tone="warn" title={t("meet.c.short")}>{t("meet.c.shortHint")}</Alert>}
          <p className="text-caption text-muted">{t("meet.c.licenseHint")}</p>
        </Dialog>
      )}
      {remove && (
        <Dialog icon="trash-2" tone="bad" width={440} title={t("meet.c.removeTitle", { name: remove.name })} description={t(Object.values(c.settings.models).includes(remove.id) ? "meet.c.removeUsed" : "meet.c.removeHint")} onClose={() => setRemove(null)} onSubmit={() => void removing.run(() => api.delete(`/meet/captions/models/${remove.id}`), t("meet.removed")).then((ok) => ok && setRemove(null))}
          footer={<><Button kind="ghost" onClick={() => setRemove(null)}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={removing.busy}>{t("meet.remove")}</Button></>}>{removing.failure}</Dialog>
      )}
    </div>
  );
}
