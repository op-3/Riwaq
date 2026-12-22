// Live captions: one's own microphone, resampled to 16 kHz mono 16-bit, posted in 100 ms pieces. It runs only
// while captions are on in the meeting and the microphone is on.
class Speech extends AudioWorkletProcessor {
  constructor() {
    super();
    this.step = sampleRate / 16000;
    this.pos = 0; // in input samples, from `last`: 0 is the last sample of the previous block
    this.last = 0;
    this.out = new Int16Array(1600);
    this.n = 0;
  }
  process(inputs) {
    const ch = inputs[0] && inputs[0][0];
    if (!ch) return true;
    // Linear interpolation between the input samples around each 16 kHz instant; sample k of this block is at k + 1.
    const at = (k) => (k === 0 ? this.last : ch[k - 1]);
    while (this.pos < ch.length) {
      const i = Math.floor(this.pos);
      const f = this.pos - i;
      const v = at(i) * (1 - f) + at(i + 1) * f;
      this.out[this.n++] = Math.max(-32768, Math.min(32767, Math.round(v * 32767)));
      if (this.n === this.out.length) {
        this.port.postMessage(this.out.buffer, [this.out.buffer]);
        this.out = new Int16Array(1600);
        this.n = 0;
      }
      this.pos += this.step;
    }
    this.pos -= ch.length;
    this.last = ch[ch.length - 1];
    return true;
  }
}
registerProcessor("riwaq-speech", Speech);
