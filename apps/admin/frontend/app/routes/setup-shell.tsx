import { Outlet, redirect, useRouteLoaderData } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { SetupFrame } from "../components/setup-parts";
import { setupApi, throughRestarts, type SetupState } from "../lib/setup";
import type { Route } from "./+types/setup-shell";

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  let state: SetupState;
  try {
    state = await throughRestarts(() => setupApi.get<SetupState>("/state", undefined, request.signal), request.signal);
  } catch (e) {
    // Without a session (or once setup is closed) the first page explains what to do.
    if (e instanceof ApiError && (e.status === 401 || e.status === 410)) throw redirect("/setup");
    throw e;
  }
  const path = new URL(request.url).pathname;
  if (state.phase === "done") throw redirect("/setup/done");
  // While installing only the progress and the log are open; after a failure the answers can be changed again.
  if (state.phase === "installing" && path !== "/setup/install" && path !== "/setup/log") throw redirect("/setup/install");
  return state;
}

/** The state every step reads; it is loaded again after each saved answer. */
export const useSetupState = () => useRouteLoaderData<typeof clientLoader>("routes/setup-shell")!;

export default function SetupShell({ loaderData }: Route.ComponentProps) {
  return <SetupFrame state={loaderData}><Outlet /></SetupFrame>;
}
