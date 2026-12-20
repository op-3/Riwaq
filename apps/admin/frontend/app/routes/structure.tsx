import emptyList from "@riwaq/assets/illustrations/empty-list.svg";
import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Badge, Button, cx, Icon, IconButton, IconTile, StateMessage } from "@riwaq/ui";
import { DepartmentForm, OrganizationHeader } from "../components/organization-parts";
import { useNames } from "../components/people-parts";
import type { Department } from "../lib/api";
import { departmentTree, flatten, type Node } from "../lib/departments";
import { useCan } from "../lib/me";
import type { Route } from "./+types/structure";
import { clientLoader as load } from "./departments";

export const clientLoader = (args: Route.ClientLoaderArgs) => load(args as unknown as Parameters<typeof load>[0]);

const ZOOM = [50, 75, 100, 125, 150];

export default function Structure({ loaderData: { organization, departments } }: Route.ComponentProps) {
  const { t } = useI18n();
  const can = useCan();
  const names = useNames();
  const [zoom, setZoom] = useState(2);
  const [open, setOpen] = useState<Department | "add" | null>(null);
  const roots = departmentTree(departments);
  const single = roots.length === 1 ? roots[0] : undefined; // Otherwise the organization itself is the top.
  const columns = single ? single.below : roots;
  const edit = can("organization", "change") ? (d: Department) => setOpen(d) : undefined;
  const add = can("organization", "create") && <Button icon="plus" onClick={() => setOpen("add")}>{t("org.add")}</Button>;

  return (
    <>
      <OrganizationHeader organization={organization} actions={departments.length > 0 && <>
        <IconButton icon="zoom-out" label={t("org.zoomOut")} disabled={zoom === 0} onClick={() => setZoom(zoom - 1)} />
        <IconButton icon="zoom-in" label={t("org.zoomIn")} disabled={zoom === ZOOM.length - 1} onClick={() => setZoom(zoom + 1)} />
        {add}
      </>} />
      {departments.length === 0 ? <div className="rounded-lg bg-surface"><StateMessage art={emptyList} title={t("org.empty")} actions={add}>{t("org.emptyHint")}</StateMessage></div> : (
        <div className="overflow-x-auto pb-16">
          <div className="mx-auto flex w-max flex-col items-center pt-36" style={{ zoom: `${ZOOM[zoom]}%` }}>
            {single ? <Box node={single} dark onOpen={edit} /> : <div className="flex min-h-72 w-200 items-center justify-center rounded-lg bg-ink p-14 text-center text-small font-medium text-on-dark"><bdi>{names.department(organization)}</bdi></div>}
            {columns.length > 0 && <span aria-hidden className="h-36 w-2 bg-line-2" />}
            <ul className="flex items-start">
              {columns.map((n, i) => (
                <li key={n.id} className="relative flex flex-col items-center px-14 pt-32">
                  {columns.length > 1 && <span aria-hidden className={cx("absolute top-0 h-2 bg-line-2", i === 0 ? "start-1/2 end-0" : i === columns.length - 1 ? "start-0 end-1/2" : "inset-x-0")} />}
                  <span aria-hidden className="absolute top-0 h-32 w-2 bg-line-2" />
                  <Box node={n} onOpen={edit} />
                  {n.below.length > 0 && (
                    <>
                      <span aria-hidden className="mb-8 h-24 w-2 bg-line-2" />
                      <ul className="flex w-200 flex-col gap-8">
                        {flatten(n.below).map((b) => (
                          <li key={b.id} style={{ paddingInlineStart: Math.min(b.level - n.level - 1, 3) * 14 }}><Row node={b} onOpen={edit} /></li>
                        ))}
                      </ul>
                    </>
                  )}
                </li>
              ))}
            </ul>
          </div>
        </div>
      )}
      {open && <DepartmentForm department={open === "add" ? undefined : open} departments={departments} onClose={() => setOpen(null)} />}
    </>
  );
}

type Open = ((d: Department) => void) | undefined;

function Box({ node, dark, onOpen }: { node: Node; dark?: boolean; onOpen: Open }) {
  const { t } = useI18n();
  const name = useNames().department(node);
  const look = cx("flex w-200 flex-col items-center rounded-lg p-14 text-center", dark ? "bg-ink text-on-dark" : "bg-surface");
  const inner = (
    <>
      {node.managerName ? <Avatar name={node.managerName} size={40} /> : <IconTile icon="building-2" size={40} />}
      <span className="mt-10 w-full text-small font-medium"><bdi>{name}</bdi></span>
      <span className={cx("mt-6 mb-8 w-full truncate text-caption", dark ? "text-on-dark-muted" : "text-muted")}><bdi>{node.managerName || t("org.noManager")}</bdi></span>
      <Badge tone={dark ? "neutral" : "info"}>{t("groups.people", { count: node.people })}</Badge>
    </>
  );
  return onOpen ? <button type="button" onClick={() => onOpen(node)} className={cx(look, "hover:ring-2 hover:ring-inset hover:ring-lav-deep")}>{inner}</button> : <div className={look}>{inner}</div>;
}

function Row({ node, onOpen }: { node: Node; onOpen: Open }) {
  const { t, format } = useI18n();
  const look = "flex min-h-40 w-full items-center gap-10 rounded-md bg-surface px-12 text-start text-small";
  const inner = (
    <>
      <Icon name="folder" size={16} className="text-muted" />
      <span className="min-w-0 flex-1 truncate"><bdi>{useNames().department(node)}</bdi></span>
      <span className="text-caption text-muted"><span aria-hidden>{format.number(node.people)}</span><span className="sr-only">{t("groups.people", { count: node.people })}</span></span>
    </>
  );
  return onOpen ? <button type="button" onClick={() => onOpen(node)} className={cx(look, "hover:ring-2 hover:ring-inset hover:ring-lav-deep")}>{inner}</button> : <div className={look}>{inner}</div>;
}
