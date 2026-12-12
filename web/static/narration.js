const maxPhrase = 320;

export function narrationPhrase(blocks, position, segmenter) {
  for (let block = position.block || 0; block < blocks.length; block++) {
    const text = blocks[block].text || "";
    const offset = block === position.block ? position.offset || 0 : 0;
    const sentences = segmenter ? segmenter.segment(text) : [{ segment: text }];
    let start = 0;
    for (const { segment } of sentences) {
      const runes = [...segment];
      for (let left = 0; left < runes.length;) {
        let right = Math.min(left + maxPhrase, runes.length);
        if (right < runes.length) {
          for (let index = right - 1; index >= left + maxPhrase / 2; index--) {
            if (/\s/u.test(runes[index])) {
              right = index + 1;
              break;
            }
          }
        }
        let first = left, last = right;
        while (first < last && /\s/u.test(runes[first])) first++;
        while (last > first && /\s/u.test(runes[last - 1])) last--;
        if (first < last && start + last > offset && /[\p{L}\p{N}]/u.test(runes.slice(first, last).join(""))) {
          return { block, start: start + first, end: start + last, text: runes.slice(first, last).join("") };
        }
        left = right;
      }
      start += runes.length;
    }
  }
  return null;
}

export class NarrationPlayer {
  constructor({ session, chapter, position, locale, voice, audio, loadChapter, loadAudio, onPhrase, onChange }) {
    Object.assign(this, { session, chapter, position, voice, audio, loadChapter, loadAudio, onPhrase, onChange });
    if (typeof Intl.Segmenter === "function") this.segmenter = new Intl.Segmenter(locale, { granularity: "sentence" });
    audio.addEventListener("playing", () => {
      if (!this.current || !this.wanted || audio.paused) return;
      this.onPhrase(this.current);
      this.onChange();
    });
    audio.addEventListener("ended", () => {
      if (!this.current || !this.wanted) return;
      this.position = { chapter: this.current.index, block: this.current.phrase.block, offset: this.current.phrase.end };
      void this.present(this.next, this.controller.signal);
    });
  }

  async clip(position, signal, chapter = null) {
    for (let index = position.chapter; index < this.session.chapter_count; index++) {
      const document = chapter || await this.loadChapter(index, signal);
      const phrase = narrationPhrase(document.blocks || [], index === position.chapter ? position : {}, this.segmenter);
      if (phrase) {
        const blob = await this.loadAudio({ chapter: index, block: phrase.block, start: phrase.start, end: phrase.end, voice: this.voice }, signal);
        return { index, chapter: document, phrase, blob };
      }
      chapter = null;
    }
    return null;
  }

  async present(task, signal, activation) {
    this.loading = true;
    this.onChange();
    const result = await task;
    if (activation) await activation;
    if (signal.aborted) return;
    this.loading = false;
    this.clearAudio();
    this.current = result?.blob ? result : null;
    this.error = result?.error || "";
    this.finished = !result;
    if (this.current) {
      const { index, chapter, phrase } = this.current;
      this.position = { chapter: index, block: phrase.block, offset: phrase.start };
      this.url = URL.createObjectURL(result.blob);
      this.audio.src = this.url;
      this.audio.playbackRate = this.speed || 1;
      this.next = this.clip({ chapter: index, block: phrase.block, offset: phrase.end }, signal, chapter).catch((e) => ({ error: e.message }));
      if (this.wanted) this.startAudio();
    } else this.wanted = false;
    this.onChange();
  }

  prepare(activate = false) {
    this.controller?.abort();
    this.current = null;
    this.clearAudio();
    this.error = "";
    this.finished = false;
    const { signal } = this.controller = new AbortController();
    const index = this.position.chapter;
    const chapter = this.chapter?.index === index ? this.chapter.data : null;
    let activation;
    if (activate) {
      // WebKit привязывает разрешение на воспроизведение к элементу и исходному нажатию.
      const header = Uint8Array.of(82,73,70,70,196,0,0,0,87,65,86,69,102,109,116,32,16,0,0,0,1,0,1,0,64,31,0,0,128,62,0,0,2,0,16,0,100,97,116,97,160,0,0,0);
      this.url = URL.createObjectURL(new Blob([header, new Uint8Array(160)], { type: "audio/wav" }));
      this.audio.src = this.url;
      activation = this.audio.play().catch(() => {});
    }
    return this.present(this.clip(this.position, signal, chapter).catch((e) => ({ error: e.message })), signal, activation);
  }

  startAudio() {
    const { signal } = this.controller;
    const clip = this.current;
    this.audio.play().catch((e) => {
      if (signal.aborted || this.current !== clip || !this.wanted) return;
      this.wanted = false;
      this.error = e.message;
      this.onChange();
    });
  }

  play() {
    if (this.finished || this.wanted) return;
    this.wanted = true;
    this.error = "";
    if (!this.loading) {
      if (this.current) this.startAudio();
      else void this.prepare(!this.controller);
    }
    this.onChange();
  }

  pause() {
    this.wanted = false;
    this.audio.pause();
    this.onChange();
  }

  changeVoice(voice) {
    if (this.voice === voice) return;
    this.voice = voice;
    void this.prepare();
  }

  changeSpeed(speed) {
    this.speed = speed;
    this.audio.playbackRate = speed;
  }

  clearAudio() {
    this.audio.pause();
    if (this.url) {
      this.audio.removeAttribute("src");
      this.audio.load();
      URL.revokeObjectURL(this.url);
      this.url = "";
    }
  }

  close() {
    this.controller?.abort();
    this.wanted = false;
    this.clearAudio();
  }
}
