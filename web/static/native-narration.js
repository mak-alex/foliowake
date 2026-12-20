import { withRequestTimeout, apiResponseError, localizeAPIError } from "./core.js";

const endpoint = "/android/narration";

export async function nativeNarrationStatus(session, chapter) {
  try {
    const params = new URLSearchParams({ session });
    if (Number.isInteger(chapter)) params.set("chapter", chapter);
    return await withRequestTimeout(3500, async (signal) => {
      const response = await fetch(`${endpoint}?${params}`, { cache: "no-store", signal });
      return response.ok ? await response.json() : null;
    });
  } catch {
    return null;
  }
}

export function nativeNarrationCommand(session, action, data = {}, tr = (ru) => ru) {
  return withRequestTimeout(6500, async (signal) => {
    const response = await fetch(endpoint, {
      method: "POST", cache: "no-store", signal,
      headers: { "Content-Type": "application/json", "X-LibreShelf-Client": "android" },
      body: JSON.stringify({ action, session, ...data }),
    });
    const state = await response.json();
    if (!response.ok) throw apiResponseError(response, state, tr);
    return state;
  });
}

export class NativeNarration {
  constructor({ session, bookID, title, author, position, voice, voiceInfo, onPosition, onChange, tr = (ru) => ru }) {
    Object.assign(this, { session, bookID, title, author, position, voice, voiceInfo, onPosition, onChange, tr });
    this.native = true;
    this.actions = Promise.resolve();
    this.speed = 1;
    this.active = false;
    this.pending = 0;
    this.revision = 0;
  }

  send(action, data) {
    return nativeNarrationCommand(this.session, action, data, this.tr);
  }

  update(state) {
    this.active = !!state.active;
    this.wanted = !!state.wanted;
    this.playing = !!state.playing;
    this.loading = !!state.loading;
    this.onDevice = !!state.on_device;
    this.finished = !!state.finished;
    this.error = state.error ? localizeAPIError(state, this.tr) : "";
    this.current = state.phrase ? { phrase: { text: state.phrase }, chapter: { title: state.chapter_title || "" } } : null;
    if (state.position?.content_id) {
      this.position = state.position;
      this.onPosition(state.position);
    }
    this.onChange();
  }

  command(action, data) {
    this.pending++;
    this.revision++;
    this.actions = this.actions.then(async () => {
      try {
        if (!this.closed) this.update(await this.send(action, data));
      } catch (error) {
        this.error = error.message;
        this.wanted = false;
        this.loading = false;
        this.onChange();
      } finally {
        this.pending--;
      }
    });
    return this.actions;
  }

  async refresh() {
    if (this.closed || this.pending || this.refreshing) return;
    this.refreshing = true;
    const revision = this.revision;
    try {
      const state = await nativeNarrationStatus(this.session);
      if (state && !this.closed && revision === this.revision) this.update(state);
    } finally {
      this.refreshing = false;
    }
  }

  prepare() {
    this.onChange();
  }

  play() {
    if (this.pending || this.wanted || this.finished) return;
    this.timer ??= setInterval(() => void this.refresh(), 1000);
    const active = this.active;
    this.wanted = true;
    this.loading = !active;
    this.onChange();
    void this.command(active ? "play" : "start", active ? {} : {
      book_id: this.bookID, position: this.position,
      voice: this.voice, voice_info: this.voiceInfo, speed: this.speed, title: this.title, author: this.author,
    });
  }

  pause() {
    void this.command("pause");
  }

  changeVoice(voice, voiceInfo) {
    this.voice = voice;
    this.voiceInfo = voiceInfo;
    if (this.active || this.wanted) void this.command("voice", { voice, voice_info: voiceInfo });
  }

  changeSpeed(speed) {
    this.speed = speed;
    if (this.active || this.wanted) void this.command("speed", { speed });
  }

  async close() {
    if (this.closing) return this.closing;
    this.closed = true;
    clearInterval(this.timer);
    return this.closing = this.actions.then(async () => {
      if (this.active || this.wanted) {
        this.update(await this.send("stop"));
      }
    });
  }
}
