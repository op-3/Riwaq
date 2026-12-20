import { api, type Item } from "./api";

/** A file to upload, with its place inside a chosen or dropped folder ("Reports/2026/a.pdf"), or just its name. */
export type Picked = { file: File; path: string };

/**
 * Makes the folders the files sit in under the target folder, and says where each file goes. A folder whose name is
 * already used gets a free name, so that an upload never mixes with what is there.
 */
export async function placeFiles(picked: Picked[], folderId: string | null, folderName: string | null, spaceId?: string | null) {
  const made = new Map<string, { id: string; name: string }>();
  const folderFor = async (dir: string): Promise<{ id: string | null; name: string | null }> => {
    if (!dir) return { id: folderId, name: folderName };
    const known = made.get(dir);
    if (known) return known;
    const cut = dir.lastIndexOf("/");
    const parent = await folderFor(cut < 0 ? "" : dir.slice(0, cut));
    // At the top of a Shared Drive there is no folder: the drive says where it goes.
    const f = await api.post<Item>("/folders", { parentId: parent.id, spaceId: parent.id ? undefined : spaceId ?? undefined, name: dir.slice(cut + 1), conflict: "rename" });
    const out = { id: f.id, name: f.name };
    made.set(dir, out);
    return out;
  };
  const out: { file: File; folderId: string | null; folderName: string | null; spaceId?: string | null }[] = [];
  for (const p of picked) {
    const cut = p.path.lastIndexOf("/");
    const at = await folderFor(cut < 0 ? "" : p.path.slice(0, cut));
    out.push({ file: p.file, folderId: at.id, folderName: at.name, spaceId });
  }
  return out;
}

/** Files picked with the folder picker carry their path; files picked one by one do not. */
export const fromInput = (files: File[]): Picked[] => files.map((file) => ({ file, path: file.webkitRelativePath || file.name }));

/** Files and folders dropped on the page, read whole, with their paths. */
export async function fromDrop(data: DataTransfer): Promise<Picked[]> {
  const entries = [...data.items].map((i) => i.webkitGetAsEntry?.()).filter((e): e is FileSystemEntry => !!e);
  if (!entries.length) return [...data.files].map((file) => ({ file, path: file.name }));
  const out: Picked[] = [];
  const walk = async (entry: FileSystemEntry, dir: string): Promise<void> => {
    const path = dir ? `${dir}/${entry.name}` : entry.name;
    if (entry.isFile) {
      const file = await new Promise<File>((ok, fail) => (entry as FileSystemFileEntry).file(ok, fail));
      out.push({ file, path });
      return;
    }
    const reader = (entry as FileSystemDirectoryEntry).createReader();
    // A directory is read in batches until one comes back empty.
    for (;;) {
      const batch = await new Promise<FileSystemEntry[]>((ok, fail) => reader.readEntries(ok, fail));
      if (!batch.length) break;
      for (const e of batch) await walk(e, path);
    }
  };
  for (const e of entries) await walk(e, "");
  return out;
}
