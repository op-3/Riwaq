// Says whether two images hold the same files, but for the ones named: scripts/same-image.mjs IMAGE IMAGE [PATH…]
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";

const [a, b, ...but] = process.argv.slice(2);
function files(image) {
  const id = spawnSync("docker", ["create", image, "x"], { encoding: "utf8" }).stdout.trim();
  if (!id) throw new Error(`no image ${image}`);
  const tar = spawnSync("docker", ["export", id], { maxBuffer: 2 ** 31 - 1 }).stdout;
  spawnSync("docker", ["rm", id]);
  const out = new Map();
  let long = "";
  for (let at = 0; at + 512 <= tar.length && tar[at] !== 0;) {
    const text = (from, n) => tar.toString("utf8", at + from, at + from + n).replace(/\0.*$/s, "");
    const size = parseInt(text(124, 12).trim() || "0", 8), kind = String.fromCharCode(tar[at + 156]), body = tar.subarray(at + 512, at + 512 + size);
    if (kind === "L") long = body.toString("utf8").replace(/\0.*$/s, "");
    else if (kind === "x") long = /\d+ path=(.*)\n/.exec(body.toString("utf8"))?.[1] ?? "";
    else {
      const name = long || (text(345, 155) ? `${text(345, 155)}/` : "") + text(0, 100);
      long = "";
      if (kind === "0" || kind === "\0") out.set(name, createHash("sha256").update(body).digest("hex"));
    }
    at += 512 + Math.ceil(size / 512) * 512;
  }
  return out;
}
const x = files(a), y = files(b);
const differ = [...new Set([...x.keys(), ...y.keys()])].filter((n) => x.get(n) !== y.get(n)).sort();
if (x.size === 0 || differ.join() !== [...but].sort().join()) {
  console.error(`${a} and ${b} differ in ${differ.length} files: ${differ.slice(0, 20).join(", ")}`);
  process.exit(1);
}
console.log(`${a} and ${b}: ${x.size} files, ${differ.length ? `only ${differ.join(", ")} differs` : "all the same"}`);
