// Go's reading of an RFC 3339 time, as nanoseconds since the Unix epoch.

/** Go's zero `time.Time`, 0001-01-01T00:00:00Z: a time GitHub did not give. */
export const zeroTime = -62_135_596_800_000_000_000n;

const layout = "2006-01-02T15:04:05Z07:00";
const utf8 = new TextEncoder();

/** The `quote` of Go's time package, which escapes every byte past ASCII. */
function quote(s: string): string {
  let out = "";
  for (const b of utf8.encode(s)) {
    const c = String.fromCharCode(b);
    if (b < 0x20 || b >= 0x80) out += `\\x${b.toString(16).padStart(2, "0")}`;
    else out += c === '"' || c === "\\" ? `\\${c}` : c;
  }
  return `"${out}"`;
}

/** Parses `value`, and throws Go's own error text. */
export function parseTime(value: string): bigint {
  let rest = value;
  const refuse = (what: string) =>
    new Error(`parsing time ${quote(value)}${what}`);
  const mismatch = (element: string) =>
    refuse(
      ` as ${quote(layout)}: cannot parse ${quote(rest)} as ${quote(element)}`,
    );
  const literal = (text: string) => {
    if (!rest.startsWith(text)) throw mismatch(text);
    rest = rest.slice(text.length);
  };
  const digits = (pattern: RegExp, element: string) => {
    const found = pattern.exec(rest)?.[0];
    if (found === undefined) throw mismatch(element);
    rest = rest.slice(found.length);
    return Number(found);
  };
  const inRange = (n: number, low: number, high: number, name: string) => {
    if (n < low || n > high) throw refuse(`: ${name} out of range`);
    return n;
  };

  const year = digits(/^\d{4}/, "2006");
  literal("-");
  const month = inRange(digits(/^\d\d/, "01"), 1, 12, "month");
  literal("-");
  const day = digits(/^\d\d/, "02");
  literal("T");
  // Go accepts an hour of one digit, and a comma before the fraction.
  const hour = inRange(digits(/^\d\d?/, "15"), 0, 23, "hour");
  literal(":");
  const minute = inRange(digits(/^\d\d/, "04"), 0, 59, "minute");
  literal(":");
  const second = inRange(digits(/^\d\d/, "05"), 0, 59, "second");
  const fraction = /^[.,](\d+)/.exec(rest);
  rest = rest.slice(fraction?.[0].length ?? 0);
  const nanoseconds = (fraction?.[1] ?? "").slice(0, 9).padEnd(9, "0");

  let offset = 0;
  if (rest.startsWith("Z")) {
    rest = rest.slice(1);
  } else {
    const zone = /^(.)(..):(..)/su.exec(rest);
    if (!zone) throw mismatch("Z07:00");
    const [text, sign, hours, minutes] = zone;
    const whole = /^\d\d$/;
    // Go reads the minutes only after hours it could read, and reports a part
    // out of range before one it could not read.
    const h = whole.test(hours) ? Number(hours) : undefined;
    const m =
      h !== undefined && whole.test(minutes) ? Number(minutes) : undefined;
    if (m !== undefined && m > 60) {
      throw refuse(": time zone offset minute out of range");
    }
    inRange(h ?? 0, 0, 24, "time zone offset hour");
    if (m === undefined || h === undefined || !/[+-]/.test(sign)) {
      throw mismatch("Z07:00");
    }
    offset = (h * 60 + m) * (sign === "-" ? -60 : 60);
    rest = rest.slice(text.length);
  }
  if (rest !== "") throw refuse(`: extra text: ${quote(rest)}`);

  const date = new Date(0);
  date.setUTCFullYear(year, month - 1, day);
  if (day < 1 || date.getUTCMonth() !== month - 1) {
    throw refuse(": day out of range");
  }
  date.setUTCHours(hour, minute, second - offset);
  return BigInt(date.getTime()) * 1_000_000n + BigInt(nanoseconds);
}

/** Writes `time` in UTC to the second, as Go's `2006-01-02T15:04:05Z`. */
export function formatTime(time: bigint): string {
  // BigInt division rounds towards zero, which is up for a time before 1970.
  const ms = Number(time / 1_000_000n) - (time % 1_000_000n < 0n ? 1 : 0);
  const date = new Date(ms);
  // JavaScript writes a year outside 0 to 9999 with six digits and a sign.
  const year = date.getUTCFullYear();
  const digits = String(Math.abs(year)).padStart(4, "0");
  const iso = date.toISOString();
  return `${year < 0 ? "-" : ""}${digits}${iso.slice(iso.indexOf("-", 1), -5)}Z`;
}
