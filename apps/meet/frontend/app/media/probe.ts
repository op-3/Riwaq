// The connection check: round trip, download and upload between this browser and Meet, measured with real
// transfers (live.Probe on the server). Upload decides whether this device may host others in host-device mode;
// the pre-join page shows all three. A figure that could not be measured is undefined, never guessed.

export interface Probed {
  rttMs?: number;
  downKbps?: number;
  upKbps?: number;
}

const MAX = 8 << 20; // the server's limit (live.ProbeMax)
const kbps = (bytes: number, ms: number) => (ms > 0 ? Math.round((bytes * 8) / ms) : undefined);

export async function probe(url: string, signal?: AbortSignal): Promise<Probed> {
  const out: Probed = {};
  try {
    const rtts: number[] = [];
    for (let i = 0; i < 3; i++) {
      const t = performance.now();
      await (await fetch(`${url}?bytes=0`, { cache: "no-store", signal })).arrayBuffer();
      rtts.push(performance.now() - t);
    }
    out.rttMs = Math.round(Math.min(...rtts));
    // Each transfer is sized from the rate the last one measured, to last about half a second, so a slow link is
    // never filled for long; the first is small. A transfer under 300 ms is too short to trust, and is redone larger.
    const size = (rate: number | undefined, n: number) =>
      Math.min(MAX, Math.max(n * 2, rate ? Math.round((rate * 1000 * 0.5) / 8) : n * 4));
    for (let n = 32 << 10, i = 0; i < 4; i++) {
      const t = performance.now();
      const res = await fetch(`${url}?bytes=${n}`, { cache: "no-store", signal });
      if (!res.ok) break; // an error's body is not a measurement
      const b = await res.arrayBuffer();
      const ms = performance.now() - t - (out.rttMs ?? 0);
      out.downKbps = kbps(b.byteLength, ms);
      if (ms > 300 || n >= MAX) break;
      n = size(out.downKbps, n);
    }
    const body = new Uint8Array(MAX);
    crypto.getRandomValues(body.subarray(0, 65536)); // compressible bodies would measure the wrong thing
    for (let off = 65536; off < body.length; off += 65536) body.copyWithin(off, 0, 65536);
    for (let n = 32 << 10, i = 0; i < 4; i++) {
      const res = await fetch(url, { method: "POST", headers: { "X-Riwaq-Request": "1" }, body: body.subarray(0, n), cache: "no-store", signal });
      if (!res.ok) break;
      const r = (await res.json()) as { bytes: number; ms: number };
      out.upKbps = kbps(r.bytes, r.ms);
      if (r.ms > 300 || n >= MAX) break;
      n = size(out.upKbps, n);
    }
  } catch {
    /* what was measured so far stands */
  }
  return out;
}
