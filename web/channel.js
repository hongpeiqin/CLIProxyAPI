// noVNC accepts a byte channel in addition to a native WebSocket.
// Limit the browser to one outstanding read and one ordered write queue.
export class DisplayChannel {
  constructor(call, view) {
    this.call = call;
    this.view = view;
    this.protocol = "binary";
    this.binaryType = "arraybuffer";
    this.readyState = 0;
    this.onerror = this.onmessage = this.onopen = this.onclose = null;
    this.queue = [];
    this.queued = 0;
    this.writing = false;
    this.timer = setTimeout(() => this.run(), 0);
  }
  async run() {
    if (this.readyState !== 0) return;
    if (!this.onopen) {
      this.timer = setTimeout(() => this.run(), 15);
      return;
    }
    this.readyState = 1;
    this.onopen?.({});
    try {
      while (this.readyState === 1) {
        const data = await this.call("read", new Uint8Array(0), this.view);
        if (this.readyState === 1 && data.byteLength)
          this.onmessage?.({ data });
      }
    } catch {
      this.close(false);
    }
  }
  send(bytes) {
    if (this.readyState !== 1) return;
    const copy = new Uint8Array(bytes).slice();
    if (!copy.length) return;
    this.queued += copy.length;
    if (this.queued > 1048576) {
      this.close(false);
      return;
    }
    this.queue.push(copy);
    if (!this.writing) {
      this.writing = true;
      queueMicrotask(() => this.flush());
    }
  }
  async flush() {
    try {
      while (this.readyState === 1 && this.queue.length) {
        const batch = new Uint8Array(this.queued);
        let pos = 0;
        for (const packet of this.queue) {
          batch.set(packet, pos);
          pos += packet.length;
        }
        this.queue.length = this.queued = 0;
        for (let i = 0; i < batch.length && this.readyState === 1; i += 131072)
          await this.call("write", batch.subarray(i, i + 131072), this.view);
      }
    } catch {
      this.close(false);
    } finally {
      this.writing = false;
    }
  }
  close(clean = true) {
    if (this.readyState >= 2) return;
    clearTimeout(this.timer);
    this.queue.length = this.queued = 0;
    this.readyState = 3;
    this.call("detach", new Uint8Array(0), this.view).catch(() => {});
    this.onclose?.({ wasClean: clean, code: clean ? 1000 : 1006, reason: "" });
  }
}
