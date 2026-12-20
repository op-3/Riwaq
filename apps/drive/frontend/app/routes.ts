import { index, layout, route, type RouteConfig } from "@react-router/dev/routes";

export default [
  // A file's link: open to people who have not signed in, so outside Drive's pages.
  route("l/:token", "routes/link.tsx"),
  layout("routes/layout.tsx", [
    index("routes/home.tsx"),
    route("my-drive", "routes/folder.tsx", { id: "my-drive" }),
    route("folders/:id", "routes/folder.tsx", { id: "folder" }),
    route("shared", "routes/shared.tsx"),
    route("drives", "routes/drives.tsx"),
    route("drives/:id", "routes/drive.tsx", [
      index("routes/drive-files.tsx"),
      route("members", "routes/drive-members.tsx"),
      route("activity", "routes/drive-activity.tsx"),
      route("trash", "routes/trash.tsx", { id: "drive-trash" }),
      route("settings", "routes/drive-settings.tsx"),
    ]),
    route("recent", "routes/recent.tsx"),
    route("starred", "routes/starred.tsx"),
    route("search", "routes/search.tsx"),
    route("trash", "routes/trash.tsx"),
    route("storage", "routes/storage.tsx"),
    route("*", "routes/not-found.tsx"),
  ]),
] satisfies RouteConfig;
