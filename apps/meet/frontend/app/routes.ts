import { index, layout, route, type RouteConfig } from "@react-router/dev/routes";

export default [
  // A meeting's own address: open to people who have not signed in (guests), so outside Meet's pages.
  route(":code", "routes/join.tsx", { id: "join" }),
  route("watch", "routes/watch.tsx"),
  layout("routes/layout.tsx", [
    index("routes/home.tsx"),
    route("upcoming", "routes/upcoming.tsx"),
    route("schedule", "routes/schedule.tsx", { id: "schedule" }),
    route("meetings/:id", "routes/meeting.tsx"),
    route("meetings/:id/edit", "routes/schedule.tsx", { id: "edit" }),
    route("history", "routes/history.tsx"),
    route("history/:session", "routes/session.tsx"),
    route("recordings", "routes/recordings.tsx"),
    route("settings", "routes/settings.tsx"),
    route("*", "routes/not-found.tsx"),
  ]),
] satisfies RouteConfig;
