// Who is speaking, from the audio level the browser reports for each received audio track
// (RTCRtpReceiver.getSynchronizationSources, which costs nothing like a full statistics read).

export class Levels {
  private receivers = new Map<string, RTCRtpReceiver>();
  private timer: ReturnType<typeof setInterval>;

  constructor(report: (levels: Record<string, number>) => void, every = 250) {
    this.timer = setInterval(() => {
      const out: Record<string, number> = {};
      for (const [id, r] of this.receivers) {
        const now = performance.timeOrigin + performance.now();
        const s = r.getSynchronizationSources?.()[0];
        // A level older than a second is silence (the sender stopped).
        out[id] = s && now - s.timestamp < 1000 ? (s.audioLevel ?? 0) : 0;
      }
      if (this.receivers.size) report(out);
    }, every);
  }

  watch(id: string, pc: RTCPeerConnection, track: MediaStreamTrack | null) {
    const r = track && pc.getReceivers().find((x) => x.track === track);
    if (r) this.receivers.set(id, r);
    else this.receivers.delete(id);
  }

  forget(id: string) {
    this.receivers.delete(id);
  }

  stop() {
    clearInterval(this.timer);
  }
}
