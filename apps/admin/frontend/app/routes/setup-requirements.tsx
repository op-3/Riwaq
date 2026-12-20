import { useNavigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Button, Icon, cx } from "@riwaq/ui";
import { Panel, StepActions, StepTitle } from "../components/setup-parts";
import { next, verdicts } from "../lib/setup";
import { useSetupState } from "./setup-shell";

const ICON = { ok: ["circle-check", "text-ok"], bad: ["circle-x", "text-bad"], unknown: ["circle-help", "text-muted"] } as const;

export default function Requirements() {
  const { t, format } = useI18n();
  const navigate = useNavigate();
  const { requirements: r } = useSetupState();
  const v = verdicts(r);
  const ports = r.ports.length ? r.ports.map((p) => p.port).join(", ") : "80, 443";
  const rows: [keyof typeof v, string, string][] = [
    ["os", t("setup.req.os"), r.os ? (r.arch ? `${r.os}, ${r.arch}` : r.os) : t("setup.req.notMeasured")],
    ["cpus", t("setup.req.cpus"), r.cpus ? t("setup.req.cores", { n: format.number(r.cpus), min: format.number(r.minimum.cpus) }) : t("setup.req.notMeasured")],
    ["memory", t("setup.req.memory"), r.memoryBytes ? t("setup.req.needs", { have: format.bytes(r.memoryBytes), min: format.bytes(r.minimum.memoryBytes) }) : t("setup.req.notMeasured")],
    ["disk", t("setup.req.disk"), r.diskFreeBytes ? t("setup.req.free", { have: format.bytes(r.diskFreeBytes), min: format.bytes(r.minimum.diskBytes) }) : t("setup.req.notMeasured")],
    ["ports", t("setup.req.ports", { ports }), v.ports === "unknown" ? t("setup.req.notMeasured") : v.ports === "ok" ? t("setup.req.portsFree") : t("setup.req.portsUsed")],
    ["agent", t("setup.req.agent"), t(`setup.req.agentState.${r.agent}`)],
  ];
  const bad = Object.values(v).filter((x) => x === "bad").length;
  const unknown = Object.values(v).filter((x) => x === "unknown").length;
  return (
    <>
      <StepTitle title={bad ? t("setup.req.notReady") : t("setup.req.ready")} sub={bad ? t("setup.req.notReadyHint") : unknown ? t("setup.req.unmeasured") : t("setup.req.readyHint")} />
      <Panel className="py-8 md:py-12">
        <ul>
          {rows.map(([key, label, value]) => {
            const [icon, tone] = ICON[v[key]];
            return (
              <li key={key} className="flex items-center gap-12 border-b border-line py-16 last:border-b-0">
                <Icon name={icon} size={20} className={tone} />
                <span className="flex-1 text-body font-medium">{label}</span>
                <span className={cx("text-small text-end", v[key] === "bad" ? "text-bad" : "text-muted")}><bdi>{value}</bdi></span>
              </li>
            );
          })}
        </ul>
      </Panel>
      {r.checkedAt && <p className="mt-12 text-caption text-muted">{t("setup.req.checked", { when: format.dateTime(r.checkedAt) })}</p>}
      <StepActions back="/setup">
        <Button disabled={bad > 0} onClick={() => navigate(next("requirements"))}>{t("setup.continue")}</Button>
      </StepActions>
    </>
  );
}
