// Server mode: the meeting's media server (self-hosted LiveKit) receives each participant's media once and sends
// each receiver what it can take. Video is sent in three qualities (simulcast); the server picks one per receiver
// from that receiver's own network, so a weak receiver gets the lower layer while everyone else keeps the higher.
// Each page asks only for the videos it shows, at the size it shows them (want()), and pauses the others.

import {
  ConnectionState, DisconnectReason, Room, RoomEvent, Track, VideoPreset,
  type Participant, type RemoteParticipant, type RemoteTrack, type RemoteTrackPublication,
} from "livekit-client";
import { videoHeadroom } from "./leg";
import { DEFAULT_LIMITS, divide, layers, type Limits, type Watch } from "./limits";
import { SealedMedia } from "./sealed-media";
import { Meter, type LegStats } from "./stats";
import { kindOf, type Measured, type Source, type Transport, type TransportEvents } from "./transport";

const toSource: Partial<Record<Track.Source, Source>> = {
  [Track.Source.Microphone]: "mic",
  [Track.Source.Camera]: "cam",
  [Track.Source.ScreenShare]: "screen",
  [Track.Source.ScreenShareAudio]: "screenAudio",
};
const fromSource: Record<Source, Track.Source> = {
  mic: Track.Source.Microphone,
  cam: Track.Source.Camera,
  screen: Track.Source.ScreenShare,
  screenAudio: Track.Source.ScreenShareAudio,
};

export interface SfuOptions {
  url: string;
  token: string;
  /** Encrypt end to end; keys come through mediaKey(). */
  sealed?: boolean;
  limits?: Limits;
}

export class Sfu implements Transport {
  readonly mode = "sfu" as const;
  readonly room: Room;
  private sealed?: SealedMedia;
  private local = new Map<Source, MediaStreamTrack | null>();
  private publishing = new Map<Source, MediaStreamTrack>();
  private meter = new Meter();
  private reconnects = 0;
  private downTimer?: ReturnType<typeof setTimeout>;
  private closed = false;
  private limits: Limits;
  private quality: Watch = "auto";
  /** The size each video is shown at ("peer/source"); null: not on the page now. */
  private shown = new Map<string, { width: number; height: number } | null>();
  private ready: Promise<void>;

  constructor(private o: SfuOptions, private ev: TransportEvents) {
    if (o.sealed) this.sealed = new SealedMedia();
    this.limits = o.limits ?? DEFAULT_LIMITS;
    this.room = new Room({
      adaptiveStream: false, // want() decides, from the tiles the page shows
      dynacast: true, // layers nobody receives are not encoded
      // LiveKit's own policy waits up to 7 s between attempts: measured, media came back 8.8 s after an 8 s outage
      // ended. Trying every second for a minute brings people back as soon as their network does.
      reconnectPolicy: { nextRetryDelayInMs: (c) => (c.elapsedMs > 60_000 ? null : c.retryCount === 0 ? 0 : 1000) },
      e2ee: this.sealed?.options,
      publishDefaults: {
        simulcast: true,
        degradationPreference: "balanced",
        screenShareEncoding: { maxBitrate: Math.min(3000, divide(this.limits.maxUploadKbps, true).screen) * 1000, maxFramerate: this.limits.screenFps },
        red: !o.sealed, // redundant audio; not combined with encryption
        dtx: true,
      },
    });
    const r = this.room;
    r.on(RoomEvent.TrackSubscribed, (track: RemoteTrack, pub: RemoteTrackPublication, p: RemoteParticipant) => {
      const s = toSource[pub.source];
      // In an encrypted meeting everyone's page encrypts: a track the server calls unencrypted isn't from them.
      if (o.sealed && !pub.isEncrypted) return pub.setSubscribed(false);
      if (s) {
        this.apply(p.identity, s);
        this.ev.track(p.identity, s, track.mediaStreamTrack);
      }
    });
    r.on(RoomEvent.TrackUnsubscribed, (_t: RemoteTrack, pub: RemoteTrackPublication, p: RemoteParticipant) => {
      const s = toSource[pub.source];
      if (s) this.ev.track(p.identity, s, null);
    });
    r.on(RoomEvent.ActiveSpeakersChanged, (speakers: Participant[]) => {
      const levels: Record<string, number> = {};
      for (const p of r.remoteParticipants.values()) levels[p.identity] = 0;
      for (const p of speakers) if (p.identity !== r.localParticipant.identity) levels[p.identity] = p.audioLevel || 0.5;
      this.ev.speaking(levels);
    });
    // Allowed to send something again (a microphone a host asked for): what was refused before goes now.
    r.on(RoomEvent.ParticipantPermissionsChanged, (_before, p: Participant) => {
      if (p === r.localParticipant) for (const [s, t] of this.local) if (t && this.publishing.get(s) !== t) void this.publish(s, t).catch(() => {});
    });
    r.on(RoomEvent.Reconnecting, () => {
      this.reconnects++;
      // Still reconnecting after 3 s: tell Meet, which checks the server itself rather than trusting one page.
      clearTimeout(this.downTimer);
      this.downTimer = setTimeout(() => this.ev.serverDown(), 3000);
    });
    r.on(RoomEvent.Reconnected, () => clearTimeout(this.downTimer));
    r.on(RoomEvent.Disconnected, (reason?: DisconnectReason) => {
      clearTimeout(this.downTimer);
      if (this.closed) return;
      // The server ended the room or removed this participant: Meet's own connection says why. Anything else is a
      // connection that could not be restored.
      this.ev.failed(reason === DisconnectReason.ROOM_DELETED || reason === DisconnectReason.PARTICIPANT_REMOVED ? "server_closed" : "server_lost");
    });
    this.ready = (o.sealed ? r.setE2EEEnabled(true) : Promise.resolve()).then(() => r.connect(o.url, o.token, { autoSubscribe: true })).then(async () => {
      // What the rules keep from being sent does not end the rest.
      for (const [s, t] of this.local) if (t) await this.publish(s, t).catch(() => {});
    }).catch((e: unknown) => {
      if (!this.closed) {
        this.ev.failed("server_unreachable");
        this.ev.serverDown();
      }
      throw e;
    });
    this.ready.catch(() => {});
  }

  /** The key of one participant, or of this page. */
  mediaKey(peer: string, raw: Uint8Array, index: number) {
    this.sealed?.set(peer, raw, index);
  }

  setPeers() {
    // The server knows who is in the room.
  }

  private async publish(source: Source, track: MediaStreamTrack) {
    const lp = this.room.localParticipant;
    const old = this.publishing.get(source);
    if (old === track) return;
    if (old) await lp.unpublishTrack(old, false);
    this.publishing.set(source, track);
    try {
      if (source !== "cam") await lp.publishTrack(track, { source: fromSource[source], simulcast: false });
      else {
        // LiveKit's own 360p layer is 450 kbit/s at 20 fps: measured with a camera-like picture, its encoder then
        // dropped to 9–14 fps. These match what direct mode gives the same sizes (videoHeadroom), at full rate.
        const sizes = this.sizes(track);
        const top = sizes.pop()!;
        await lp.publishTrack(track, { source: fromSource.cam, simulcast: sizes.length > 0,
          videoSimulcastLayers: sizes.map((l) => new VideoPreset(Math.round(l.height * 16 / 9), l.height, l.kbps * 1000, l.height < 360 ? 15 : 30)),
          videoEncoding: { maxBitrate: top.kbps * 1000, maxFramerate: 30 } });
      }
    } catch (e) {
      if (this.publishing.get(source) === track) this.publishing.delete(source);
      throw e;
    }
    if (source === "screen") await this.share();
  }

  private sizes(track: MediaStreamTrack) {
    const h = track.getSettings().height ?? 720;
    return layers(divide(this.limits.maxUploadKbps, !!this.publishing.get("screen")).camera, h, videoHeadroom(h, false) / 1000, this.limits.simulcast);
  }

  /** The camera gives way while a screen is shared beside it, and gets its share back after. */
  private async share() {
    const cam = this.publishing.get("cam");
    const sender = this.room.localParticipant.getTrackPublication(Track.Source.Camera)?.track?.sender;
    if (!cam || !sender) return;
    const p = sender.getParameters();
    const sizes = this.sizes(cam);
    const n = p.encodings?.length ?? 0;
    // The number of sizes stays what it was published with: the largest ones give way.
    p.encodings?.forEach((e, i) => { e.maxBitrate = Math.max(100, sizes[i + Math.max(0, sizes.length - n)]?.kbps ?? 100) * 1000; });
    await sender.setParameters(p).catch(() => {});
  }

  async setLocal(source: Source, track: MediaStreamTrack | null) {
    this.local.set(source, track);
    if (this.room.state !== ConnectionState.Connected) return; // published once connected
    if (track) {
      await this.publish(source, track);
    } else {
      const old = this.publishing.get(source);
      this.publishing.delete(source);
      if (old) await this.room.localParticipant.unpublishTrack(old, false);
      if (source === "screen") await this.share();
    }
  }

  signal() {}

  want(peer: string, source: Source, size: { width: number; height: number } | null) {
    this.shown.set(`${peer}/${source}`, size);
    this.apply(peer, source);
  }

  watch(w: Watch) {
    this.quality = w;
    for (const p of this.room.remoteParticipants.values()) for (const s of ["cam", "screen"] as const) this.apply(p.identity, s);
  }

  private apply(peer: string, source: Source) {
    const pub = this.room.remoteParticipants.get(peer)?.getTrackPublication(fromSource[source]);
    if (!pub || kindOf(source) !== "video") return;
    const size = this.shown.get(`${peer}/${source}`);
    if (this.quality === "off" || size === null) return pub.setEnabled(false);
    pub.setEnabled(true);
    const r = devicePixelRatio;
    const w = size ? size.width * r : 1920, h = size ? size.height * r : 1080;
    // A shared screen keeps its size: it is there to be read.
    const by = this.quality === "standard" && source === "cam" ? Math.min(1, 640 / w, 360 / h) : 1;
    pub.setVideoDimensions({ width: Math.round(w * by), height: Math.round(h * by) });
  }

  async measure(): Promise<Measured> {
    // The statistics of every track this page sends and receives, which share the connections to the server.
    const merged = new Map<string, RTCStats>();
    const tracks = [
      ...[...this.room.localParticipant.trackPublications.values()].map((p) => p.track),
      ...[...this.room.remoteParticipants.values()].flatMap((p) => [...p.trackPublications.values()].map((x) => x.track)),
    ];
    await Promise.all(tracks.map(async (t) => {
      const r = await t?.getRTCStatsReport().catch(() => undefined);
      r?.forEach((s) => merged.set(s.id, s));
    }));
    const source = {
      connectionState: this.room.state === ConnectionState.Connected ? "connected" : "disconnected",
      getStats: async () => merged as unknown as RTCStatsReport,
    } as unknown as RTCPeerConnection;
    const legs: Record<string, LegStats> = { server: await this.meter.read(source) };
    return { legs, serverMode: true, reconnects: this.reconnects };
  }

  close() {
    this.closed = true;
    clearTimeout(this.downTimer);
    void this.room.disconnect(false).finally(() => this.sealed?.close());
  }
}
