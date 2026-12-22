// Media through the media server, encrypted end to end by livekit-client's own frame encryption worker. The worker is
// told by the media server which tracks are encrypted and lets frames the server made itself through; here neither is
// taken on trust: every frame must decrypt, or it is dropped, and this page never sends one in clear.

import { BaseKeyProvider, type E2EEOptions } from "livekit-client";

class Keys extends BaseKeyProvider {
  constructor() {
    // A key changes only when a new one is given: no guessing of later keys, and no key given up after bad frames,
    // which a server could send to silence someone.
    super({ sharedKey: false, ratchetWindowSize: 0, failureTolerance: -1 });
  }
  async set(peer: string, raw: Uint8Array, index: number) {
    this.onSetEncryptionKey(await crypto.subtle.importKey("raw", raw as BufferSource, "HKDF", false, ["deriveBits", "deriveKey"]), peer, index);
  }
}

type WorkerMessage = { kind: string; data?: { encrypted?: boolean; enabled?: boolean; local?: boolean } };

/** What may reach the worker: null for a message that would let something through in clear. */
export function guarded(m: WorkerMessage): WorkerMessage | null {
  if (m.kind === "setSifTrailer") return null;
  if (m.kind === "enable" && m.data?.local && !m.data.enabled) return null;
  if (m.data && "encrypted" in m.data) return { ...m, data: { ...m.data, encrypted: true } };
  return m;
}

export class SealedMedia {
  readonly options: E2EEOptions;
  private worker = new Worker(new URL("livekit-client/e2ee-worker", import.meta.url), { type: "module" });
  private keys = new Keys();
  private last: Promise<void> = Promise.resolve();

  constructor() {
    const post = this.worker.postMessage.bind(this.worker) as (m: unknown, t?: Transferable[]) => void;
    this.worker.postMessage = ((m: WorkerMessage, t?: Transferable[]) => {
      const g = guarded(m);
      if (g) post(g, Array.isArray(t) ? t : []);
    }) as Worker["postMessage"];
    this.options = { keyProvider: this.keys, worker: this.worker };
  }

  set(peer: string, raw: Uint8Array, index: number) {
    this.last = this.last.then(() => this.keys.set(peer, raw, index));
  }

  close() {
    this.worker.terminate();
  }
}
