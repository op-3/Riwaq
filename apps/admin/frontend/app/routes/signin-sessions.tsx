import noResults from "@riwaq/assets/illustrations/no-results.svg";
import { useState } from "react";
import { Link, useSearchParams } from "react-router";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Button, Dialog, FilterSelect, PageTitle, Pagination, StateMessage, Table } from "@riwaq/ui";
import { Header } from "../components/header";
import { Search } from "../components/people-parts";
import { DeviceCell, EndSession, PersonCell, SignInTabs, useSignInNames } from "../components/signin-parts";
import { api, type Session } from "../lib/api";
import { useMe } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/signin-sessions";

const SIZE = 25;
export function clientLoader({ request }: Route.ClientLoaderArgs) {
  const q = new URL(request.url).searchParams;
  return api.get<Page<Session>>("/sessions", { search: q.get("search"), device: q.get("device"), page: q.get("page"), pageSize: SIZE }, request.signal);
}

export default function Sessions({ loaderData: { items, total } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const names = useSignInNames();
  const editable = useMe().permissions.signin?.change === "all";
  const [params, setParams] = useSearchParams();
  const [ending, setEnding] = useState<Session | "all" | null>(null);
  const filter = (key: string, value: string) =>
    setParams((prev) => { const next = new URLSearchParams(prev); if (value) next.set(key, value); else next.delete(key); if (key !== "page") next.delete("page"); return next; }, { replace: key === "search" });
  return (
    <>
      <title>{`${t("signIn.sessions")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("signIn.title")} /></Header>
      <SignInTabs actions={editable && <Button kind="secondary" icon="log-out" onClick={() => setEnding("all")}>{t("signIn.endAll")}</Button>} />
      <div className="mb-18 flex flex-wrap gap-8">
        <Search label={t("signIn.search")} value={params.get("search") ?? ""} onChange={(v) => filter("search", v)} />
        <FilterSelect label={t("signIn.device")} value={params.get("device") ?? ""} onChange={(v) => filter("device", v)} options={[{ value: "", label: t("people.all") }, ...["desktop", "phone", "tablet"].map((k) => ({ value: k, label: t(`signIn.kinds.${k}`) }))]} />
      </div>
      <Table label={t("signIn.sessions")} rows={items} rowKey={(s) => s.id}
        empty={<StateMessage art={noResults} title={t("signIn.noSessions")} actions={<Button onClick={() => setParams({})}>{t("people.clear")}</Button>} />}
        columns={[
          { key: "person", header: t("signIn.person"), cell: (s) => <Link to={`/people/${s.person.id}/sessions`} className="block rounded-xs hover:underline"><PersonCell person={s.person} sub={s.apps.map(names.app).join(" · ")} /></Link> },
          { key: "device", header: t("signIn.device"), secondary: true, cell: (s) => <DeviceCell session={s} /> },
          { key: "started", header: t("signIn.started"), secondary: true, cell: (s) => <span className="text-muted">{format.when(s.startedAt)}</span> },
          { key: "seen", header: t("signIn.lastSeen"), secondary: true, cell: (s) => <span className="text-muted">{format.when(s.lastSeenAt)}</span> },
          { key: "end", header: <span className="sr-only">{t("signIn.end")}</span>, className: "text-end", cell: (s) => (s.current ? <span className="text-muted">{t("signIn.thisOne")}</span> : editable && <Button kind="ghost" icon="log-out" aria-label={t("signIn.endOf", { name: `${s.person.firstName} ${s.person.lastName}` })} onClick={() => setEnding(s)}>{t("signIn.endShort")}</Button>) },
        ]} />
      <Pagination page={Number(params.get("page") ?? 1)} pageSize={SIZE} total={total} onPage={(p) => filter("page", String(p))} summary={(from, to) => t("signIn.range", { from, to, total })} />
      {ending === "all" ? <EndAll onClose={() => setEnding(null)} /> : ending && <EndSession session={ending} onClose={() => setEnding(null)} />}
    </>
  );
}

function EndAll({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, failure } = useAction("inline");
  const submit = async () => { if (await run(() => api.delete<{ people: number }>("/sessions"), (r) => t("signIn.endedAll", { count: r.people }))) onClose(); };
  return (
    <Dialog icon="log-out" tone="bad" title={t("signIn.endAllTitle")} description={t("signIn.endAllHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("signIn.endAll")}</Button></>}>
      {failure}
    </Dialog>
  );
}
