import { useSyncExternalStore } from "react";

/** Whether a media query matches now, kept up to date as the window changes. */
export function useMedia(query: string): boolean {
  return useSyncExternalStore((f) => {
    const m = matchMedia(query);
    m.addEventListener("change", f);
    return () => m.removeEventListener("change", f);
  }, () => matchMedia(query).matches, () => false);
}

/** A phone, or a window as narrow as one: the room keeps five buttons, and its panels open over it. */
export const useCompact = () => useMedia("(max-width: 899px)");
