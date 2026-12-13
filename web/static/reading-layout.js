import { clamp, utf16Offset } from "./core.js";

const textBlocks = new WeakMap();

function textCoordinates(block, model) {
  if (textBlocks.has(block)) return textBlocks.get(block);
  const doc = block.ownerDocument;
  const walker = doc.createTreeWalker(block, NodeFilter.SHOW_TEXT);
  const nodes = [];
  let raw = "";
  for (let node; (node = walker.nextNode());) {
    if (!node.length) continue;
    nodes.push({ node, start: raw.length });
    raw += node.data;
  }
  const offsets = [];
  let unit = 0;
  let text = raw;
  const normalized = !!model && raw !== model && raw.trim().replace(/\s+/gu, " ") === model;
  if (normalized) {
    for (const match of raw.matchAll(/\S+|\s+/gu)) {
      if (!match[0].trim()) {
        if (offsets.length && match.index + match[0].length < raw.length)
          offsets.push(match.index);
        continue;
      }
      unit = match.index;
      for (const rune of match[0]) {
        offsets.push(unit);
        unit += rune.length;
      }
    }
    text = model;
  } else {
    for (const rune of raw) {
      offsets.push(unit);
      unit += rune.length;
    }
  }
  const result = { nodes, text, offsets, normalized };
  textBlocks.set(block, result);
  return result;
}

function runePoint(coordinates, index) {
  const { nodes, offsets } = coordinates;
  const unit = offsets[Math.max(0, Math.min(index, offsets.length - 1))];
  let low = 0, high = nodes.length;
  while (low + 1 < high) {
    const middle = (low + high) >> 1;
    if (nodes[middle].start <= unit) low = middle;
    else high = middle;
  }
  const { node, start } = nodes[low];
  return { node, at: unit - start };
}

function textRange(block, coordinates, first, last) {
  const start = runePoint(coordinates, first);
  const end = runePoint(coordinates, last);
  const range = block.ownerDocument.createRange();
  range.setStart(start.node, start.at);
  range.setEnd(end.node, end.at + (end.node.data.codePointAt(end.at) > 0xffff ? 2 : 1));
  return range;
}

function runeRect(block, coordinates, index) {
  if (!coordinates.offsets.length) return block.getClientRects()[0];
  return textRange(block, coordinates, index, index).getBoundingClientRect();
}

function blockAnchor(index, coordinates, nearest) {
  const { text, offsets } = coordinates;
  const offset = Math.min(nearest, Math.max(0, offsets.length - 1));
  const quote = coordinates.normalized
    ? text.slice(utf16Offset(text, offset), utf16Offset(text, offset + 160))
    : text.slice(offsets[offset] || 0, offsets[offset + 160]);
  return { block: index, offset, quote };
}

export function readingAnchorAtPoint(frame, models, x, y) {
  const doc = frame.contentDocument;
  const caret = doc.caretPositionFromPoint?.(x, y);
  const range = caret ? null : doc.caretRangeFromPoint?.(x, y);
  const node = caret?.offsetNode || range?.startContainer;
  const block = node?.parentElement?.closest("[data-ls-block]");
  if (!block) return null;
  const index = Number(block.dataset.lsBlock);
  const coordinates = textCoordinates(block, models[index]?.text);
  const start = coordinates.nodes.find((item) => item.node === node)?.start;
  if (start == null) return null;
  const unit = start + (caret?.offset ?? range?.startOffset ?? 0);
  let left = 0, right = coordinates.offsets.length;
  while (left < right) {
    const middle = (left + right) >> 1;
    if (coordinates.offsets[middle] <= unit) left = middle + 1;
    else right = middle;
  }
  return blockAnchor(index, coordinates, Math.max(0, left - 1));
}

export function readingAnchor(frame, paged, models) {
  const doc = frame.contentDocument;
  const blocks = doc.querySelectorAll("[data-ls-block]");
  const visible = (rect) => paged
    ? rect.right > 1 && rect.left < frame.clientWidth - 1
    : rect.bottom > 20 && rect.top < frame.clientHeight;
  const block = [...blocks].find((el) => [...el.getClientRects()].some(visible));
  if (!block) return null;
  const index = Number(block.dataset.lsBlock);
  const coordinates = textCoordinates(block, models[index]?.text);
  let left = 0, right = coordinates.offsets.length;
  while (left < right) {
    const middle = (left + right) >> 1;
    const rect = runeRect(block, coordinates, middle);
    if (paged ? rect.right <= 1 : rect.bottom <= 20) left = middle + 1;
    else right = middle;
  }
  return blockAnchor(index, coordinates, left);
}

export function scrollToReadingAnchor(frame, paged, models, position, anchor, viewportY = 18) {
  const doc = frame.contentDocument;
  const win = frame.contentWindow;
  let rect = anchor?.getClientRects()[0];
  if (!rect && !position?.seek && (position?.block || position?.offset || position?.quote)) {
    const index = Number(position.block) || 0;
    const block = doc.querySelector(`[data-ls-block="${index}"]`);
    if (block) rect = runeRect(block, textCoordinates(block, models[index]?.text), Number(position.offset) || 0);
  }
  if (!rect) return false;
  if (paged) {
    const width = Math.max(1, frame.clientWidth);
    win.scrollTo(Math.floor(Math.max(0, rect.left + win.scrollX) / width) * width, 0);
  } else {
    win.scrollTo(0, rect.top + win.scrollY - viewportY);
  }
  return true;
}

export function clearNarrationHighlight(frame) {
  frame.contentWindow?.CSS?.highlights?.delete("libreshelf-narration");
  frame.contentDocument?.getElementById("reader-narration-overlay")?.remove();
}

export function showNarrationHighlight(frame, paged, models, position, phrase, follow = true) {
  clearNarrationHighlight(frame);
  const doc = frame.contentDocument, win = frame.contentWindow;
  const block = doc.querySelector(`[data-ls-block="${Number(position.block) || 0}"]`);
  if (!block) return;
  const coordinates = textCoordinates(block, models[position.block]?.text);
  let start = position.offset || 0;
  const length = [...phrase].length;
  if (!length || !coordinates.offsets.length) return;
  const expected = utf16Offset(coordinates.text, start);
  if (!coordinates.text.startsWith(phrase, expected)) {
    const match = coordinates.text.indexOf(phrase);
    if (match < 0 || coordinates.text.indexOf(phrase, match + 1) >= 0) return;
    start = [...coordinates.text.slice(0, match)].length;
  }
  if (start + length > coordinates.offsets.length) return;
  const range = textRange(block, coordinates, start, start + length - 1);
  const rectangles = [...range.getClientRects()].filter((rect) => rect.width > 0 && rect.height > 0);
  if (!rectangles.length) return;
  if (win.CSS?.highlights && win.Highlight) {
    win.CSS.highlights.set("libreshelf-narration", new win.Highlight(range));
  } else {
    const overlay = doc.createElement("div");
    overlay.id = "reader-narration-overlay";
    overlay.setAttribute("aria-hidden", "true");
    overlay.style.cssText = "position:absolute;left:0;top:0;width:0;height:0;pointer-events:none";
    for (const rect of rectangles) {
      const layer = doc.createElement("span");
      layer.className = "reader-narration-highlight";
      Object.assign(layer.style, { left: `${Math.max(0, rect.left + win.scrollX)}px`, top: `${Math.max(0, rect.top + win.scrollY)}px`, width: `${rect.width}px`, height: `${rect.height}px` });
      overlay.append(layer);
    }
    doc.documentElement.append(overlay);
  }
  if (!follow) return;
  const first = runeRect(block, coordinates, start);
  if (paged ? first.right <= 0 || first.left >= frame.clientWidth
    : first.top < 20 || first.bottom > frame.clientHeight * .8 || rectangles.at(-1).bottom > frame.clientHeight && first.top > frame.clientHeight * .38) {
    scrollToReadingAnchor(frame, paged, models, { ...position, offset: start, quote: phrase }, null, Math.round(frame.clientHeight * .22));
  }
}

export function screenPages(frame) {
  const width = Math.max(1, frame.clientWidth);
  const overflow = frame.contentDocument.documentElement.scrollWidth - width;
  const count = Math.max(1, 1 + Math.ceil((overflow - 2) / width));
  return [Math.min(count, 1 + Math.round(frame.contentWindow.scrollX / width)), count];
}

export function pdfPagePoint(bounds, rotation, clientX, clientY) {
  const x = clamp((clientX - bounds.left) / bounds.width, 0, 1);
  const y = clamp((clientY - bounds.top) / bounds.height, 0, 1);
  switch (rotation) {
    case 90: return [y, 1 - x];
    case 180: return [1 - x, 1 - y];
    case 270: return [1 - y, x];
    default: return [x, y];
  }
}
