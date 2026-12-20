import { createContext, useContext } from "react";
import { useRouteLoaderData } from "react-router";
import type { Details, Me } from "./api";

// Kept out of the route modules: React Router builds those apart, and a context defined in one is not the same
// object when another route imports it.

/** The folder the page shows, where new folders and uploads go. Pages that show no folder leave it at My Drive. */
export type Place = { id: string | null; name: string | null; writable: boolean; space?: string | null };
export const PlaceCtx = createContext<(p: Place) => void>(() => {});
export const useSetPlace = () => useContext(PlaceCtx);

export function useMe() {
  return (useRouteLoaderData("routes/layout") as { me: Me }).me;
}

/** Where an item's path starts: the person's My Drive, the Shared Drive it is in, or what was shared with them. */
export function topOf(d: Details | null, me: string, t: (k: string) => string) {
  if (!d || d.space.id === me) return { to: "/my-drive", label: t("nav.myDrive") };
  if (d.space.kind === "shared" && d.space.name) return { to: `/drives/${d.space.id}`, label: d.space.name };
  return { to: "/shared", label: t("nav.shared") };
}
