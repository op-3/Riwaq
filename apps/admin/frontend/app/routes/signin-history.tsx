import noResults from "@riwaq/assets/illustrations/no-results.svg";
import { Link, useSearchParams } from "react-router";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Badge, Button, FilterSelect, PageTitle, Pagination, StateMessage, Table, TwoLine, type Tone } from "@riwaq/ui";
import { Header } from "../components/header";
import { Search } from "../components/people-parts";
import { DeviceCell, PersonCell, SignInTabs, useSignInNames } from "../components/signin-parts";
import { api, download, type Attempt } from "../lib/api";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/signin-history";

const SIZE = 25;
const TONE: Record<Attempt["result"], Tone> = { ok: "ok", wrong: "bad", locked: "bad", suspended: "bad", interrupted: "neutral" };

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  const q = new URL(request.url).searchParams;
  return api.get<Page<Attempt>>("/sign-in/history", { search: q.get("search"), result: q.get("result"), days: q.get("days"), page: q.get("page"), pageSize: SIZE }, request.signal);
}

export default function History({ loaderData: { items, total } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const names = useSignInNames();
  const { busy, run } = useAction();
  const [params, setParams] = useSearchParams();
  const filter = (key: string, value: string) =>
    setParams((prev) => { const next = new URLSearchParams(prev); if (value) next.set(key, value); else next.delete(key); if (key !== "page") next.delete("page"); return next; }, { replace: key === "search" });
  return (
    <>
      <title>{`${t("signIn.history")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("signIn.title")} /></Header>
      <SignInTabs actions={<Button kind="secondary" icon="download" loading={busy} onClick={() => run(() => download("/sign-in/history/export", { search: params.get("search"), result: params.get("result"), days: params.get("days") ?? "1" }), t("audit.exported"))}>{t("audit.export")}</Button>} />
      <div className="mb-18 flex flex-wrap gap-8">
        <Search label={t("signIn.search")} value={params.get("search") ?? ""} onChange={(v) => filter("search", v)} />
        <FilterSelect label={t("signIn.result")} value={params.get("result") ?? ""} onChange={(v) => filter("result", v)} options={[{ value: "", label: t("people.all") }, ...["ok", "failed", "locked", "suspended", "interrupted"].map((r) => ({ value: r, label: t(`signIn.results.${r}`) }))]} />
        <FilterSelect label={t("audit.period")} value={params.get("days") ?? "1"} onChange={(v) => filter("days", v)} options={["1", "7", "30", "90"].map((d) => ({ value: d, label: d === "1" ? t("person.today") : t("audit.days", { count: Number(d) }) }))} />
      </div>
      <Table label={t("signIn.history")} rows={items} rowKey={(a) => a.id}
        empty={<StateMessage art={noResults} title={t("signIn.noHistory")} actions={params.size > 0 && <Button onClick={() => setParams({})}>{t("people.clear")}</Button>} />}
        columns={[
          { key: "person", header: t("signIn.person"), cell: (a) => (a.person ? <Link to={`/people/${a.person.id}`} className="block rounded-xs hover:underline"><PersonCell person={a.person} sub={names.app(a.app)} /></Link> : <TwoLine title={t("signIn.unknownPerson")} sub={t("signIn.unknownPersonHint")} />) },
          { key: "result", header: t("signIn.result"), cell: (a) => <Badge tone={TONE[a.result]}>{t(`signIn.results.${a.result}`)}</Badge> },
          { key: "device", header: t("signIn.device"), secondary: true, cell: (a) => (a.device ? <DeviceCell session={a} /> : <bdi className="text-muted">{a.ip}</bdi>) },
          { key: "time", header: t("audit.time"), secondary: true, cell: (a) => <span className="whitespace-nowrap text-muted">{format.dateTime(a.at)}</span> },
        ]} />
      <Pagination page={Number(params.get("page") ?? 1)} pageSize={SIZE} total={total} onPage={(p) => filter("page", String(p))} summary={(from, to) => t("people.range", { from, to, total })} />
      <p className="mt-16 text-small text-muted">{t("signIn.kept")}</p>
    </>
  );
}
