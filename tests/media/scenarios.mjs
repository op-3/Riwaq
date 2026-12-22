// The media harness's scenarios. A network is [nat, up, down, rtt, jitter, loss] (see router/net.sh); slots r1–r8
// sit behind routers, u1–u2 have public addresses. Room settings go to mediabench (mode, allowed, directMax, hostMax).
const good = ["cone", "20mbit", "50mbit", "40ms", "2ms", "0"];
const home = ["cone", "10mbit", "40mbit", "60ms", "5ms", "0"];
const weakDown = ["cone", "10mbit", "700kbit", "60ms", "5ms", "0"];
const weakUp = ["cone", "400kbit", "40mbit", "60ms", "5ms", "0"];
const far = ["cone", "10mbit", "40mbit", "300ms", "30ms", "0"];
const lossy = ["cone", "10mbit", "40mbit", "80ms", "10ms", "3%"];
const cgnat = ["symmetric", "10mbit", "40mbit", "60ms", "5ms", "0"];
const firewall = ["udpblock", "10mbit", "40mbit", "60ms", "5ms", "0"];
const down = ["down", "0", "0", "0", "0", "0"];

const people = (n, net = good, from = 1) => Array.from({ length: n }, (_, i) => ({ slot: `r${from + i}`, net }));

export const scenarios = {
  "direct-2": { about: "Two people, good networks: direct", seconds: 45, people: people(2) },
  "direct-2-cgnat": { about: "Two people behind carrier-grade (symmetric) NAT: direct mode through the relay", seconds: 45, people: people(2, cgnat) },
  "direct-2-udpblock": { about: "One person behind a firewall that drops UDP: relay over TCP", seconds: 45, people: [{ slot: "r1", net: firewall }, { slot: "r2", net: good }] },
  "direct-2-weak-receiver": { about: "Two people, one with 700 kbit/s download", seconds: 50, people: [{ slot: "r1", net: good }, { slot: "r2", net: weakDown }] },
  "direct-2-far": { about: "Two people, 300 ms round trip with 30 ms jitter", seconds: 45, people: people(2, far) },
  "direct-2-loss": { about: "Two people, 3% loss each way", seconds: 45, people: people(2, lossy) },
  "direct-2-rebind": { about: "Direct: one person's public address changes at 20 s", seconds: 60, people: people(2), events: [{ at: 20, slot: "r1", rebind: true }] },
  "direct-2-dropout": { about: "Direct: one person's network is gone 20–28 s", seconds: 60, people: people(2), events: [{ at: 20, slot: "r2", net: down }, { at: 28, slot: "r2", net: good }] },
  "auto-3": { about: "Automatic: two talk directly, a third joins, the meeting moves to the server", seconds: 60, people: people(3), stagger: 12 },
  "auto-2-recording": { about: "Automatic: two talk directly, recording starts at 20 s, the meeting moves to the server", seconds: 50, people: people(2), events: [{ at: 20, needs: "recording=1" }] },
  "sfu-4": { about: "Server: four people, good networks", seconds: 50, room: { mode: "sfu" }, people: people(4) },
  "sfu-6": { about: "Server: six people, home networks", seconds: 60, room: { mode: "sfu" }, people: people(6, home) },
  "sfu-4-weak-receiver": { about: "Server: four people, one with 700 kbit/s download", seconds: 60, room: { mode: "sfu" }, people: [...people(3), { slot: "r4", net: weakDown }] },
  "sfu-4-weak-sender": { about: "Server: four people, one with 400 kbit/s upload", seconds: 60, room: { mode: "sfu" }, people: [...people(3), { slot: "r4", net: weakUp }] },
  "sfu-4-mixed": { about: "Server: CGNAT, UDP blocked, far and lossy participants", seconds: 60, room: { mode: "sfu" }, people: [{ slot: "r1", net: cgnat }, { slot: "r2", net: firewall }, { slot: "r3", net: far }, { slot: "r4", net: lossy }] },
  "sfu-4-rebind": { about: "Server: one person's address changes at 25 s", seconds: 60, room: { mode: "sfu" }, people: people(4), events: [{ at: 25, slot: "r2", rebind: true }] },
  "sfu-4-dropout": { about: "Server: one person's network is gone 25–33 s", seconds: 60, room: { mode: "sfu" }, people: people(4), events: [{ at: 25, slot: "r2", net: down }, { at: 33, slot: "r2", net: good }] },
  "sfu-server-failure": { about: "Server mode, the media server stops at 25 s; host-device mode allowed as the fallback", seconds: 70, room: { allowed: "direct,host,sfu" }, people: [{ slot: "u1" }, ...people(3)], events: [{ at: 25, livekit: "stop" }] },
  "servers-failure": { about: "Two media servers, the one with the meeting stops at 25 s", seconds: 70, room: { mode: "sfu", allowed: "sfu" }, people: people(4), events: [{ at: 20, look: true }, { at: 25, livekit: "stop" }, { at: 60, look: true }] },
  "servers-maintenance": { about: "Two media servers, the one with the meeting goes into maintenance at 25 s", seconds: 60, room: { mode: "sfu", allowed: "sfu" }, people: people(4), events: [{ at: 25, server: "local", to: "maintenance" }, { at: 50, look: true }] },
  "servers-drain": { about: "Two media servers, the one with the meeting is drained at 25 s; the meeting stays", seconds: 60, room: { mode: "sfu", allowed: "sfu" }, people: people(4), events: [{ at: 25, server: "local", to: "draining" }, { at: 50, look: true }] },
  "host-4": { about: "Host device: four people, no server allowed, one with a public address hosts", seconds: 60, room: { allowed: "direct,host" }, people: [{ slot: "u1" }, ...people(3)] },
  "host-5": { about: "Host device: five people", seconds: 60, room: { allowed: "direct,host" }, people: [{ slot: "u1" }, ...people(4)] },
  "host-4-weak-receiver": { about: "Host device: four people, one with 700 kbit/s download", seconds: 60, room: { allowed: "direct,host" }, people: [{ slot: "u1" }, ...people(2), { slot: "r3", net: weakDown }] },
  "host-failure": { about: "Host device: the host's browser dies at 30 s; another device takes over", seconds: 70, room: { allowed: "direct,host", grace: "10" }, people: [{ slot: "u1" }, ...people(3)], events: [{ at: 30, kill: "u1" }] },
  "direct-2-screen": { about: "Direct: one person shares a screen as well as the camera", seconds: 50, people: [{ slot: "r1", net: home, page: "screen=1" }, { slot: "r2", net: home }] },
  "sfu-4-screen": { about: "Server: one person shares a screen, four people on home networks", seconds: 60, room: { mode: "sfu" }, people: [{ slot: "r1", net: home, page: "screen=1" }, ...people(3, home, 2)] },
  "host-4-screen": { about: "Host device: a member shares a screen", seconds: 60, room: { allowed: "direct,host" }, people: [{ slot: "u1" }, { slot: "r1", net: home, page: "screen=1" }, ...people(2, home, 2)] },
  "record-3-screen": { about: "Recording: three people, one shares a screen; recording asked at 10 s, stopped at 80 s (Egress takes a while to start)", seconds: 90, people: [{ slot: "r1", net: home, page: "screen=1" }, ...people(2, home, 2)], events: [{ at: 10, record: "start" }, { at: 80, record: "stop" }] },
  "direct-firefox": { about: "Direct: Chromium and Firefox", seconds: 45, people: [{ slot: "r1", net: good }, { slot: "r2", net: good, browser: "firefox" }] },
  "sfu-firefox": { about: "Server: two Chromium and one Firefox", seconds: 50, room: { mode: "sfu" }, people: [...people(2), { slot: "r3", net: good, browser: "firefox" }] },
};
