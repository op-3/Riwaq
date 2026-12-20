import { Link, useSearchParams } from "react-router";
import { useI18n } from "@riwaq/i18n";
import noResults from "@riwaq/assets/illustrations/no-results.svg";
import { Avatar, Button, Card, StateMessage, TwoLine } from "@riwaq/ui";
import { SecurityTop } from "../components/security-parts";
import { useActionName } from "../lib/action-name";
import { api, download, type AuditEvent } from "../lib/api";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/security-history";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  const q = new URL(request.url).searchParams;
  return api.get<{ items: AuditEvent[]; nextCursor: string | null }>("/audit", { group: "security", outcome: "ok", cursor: q.get("cursor"), pageSize: 50 }, request.signal);
}

/** The changes to how this installation is protected: a view of the audit log, which holds the details of each. */
export default function SecurityHistory({ loaderData: { items, nextCursor } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const action = useActionName();
  const [params, setParams] = useSearchParams();
  const { busy, run } = useAction();
  const section = (a: string) => { const key = `security.sections.${a.split(".")[0]}`, text = t(key); return text === key ? "" : text; };

  return (
    <>
      <title>{`${t("security.history")} · Riwaq Admin`}</title>
      <SecurityTop actions={<Button kind="secondary" icon="download" loading={busy} onClick={() => run(() => download("/audit/export", { group: "security", outcome: "ok" }), t("audit.exported"))}>{t("audit.export")}</Button>} />
      {items.length === 0 ? <StateMessage art={noResults} title={t("security.noChanges")} /> : (
        <Card>
          <ul className="flex flex-col gap-18">
            {items.map((e) => (
              <li key={e.id} className="flex items-center justify-between gap-12">
                <TwoLine lead={<Avatar name={e.actorName} size={38} />}
                  title={<Link to={`/audit?action=${e.action}`} className="hover:underline">{action(e.action)}{e.resourceName && <>: <bdi>{e.resourceName}</bdi></>}</Link>}
                  sub={<bdi>{[section(e.action), e.actorName].filter(Boolean).join(" · ")}</bdi>} />
                <time dateTime={e.at} className="shrink-0 text-small text-muted">{format.when(e.at)}</time>
              </li>
            ))}
          </ul>
        </Card>
      )}
      <div className="mt-16 flex flex-wrap items-center justify-between gap-12 text-small text-muted">
        <p>{t("security.historyAbout")}</p>
        <div className="flex gap-8">
          {params.has("cursor") && <Button kind="secondary" onClick={() => setParams({})}>{t("audit.newest")}</Button>}
          {nextCursor && <Button kind="secondary" onClick={() => setParams({ cursor: nextCursor })}>{t("audit.older")}</Button>}
        </div>
      </div>
    </>
  );
}
