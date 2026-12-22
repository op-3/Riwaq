/** Whether this browser can take part in a meeting encrypted end to end: it must let the page encrypt what WebRTC sends. */
export function canEncrypt(): boolean {
  return typeof window !== "undefined" && !!globalThis.crypto?.subtle &&
    ("RTCRtpScriptTransform" in window || (typeof RTCRtpSender !== "undefined" && "createEncodedStreams" in RTCRtpSender.prototype));
}
