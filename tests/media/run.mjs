// The media harness: real browsers, real WebRTC, Meet's media engine and live rooms, LiveKit and coturn, on a
// network of Docker containers where each participant sits behind a router of its own (NAT, firewall, rate,
// delay, jitter, loss). See README.md.
//
//   node tests/media/run.mjs up                 build and start everything (Docker project riwaq-media)
//   node tests/media/run.mjs list               the scenarios
//   node tests/media/run.mjs run <name|all>     run scenarios; results in $RIWAQ_BENCH_OUT (default .local/media-bench)
//   node tests/media/run.mjs summarize <name,…> measure stored runs again, after a change to summarize.mjs
//   node tests/media/run.mjs down               remove the project, its networks and volumes (nothing else)
import { execFileSync, spawn } from "node:child_process";
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { randomBytes } from "node:crypto";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { scenarios } from "./scenarios.mjs";

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, "../..");
const out = resolve(process.env.RIWAQ_BENCH_OUT ?? join(root, ".local/media-bench"));
const project = "riwaq-media";
const NET = "198.51.100"; // TEST-NET-2: never routed on the real internet
const SERVER = `${NET}.10`, LIVEKIT = `${NET}.11`, RELAY = `${NET}.12`, VALKEY = `${NET}.13`, EGRESS = `${NET}.14`, LIVEKIT2 = `${NET}.15`;
const ROUTED = 8, PUBLIC = 2;
const slots = [...Array.from({ length: ROUTED }, (_, i) => `r${i + 1}`), ...Array.from({ length: PUBLIC }, (_, i) => `u${i + 1}`)];

const sh = (cmd, args, opts = {}) => execFileSync(cmd, args, { stdio: opts.quiet ? "pipe" : "inherit", encoding: "utf8", ...opts });
const compose = (...args) => ["compose", "-p", project, "-f", join(out, "compose.yaml"), ...args];

function secrets() {
  const f = join(out, "secrets.json");
  if (existsSync(f)) return JSON.parse(readFileSync(f, "utf8"));
  const s = { key: "bench", secret: randomBytes(24).toString("hex"), turn: randomBytes(24).toString("hex") };
  writeFileSync(f, JSON.stringify(s));
  return s;
}

function composeFile(s) {
  const node = (ip, more = []) => [
    "port: 7880", "log_level: info",
    "rtc:", "  tcp_port: 7881", "  udp_port: 7882", "  use_external_ip: false", `  node_ip: ${ip}`,
    "  turn_servers:",
    `    - {host: ${RELAY}, port: 3478, protocol: udp, secret: ${s.turn}, ttl: 14400}`,
    `    - {host: ${RELAY}, port: 3478, protocol: tcp, secret: ${s.turn}, ttl: 14400}`,
    "keys:", `  ${s.key}: ${s.secret}`,
    "prometheus_port: 6789",
    ...more,
  ].join("\n");
  // Egress and its media server meet through the same Valkey. The second server is independent, with no Valkey:
  // LiveKit servers that share one become a cluster and place rooms themselves.
  const livekit = node(LIVEKIT, ["redis:", `  address: ${VALKEY}:6379`]), livekit2 = node(LIVEKIT2);
  const egress = [
    `api_key: ${s.key}`, `api_secret: ${s.secret}`, `ws_url: ws://${LIVEKIT}:7880`,
    "redis:", `  address: ${VALKEY}:6379`, "health_port: 8080", "log_level: info",
  ].join("\n");
  const y = [];
  y.push("name: riwaq-media", "networks:", "  internet:", "    ipam: {config: [{subnet: " + NET + ".0/24}]}");
  slots.forEach((slot, i) => { if (slot.startsWith("r")) y.push(`  lan-${slot}:`, `    ipam: {config: [{subnet: 10.231.${i + 1}.0/24}]}`); });
  y.push("services:");
  y.push("  server:", "    build: {context: " + JSON.stringify(root) + ", dockerfile: tests/media/server/Dockerfile}",
    "    image: riwaq-media-server", "    labels: {riwaq.env: test}",
    `    command: ["-listen", ":8086", "-livekit-url", "ws://${LIVEKIT}:7880", "-livekit-api", "http://${LIVEKIT}:7880", "-livekit-metrics", "http://${LIVEKIT}:6789/metrics", "-second", "ws://${LIVEKIT2}:7880,http://${LIVEKIT2}:7880,http://${LIVEKIT2}:6789/metrics", "-key", "${s.key}", "-secret", "${s.secret}", "-turn", "stun:${RELAY}:3478,turn:${RELAY}:3478?transport=udp,turn:${RELAY}:3478?transport=tcp", "-turn-secret", "${s.turn}", "-recordings", "/recordings"]`,
    `    networks: {internet: {ipv4_address: ${SERVER}}}`);
  y.push("  livekit:", "    image: livekit/livekit-server:v1.14.1@sha256:d5156d09b1053fd51a11d4cb568031185813044ea6a93a19363705fa270b1b3c",
    "    labels: {riwaq.env: test}", "    environment:", "      LIVEKIT_CONFIG: |", ...livekit.split("\n").map((l) => "        " + l),
    `    networks: {internet: {ipv4_address: ${LIVEKIT}}}`);
  y.push("  livekit2:", "    image: livekit/livekit-server:v1.14.1@sha256:d5156d09b1053fd51a11d4cb568031185813044ea6a93a19363705fa270b1b3c",
    "    labels: {riwaq.env: test}", "    environment:", "      LIVEKIT_CONFIG: |", ...livekit2.split("\n").map((l) => "        " + l),
    `    networks: {internet: {ipv4_address: ${LIVEKIT2}}}`);
  y.push("  valkey:", "    image: valkey/valkey:9.2.2-alpine", "    labels: {riwaq.env: test}", `    networks: {internet: {ipv4_address: ${VALKEY}}}`);
  // Egress: LiveKit's recorder, writing into a directory the harness reads afterwards.
  y.push("  egress:", "    image: livekit/egress:v1.15.0@sha256:ac244a40268ce1dd1510fbff6eb529609ec68aceff1602343f79be8ca08c355b",
    "    labels: {riwaq.env: test}", "    shm_size: 1gb", "    environment:", "      EGRESS_CONFIG_BODY: |", ...egress.split("\n").map((l) => "        " + l),
    `    volumes: [${JSON.stringify(join(out, "recordings") + ":/recordings")}]`,
    `    networks: {internet: {ipv4_address: ${EGRESS}}}`, "    depends_on: [valkey, livekit]");
  y.push("  relay:", "    image: coturn/coturn:4.19.2-alpine@sha256:974824bdefa8759b7aa4508daf5066fdd9f5411e925055b6132fb2904aecca01",
    "    labels: {riwaq.env: test}",
    `    command: ["-n", "--log-file=stdout", "--listening-ip=${RELAY}", "--relay-ip=${RELAY}", "--external-ip=${RELAY}", "--listening-port=3478", "--min-port=49160", "--max-port=49660", "--use-auth-secret", "--static-auth-secret=${s.turn}", "--realm=riwaq", "--no-tls", "--no-cli", "--no-multicast-peers", "--fingerprint", "--denied-peer-ip=10.0.0.0-10.255.255.255", "--denied-peer-ip=172.16.0.0-172.31.255.255", "--denied-peer-ip=192.168.0.0-192.168.255.255", "--user-quota=24", "--total-quota=1200"]`,
    `    networks: {internet: {ipv4_address: ${RELAY}}}`);
  slots.forEach((slot, i) => {
    const client = ["    image: riwaq-media-client", "    labels: {riwaq.env: test}", "    cap_add: [NET_ADMIN]", "    shm_size: 1gb",
      `    volumes: [${JSON.stringify(join(out, "runs") + ":/out")}, ${JSON.stringify(join(out, "media") + ":/media:ro")}]`,
      `    environment: {FAKE_VIDEO: /media/camera.y4m}`];
    if (slot.startsWith("r")) {
      const lan = `10.231.${i + 1}`, wan = `${NET}.${100 + i + 1}`;
      y.push(`  router-${slot}:`, "    build: {context: " + JSON.stringify(join(here, "router")) + "}", "    image: riwaq-media-router",
        "    labels: {riwaq.env: test}", "    cap_add: [NET_ADMIN]", `    sysctls: {net.ipv4.ip_forward: 1}`,
        `    environment: {WAN_IP: ${wan}, LAN_IP: ${lan}.2, INTERNET: ${NET}.0/24}`,
        `    networks: {internet: {ipv4_address: ${wan}}, lan-${slot}: {ipv4_address: ${lan}.2}}`);
      y.push(`  client-${slot}:`, ...client, `    networks: {lan-${slot}: {ipv4_address: ${lan}.10}}`,
        `    command: ["sh", "-c", "ip route replace default via ${lan}.2 && exec sleep infinity"]`, `    depends_on: [router-${slot}]`);
    } else {
      y.push(`  client-${slot}:`, ...client, `    networks: {internet: {ipv4_address: ${NET}.${200 + i}}}`);
    }
  });
  y.unshift("# Written by tests/media/run.mjs. Test harness only.");
  // The client image is built once from its own directory.
  y.push("  client-image:", "    build: {context: " + JSON.stringify(join(here, "client")) + "}", "    image: riwaq-media-client", "    profiles: [build]");
  return y.join("\n") + "\n";
}

function camera() {
  // A camera-like picture: moving shapes and sensor noise, so that it costs an encoder about what a face does.
  const f = join(out, "media", "camera.y4m");
  if (existsSync(f)) return;
  mkdirSync(join(out, "media"), { recursive: true });
  sh("docker", ["run", "--rm", "--label", "riwaq.env=test", "-v", `${join(out, "media")}:/m`, "alpine:3.25.1", "sh", "-c",
    "apk add --no-cache ffmpeg >/dev/null && ffmpeg -loglevel error -f lavfi -i testsrc2=size=1280x720:rate=30 -vf noise=alls=10:allf=t -t 6 -pix_fmt yuv420p /m/camera.y4m"]);
}

function up() {
  mkdirSync(join(out, "runs"), { recursive: true });
  mkdirSync(join(out, "recordings"), { recursive: true });
  const s = secrets();
  writeFileSync(join(out, "compose.yaml"), composeFile(s));
  camera();
  sh("npx", ["vite", "build", "tests/media/page", "--config", "tests/media/page/vite.config.ts"], { cwd: root, shell: true });
  sh("docker", compose("--profile", "build", "build", "client-image", "server", ...slots.filter((x) => x.startsWith("r")).map((x) => `router-${x}`).slice(0, 1)));
  sh("docker", compose("up", "-d", "--wait", "server", "valkey", "livekit", "livekit2", "egress", "relay", ...slots.map((x) => `client-${x}`)));
}

const net = (slot, n) => sh("docker", compose("exec", "-T", `router-${slot}`, "/net.sh", ...n), { quiet: true });
const resetNet = (slot) => slot.startsWith("r") && net(slot, ["cone", "0", "0", "0", "0", "0"]);

function stats() {
  const lines = sh("docker", ["stats", "--no-stream", "--format", "{{json .}}"], { quiet: true }).trim().split("\n");
  const r = {};
  for (const l of lines) {
    const s = JSON.parse(l);
    if (!s.Name.startsWith(project + "-")) continue;
    r[s.Name.replace(project + "-", "").replace(/-1$/, "")] = { cpu: parseFloat(s.CPUPerc), mem: s.MemUsage.split(" / ")[0], net: s.NetIO };
  }
  return r;
}

// ask calls the bench server from inside its network.
const ask = (path, method = "GET") => JSON.parse(sh("docker", compose("exec", "-T", "client-u1", "node", "-e",
  `fetch("http://${SERVER}:8086${path}",{method:"${method}"}).then(r=>r.text()).then(console.log)`), { quiet: true }));

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function run(name) {
  const sc = scenarios[name];
  if (!sc) throw new Error(`no scenario ${name}`);
  const dir = join(out, "runs", name);
  mkdirSync(dir, { recursive: true });
  const room = `${name}-${Date.now().toString(36)}`;
  console.log(`\n== ${name}: ${sc.about}`);
  for (const p of sc.people) {
    resetNet(p.slot);
    if (p.net) net(p.slot, p.net);
  }
  const params = new URLSearchParams({ room, ...(sc.room ?? {}) });
  const procs = [];
  const started = Date.now();
  sc.people.forEach((p, i) => {
    const u = `http://${SERVER}:8086/?${params}&name=${p.name ?? p.slot}${p.page ? "&" + p.page : ""}`;
    setTimeout(() => {
      procs.push(new Promise((res) => {
        const c = spawn("docker", compose("exec", "-T", `client-${p.slot}`, "node", "/agent/agent.mjs", u, String(sc.seconds - (p.after ?? i * (sc.stagger ?? 2))), `/out/${name}/${p.slot}.jsonl`, p.browser ?? "chromium"), { stdio: "inherit" });
        c.on("exit", res);
      }));
    }, (p.after ?? i * (sc.stagger ?? 2)) * 1000);
  });
  const timeline = [];
  for (const e of sc.events ?? []) {
    setTimeout(() => {
      timeline.push({ at: (Date.now() - started) / 1000, ...e });
      if (e.net) net(e.slot, e.net);
      if (e.rebind) net(e.slot, ["rebind"]);
      if (e.kill) sh("docker", compose("exec", "-T", `client-${e.kill}`, "sh", "-c", "pkill -9 -f '[c]hrom|[f]irefox' || true"), { quiet: true });
      if (e.livekit === "stop") { sh("docker", compose("stop", "-t", "0", "livekit"), { quiet: true }); writeFileSync(join(out, "livekit-stopped"), ""); }
      if (e.livekit === "start") sh("docker", compose("start", "livekit"), { quiet: true });
      if (e.record) sh("docker", compose("exec", "-T", "client-u1", "node", "-e", `fetch("http://${SERVER}:8086/rooms/${room}/record?on=${e.record === "start" ? 1 : 0}",{method:"POST"}).then(async r=>console.log("record ${e.record}", r.status, await r.text()))`));
      if (e.server) timeline.at(-1).servers = ask(`/servers/${e.server}/state?to=${e.to}`, "POST");
      if (e.look) timeline.at(-1).servers = ask("/servers");
      if (e.needs) sh("docker", compose("exec", "-T", "client-u1", "node", "-e", `fetch("http://${SERVER}:8086/rooms/${room}/needs?${e.needs}",{method:"POST"}).then(r=>r.text()).then(console.log)`), { quiet: true });
    }, e.at * 1000);
  }
  const usage = [];
  const sampler = setInterval(() => { try { usage.push({ t: (Date.now() - started) / 1000, ...stats() }); } catch { /* a sample missed */ } }, 3000);
  await sleep(sc.seconds * 1000 + 3000);
  await Promise.all(procs);
  clearInterval(sampler);
  for (const p of sc.people) resetNet(p.slot);
  if (existsSync(join(out, "livekit-stopped"))) {
    sh("docker", compose("start", "livekit"), { quiet: true });
    rmSync(join(out, "livekit-stopped"));
    await sleep(3000);
  }
  if (sc.events?.some((e) => e.server)) for (const id of ["local", "second"]) ask(`/servers/${id}/state?to=active`, "POST");
  const per = {};
  for (const p of sc.people) {
    const f = join(dir, `${p.slot}.jsonl`);
    per[p.slot] = existsSync(f) ? readFileSync(f, "utf8").trim().split("\n").filter(Boolean).map((l) => JSON.parse(l)) : [];
  }
  // started is this machine's clock; the browsers' samples use Docker's, measured within 50 ms of it.
  const result = { name, about: sc.about, room, started, people: sc.people, events: timeline, usage, samples: per };
  if (sc.events?.some((e) => e.record)) result.recording = await recording(room, dir);
  writeFileSync(join(dir, "result.json"), JSON.stringify(result));
  const { summarize } = await import("./summarize.mjs");
  const sum = summarize(result);
  writeFileSync(join(dir, "summary.json"), JSON.stringify(sum, null, 2));
  console.log(JSON.stringify(sum, null, 2));
  return sum;
}

// recording waits for Egress to finish the room's file, then measures it: its streams, length, sound level, and three
// pictures from it to look at.
async function recording(room, dir) {
  const ask = () => sh("docker", compose("exec", "-T", "client-u1", "node", "-e", `fetch("http://${SERVER}:8086/rooms/${room}/record").then(r=>r.text()).then(console.log)`), { quiet: true }).trim();
  let info = {};
  for (let i = 0; i < 60; i++) {
    try { info = JSON.parse(ask()); } catch { info = {}; }
    if (/COMPLETE|FAILED|ABORTED|LIMIT/.test(String(info.status))) break;
    await sleep(2000);
  }
  const file = `${room}.mp4`;
  if (!existsSync(join(out, "recordings", file))) return { egress: info, file: null };
  const probe = sh("docker", ["run", "--rm", "--label", "riwaq.env=test", "-v", `${join(out, "recordings")}:/r:ro`, "-v", `${dir}:/o`, "alpine:3.25.1", "sh", "-c",
    `apk add --no-cache ffmpeg >/dev/null && ffprobe -v error -show_entries format=duration,size:stream=codec_type,codec_name,width,height,duration -of json /r/${file} && ` +
    `ffmpeg -v info -i /r/${file} -af volumedetect -f null - 2>&1 | grep -oE '(mean|max)_volume: [-0-9.]+ dB' > /o/volume.txt; ` +
    `for t in 5 20 35; do ffmpeg -v error -y -ss $t -i /r/${file} -frames:v 1 /o/frame-$t.png; done`], { quiet: true, stdio: ["ignore", "pipe", "pipe"] });
  return { egress: info, file, probe: JSON.parse(probe), volume: readFileSync(join(dir, "volume.txt"), "utf8").trim().split("\n") };
}

const [cmd, arg] = process.argv.slice(2);
if (cmd === "up") up();
else if (cmd === "down") sh("docker", compose("down", "--volumes", "--remove-orphans"));
else if (cmd === "summarize") {
  const { summarize } = await import("./summarize.mjs");
  for (const name of (arg ?? "").split(",").filter(Boolean)) {
    const dir = join(out, "runs", name);
    writeFileSync(join(dir, "summary.json"), JSON.stringify(summarize(JSON.parse(readFileSync(join(dir, "result.json"), "utf8"))), null, 2));
  }
} else if (cmd === "list") for (const [k, v] of Object.entries(scenarios)) console.log(`${k.padEnd(28)} ${v.about}`);
else if (cmd === "run") {
  const names = arg === "all" ? Object.keys(scenarios) : arg.split(",");
  const all = {};
  for (const n of names) all[n] = await run(n);
  writeFileSync(join(out, `summary-${Date.now()}.json`), JSON.stringify(all, null, 2));
} else {
  console.log("usage: node tests/media/run.mjs up | list | run <name|all> | down");
  process.exit(2);
}
