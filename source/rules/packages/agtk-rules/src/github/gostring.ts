// Go's string functions, where JavaScript's own answer differs.

const utf8 = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true });

/** The length of the UTF-8 sequence at `i`, and 0 when it is not valid. */
function sequenceLength(bytes: Uint8Array, i: number): number {
  const b = bytes[i];
  if (b < 0x80) return 1;
  const n = b < 0xc2 ? 0 : b < 0xe0 ? 2 : b < 0xf0 ? 3 : b < 0xf5 ? 4 : 0;
  // The second byte is what rules out overlong forms, surrogates and code
  // points past U+10FFFF.
  const low = b === 0xe0 ? 0xa0 : b === 0xf0 ? 0x90 : 0x80;
  const high = b === 0xed ? 0x9f : b === 0xf4 ? 0x8f : 0xbf;
  for (let k = 1; k < n; k++) {
    const c = bytes[i + k];
    if (!(c >= (k === 1 ? low : 0x80) && c <= (k === 1 ? high : 0xbf))) {
      return 0;
    }
  }
  return n;
}

/**
 * Decodes UTF-8, with each byte Go reads as invalid kept as the lone surrogate
 * U+DC00 + byte. `toWellFormed()` turns those into the U+FFFD per byte that Go
 * prints, where TextDecoder gives one for a whole truncated sequence.
 */
export function decodeUtf8(bytes: Uint8Array): string {
  try {
    return utf8.decode(bytes);
  } catch {
    // Not all of it is valid UTF-8.
  }
  let out = "";
  let start = 0;
  for (let i = 0; i < bytes.length; ) {
    const n = sequenceLength(bytes, i);
    if (n > 0) {
      i += n;
      continue;
    }
    out += utf8.decode(bytes.subarray(start, i));
    out += String.fromCharCode(0xdc00 + bytes[i]);
    start = ++i;
  }
  return out + utf8.decode(bytes.subarray(start));
}

const named: Record<string, string> = {
  "\x07": "\\a",
  "\b": "\\b",
  "\f": "\\f",
  "\n": "\\n",
  "\r": "\\r",
  "\t": "\\t",
  "\v": "\\v",
};

const hex = (n: number, digits: number) => n.toString(16).padStart(digits, "0");

/** Quotes `s` as `%q` does, or as `strconv.QuoteRune` with a single quote. */
export function quote(s: string, mark = '"'): string {
  let out = mark;
  for (const c of s) {
    const r = c.codePointAt(0) as number;
    if (c === mark || c === "\\") out += `\\${c}`;
    else if (/[\p{L}\p{M}\p{N}\p{P}\p{S} ]/u.test(c)) out += c;
    else if (c in named) out += named[c];
    else if (r < 0x20 || r === 0x7f) out += `\\x${hex(r, 2)}`;
    // An invalid byte, as decodeUtf8 keeps it.
    else if (r >= 0xdc80 && r <= 0xdcff) out += `\\x${hex(r - 0xdc00, 2)}`;
    else if (r < 0x10000) out += `\\u${hex(r, 4)}`;
    else out += `\\U${hex(r, 8)}`;
  }
  return out + mark;
}

/** `strings.TrimSpace`: `trim()` also takes U+FEFF, and leaves U+0085. */
export function trimSpace(s: string): string {
  return s.replace(/^\p{White_Space}+/u, "").replace(/\p{White_Space}+$/u, "");
}

const escapeURI = (s: string) =>
  encodeURIComponent(s).replace(
    /[!'()*]/g,
    (c) => `%${hex(c.charCodeAt(0), 2).toUpperCase()}`,
  );

/** `url.QueryEscape`. */
export function queryEscape(s: string): string {
  return escapeURI(s).replaceAll("%20", "+");
}

/** `url.PathEscape`. */
export function pathEscape(s: string): string {
  return escapeURI(s).replace(/%(?:24|26|2B|3A|3D|40)/g, decodeURIComponent);
}

/**
 * `strings.ToLower`, which maps each character alone: `toLowerCase()` also
 * turns a word's last Σ into ς, and U+0130 into an i and a combining dot.
 */
export function toLower(s: string): string {
  return Array.from(s, (c) => {
    const [lower] = c.toLowerCase();
    return lower;
  }).join("");
}

/**
 * `strings.EqualFold` for an ASCII `name`. Beside its own two cases, only
 * U+017F folds to an ASCII letter, which lower-casing leaves as it is, and
 * U+212A, which lower-casing makes a k.
 */
export function equalFold(name: string, s: string): boolean {
  return s.replaceAll("\u017f", "s").toLowerCase() === name.toLowerCase();
}
