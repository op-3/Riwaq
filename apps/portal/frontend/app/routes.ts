import { index, layout, route, type RouteConfig } from "@react-router/dev/routes";

export default [
  layout("routes/layout.tsx", [
    index("routes/home.tsx"),
    route("open/:app", "routes/open.tsx"),
    route("account", "routes/account.tsx"),
  ]),
  route("*", "routes/not-found.tsx"),
] satisfies RouteConfig;
