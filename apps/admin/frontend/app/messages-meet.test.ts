import { readFileSync, readdirSync } from "node:fs";
import { expect, it } from "vitest";
import { messages } from "./messages";

const has = (key: string) => key.split(".").reduce<unknown>((n, k) => (n as Record<string, unknown> | undefined)?.[k], messages.en) !== undefined;
const files = [...readdirSync("app/routes").filter((f) => f.startsWith("meet")).map((f) => `app/routes/${f}`), ...["meet", "watch", "server"].map((f) => `app/components/${f}-parts.tsx`)];

it("has a text for every name Meet's pages use", () => {
  const used = files.flatMap((f) => [...readFileSync(f, "utf8").matchAll(/"(meet\.[A-Za-z0-9_.]+)"/g)].map((m) => m[1]!));
  expect(used.length).toBeGreaterThan(300);
  expect(used.filter((k) => !has(k))).toEqual([]);
});

// Names built from what Meet answers.
it.each([
  ["meet.modes.", "auto direct host sfu none"], ["meet.causes.", "local remote device server relay away"], ["meet.service.", "ready down off set"],
  ["meet.serverStates.", "healthy busy full down unknown draining maintenance disabled"], ["meet.se.", "down up moved drained state_active state_draining state_maintenance state_disabled"],
  ["meet.ev.", "started returned lost server_lost admitted feature_share feature_recording feature_captions feature_breakout watch_started watch_ended"],
  ["meet.n.fail_", "unreachable timeout certificate credentials_refused server_error invalid"], ["meet.s.test_", "key_refused server_error timeout unreachable"],
  ["meet.s.", ["draining", "maintenance", "disabled", "remove"].flatMap((a) => [`${a}Title`, `${a}Ask`, `${a}Do`, `did_${a}`]).join(" ")],
  ["meet.s.bad_", "name url apiUrl apiKey apiSecret maxPeople metricsUrl priority"], ["meet.ends.", "empty ended ended_by_host ended_by_admin time_limit cancelled restart stopped breakout_closed"],
  ["meet.r.why_", "empty interrupted partial limit_reached recorder_failed recorder_unavailable server_gone server_cant_record file_missing waiting_for_drive quota_exceeded deleted retention"],
  ["meet.c.state_", "off no_model starting ready failing"], ["meet.c.stateHint_", "off no_model starting ready failing"], ["meet.c.model_", "absent downloading verifying installed failed unverified outdated"], ["meet.c.set_", "msa najdi gulf emirati english"],
  ["meet.sup.state_", "requested approved denied cancelled watching ended"], ["meet.rep.", "meetings attendance usage quality infrastructure events f_share f_recording f_captions f_breakout"], ["meet.sections.", "joining guests recording limits encryption captions modes quality network"],
  ["meet.p.", "startWithoutHost guests guestsWait recording recordingLinks reactions captions guestChat guestShare guestRecordings creatorGroups recorderGroups captionsNeed_ready captionsNeed_down captionsNeed_off"],
  ["meet.m.", "organizerChooses hostOnBattery hostMobile simulcast audioFirst noiseReduction backgroundsBlur directHint directNote hostHint hostNote sfuHint sfuNote"],
])("has a text for each of %s", (prefix, names) => {
  expect(names.split(" ").filter((n) => !has(prefix + n))).toEqual([]);
});
