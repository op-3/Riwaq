import { useRouteLoaderData } from "react-router";
import type { Action, Me } from "./api";

export function useMe() {
  return useRouteLoaderData("routes/layout") as Me;
}

/** Decides what to show. The server checks every request again. */
export function useCan() {
  const me = useMe();
  return (area: string, action: Action) => Boolean(me.permissions[area]?.[action]);
}
