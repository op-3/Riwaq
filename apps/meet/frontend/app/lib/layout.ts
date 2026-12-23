// Which people are on the stage, how large, and in what order. Only decided here; components/stage.tsx draws it.

export type Layout = "auto" | "grid" | "speaker";
export const TILES = [9, 16, 25, 49] as const;

export interface Person { id: string; self?: boolean; video: boolean }

export interface Arrangement {
  /** Shown large; none: everyone has the same size, or a shared screen is the large one. */
  main?: string;
  /** One's own picture, small in the corner of the large one. */
  inset?: string;
  /** Everyone else on this page of people, in order. */
  rest: string[];
  /** Where they go beside the large one: below it, or at its side. */
  side: "below" | "beside";
  page: number;
  pages: number;
}

export function arrange(people: Person[], o: {
  layout: Layout; perPage: number; page: number; presenting: boolean; pinned?: string; spotlight?: string; speaker?: string; hideSelf?: boolean;
}): Arrangement {
  const others = people.filter((p) => !p.self);
  // Alone, one's own picture is all there is to show, hidden or not.
  const self = people.find((p) => p.self && (!o.hideSelf || others.length === 0 || o.spotlight === p.id));
  // People with their camera on come first; otherwise everyone keeps their place.
  const sorted = [...others.filter((p) => p.video), ...others.filter((p) => !p.video)];
  const has = (id?: string) => (id && people.some((p) => p.id === id) ? id : undefined);
  const pinned = has(o.pinned), spotlight = has(o.spotlight);
  const all = (size: number, without?: string, first?: string) => {
    const list = sorted.filter((p) => p.id !== without && p.id !== first).map((p) => p.id);
    if (first && first !== without) list.unshift(first);
    // One's own picture is always on the first page.
    if (self && self.id !== without && self.id !== first) list.splice(Math.min(list.length, size - 1), 0, self.id);
    return list;
  };
  const paged = (list: string[], size: number) => {
    const pages = Math.max(1, Math.ceil(list.length / size)), page = Math.min(Math.max(0, o.page), pages - 1);
    return { rest: list.slice(page * size, (page + 1) * size), page, pages };
  };

  if (o.presenting) return { main: undefined, side: "beside", ...paged(all(o.perPage, undefined, pinned ?? spotlight), o.perPage) };
  if (pinned) return { main: pinned, side: "beside", ...paged(all(o.perPage, pinned), o.perPage) };
  if (spotlight) return { main: spotlight, inset: self && self.id !== spotlight ? self.id : undefined, side: "below", rest: [], page: 0, pages: 1 };
  if (o.layout === "speaker" && others.length > 0) {
    const main = others.find((p) => p.id === o.speaker)?.id ?? sorted[0]!.id;
    const size = Math.min(o.perPage, 6);
    return { main, side: "below", ...paged(all(size, main), size) };
  }
  if (o.layout === "auto" && others.length === 1) return { main: others[0]!.id, inset: self?.id, side: "below", rest: [], page: 0, pages: 1 };
  return { main: undefined, side: "below", ...paged(all(o.perPage), o.perPage) };
}

/** The columns that make 16:9 tiles largest in a space of this shape. */
export function columns(n: number, width: number, height: number, gap = 8): number {
  let best = 1, size = 0;
  for (let c = 1; c <= n; c++) {
    const rows = Math.ceil(n / c);
    const w = Math.min((width - (c - 1) * gap) / c, ((height - (rows - 1) * gap) / rows) * (16 / 9));
    if (w > size + 0.5) { size = w; best = c; }
  }
  return best;
}
