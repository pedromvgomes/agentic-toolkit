import { describe, expect, it } from "vitest";
import {
  bool,
  decode,
  int,
  parse,
  pointer,
  slice,
  string,
  struct,
  time,
  unnamed,
} from "../../src/github/gojson.js";
import {
  decodeUtf8,
  equalFold,
  pathEscape,
  queryEscape,
  quote,
  trimSpace,
} from "../../src/github/gostring.js";
import { parseTime, zeroTime } from "../../src/github/gotime.js";

const encode = (s: string) => new TextEncoder().encode(s);

const message = (run: () => unknown) => {
  try {
    run();
  } catch (err) {
    return (err as Error).message;
  }
  return "";
};

// Every expected text here is Go's own.

describe("quote", () => {
  it.each([
    ['a"b\\c', '"a\\"b\\\\c"'],
    ["\x07\b\f\n\r\t\v", '"\\a\\b\\f\\n\\r\\t\\v"'],
    ["\0\x1f\x7f", '"\\x00\\x1f\\x7f"'],
    [
      "\x80\u00a0\u00ad\u200b\u2028\ufeff",
      '"\\u0080\\u00a0\\u00ad\\u200b\\u2028\\ufeff"',
    ],
    ["\u{e0001}\ue000", '"\\U000e0001\\ue000"'],
    // biome-ignore lint/security/noSecrets: non-ASCII quoting test data, not a secret
    ["é世😀\u0301\ufffd '", '"é世😀\u0301\ufffd \'"'],
  ])("quotes %j as Go does", (s, want) => expect(quote(s)).toBe(want));

  it("quotes a rune, and a byte that is no UTF-8", () => {
    expect(quote("'", "'")).toBe("'\\''");
    expect(quote(decodeUtf8(new Uint8Array([0xff])))).toBe('"\\xff"');
  });
});

describe("strings", () => {
  it("replaces each invalid byte, and keeps a byte order mark", () => {
    const text = (...bytes: number[]) =>
      decodeUtf8(new Uint8Array(bytes)).toWellFormed();
    expect(text(0xef, 0xbb, 0xbf, 0x61)).toBe("\ufeffa");
    expect(text(0x61, 0xe4, 0xb8)).toBe("a\ufffd\ufffd");
    expect(text(0xed, 0xa0, 0x80, 0xc3, 0xa9)).toBe("\ufffd\ufffd\ufffdé");
    expect(text(0xc0, 0x80, 0xf4, 0x90, 0x80, 0x80)).toBe("\ufffd".repeat(6));
  });

  it("trims the white space Go trims", () => {
    expect(trimSpace("\u0085\u00a0\n a b \u3000")).toBe("a b");
    expect(trimSpace("\ufeffa\u200b")).toBe("\ufeffa\u200b");
  });

  it("folds case as EqualFold does", () => {
    for (const s of ["skip", "SKIP", "\u017fkip", "s\u212aip"]) {
      expect(equalFold("Skip", s)).toBe(true);
    }
    for (const s of ["sk\u0130p", "sk\u0131p", "skip\n", "skips", ""]) {
      expect(equalFold("Skip", s)).toBe(false);
    }
  });

  it("escapes paths and queries as net/url does", () => {
    const s = "a b!'()*$&+=:@/?#[],;~é";
    expect(pathEscape(s)).toBe(
      // biome-ignore lint/security/noSecrets: the expected escaping of a test string, not a secret
      "a%20b%21%27%28%29%2A$&+=:@%2F%3F%23%5B%5D%2C%3B~%C3%A9",
    );
    expect(queryEscape(s)).toBe(
      // biome-ignore lint/security/noSecrets: the expected escaping of a test string, not a secret
      "a+b%21%27%28%29%2A%24%26%2B%3D%3A%40%2F%3F%23%5B%5D%2C%3B~%C3%A9",
    );
  });
});

describe("parseTime", () => {
  it("keeps nanoseconds and offsets, and drops finer digits", () => {
    // biome-ignore lint/security/noSecrets: a timestamp in a test, not a secret
    expect(parseTime("1970-01-01T00:00:00.123456789987Z")).toBe(123456789n);
    expect(parseTime("1970-01-01T1:00:00,5+01:00")).toBe(500_000_000n);
    expect(parseTime("0001-01-01T00:00:00Z")).toBe(zeroTime);
    expect(parseTime("1970-01-02T00:00:00+24:00")).toBe(0n);
  });

  const as = 'as "2006-01-02T15:04:05Z07:00": cannot parse';
  it.each([
    ["x", ` ${as} "x" as "2006"`],
    ["é", ` ${as} "\\xc3\\xa9" as "2006"`],
    ["2026-01-01 01:00:00Z", ` ${as} " 01:00:00Z" as "T"`],
    ["2026-01-01T01:00:00", ` ${as} "" as "Z07:00"`],
    ["2026-01-01T01:00:00.Z", ` ${as} ".Z" as "Z07:00"`],
    ["2026-01-01T01:00:00Zz", ': extra text: "z"'],
    ["2026-13-01T01:00:00Z", ": month out of range"],
    ["2026-02-30T01:00:00Z", ": day out of range"],
    ["2026-01-01T24:00:00Z", ": hour out of range"],
    ["2026-01-01T01:00:60Z", ": second out of range"],
  ])("refuses %j", (value, want) => {
    const quoted = value === "é" ? "\\xc3\\xa9" : value;
    expect(message(() => parseTime(value))).toBe(
      `parsing time "${quoted}"${want}`,
    );
  });
});

describe("parse", () => {
  it.each([
    ["", "unexpected end of JSON input"],
    ['{"a', "unexpected end of JSON input"],
    ['{"a":1,', "unexpected end of JSON input"],
    ['"\\u12', "unexpected end of JSON input"],
    ["1.5e+", "unexpected end of JSON input"],
    ["\ufeff{}", "invalid character '\\ufeff' looking for beginning of value"],
    ["é", "invalid character 'é' looking for beginning of value"],
    ["[1,]", "invalid character ']' looking for beginning of value"],
    ["{} x", "invalid character 'x' after top-level value"],
    ["nulx", "invalid character 'x' in literal null (expecting 'l')"],
    ['{"a":01}', "invalid character '1' after object key:value pair"],
    ['{"a":1.}', "invalid character '}' in numeric literal"],
    [
      "{a:1}",
      "invalid character 'a' looking for beginning of object key string",
    ],
    ['{"a" 1}', "invalid character '1' after object key"],
    ["[1 2]", "invalid character '2' after array element"],
    ['"\n"', "invalid character '\\n' in string"],
    ['"\\x"', "invalid escape sequence `\\x` in string"],
    ['"\\u12g4"', "invalid escape sequence `\\u12g4` in string"],
    ['"\\\n"', 'invalid escape sequence "\\\\\\n" in string'],
  ])("refuses %j", (text, want) => {
    expect(message(() => parse(encode(text)))).toBe(want);
  });

  it("reads as deep as Go does, and no deeper", () => {
    const nested = (n: number) => encode("[".repeat(n) + "]".repeat(n));
    expect(parse(nested(10_000)).kind).toBe("array");
    expect(message(() => parse(nested(10_001)))).toBe("exceeded max depth");
  });

  it("names a byte that is no character", () => {
    expect(message(() => parse(new Uint8Array([0xff])))).toBe(
      "invalid character '\\xff' looking for beginning of value",
    );
  });

  it("reads every simple escape, and one before multibyte text", () => {
    const text = String.raw`"\"\\\/\b\f\n\r\t\né世😀"`;
    expect(parse(encode(text))).toEqual({
      kind: "string",
      // biome-ignore lint/security/noSecrets: expected decoded escapes, not a secret
      value: '"\\/\b\f\n\r\t\né世😀',
    });
  });

  it("reads a \\u escape in digits and either case of hex", () => {
    const text = String.raw`"\u0123\u4567\u89AB\uCDEF\uabcd\uef09"`;
    expect(parse(encode(text))).toEqual({
      kind: "string",
      // biome-ignore lint/security/noSecrets: expected decoded escapes, not a secret
      value: "\u0123\u4567\u89ab\ucdef\uabcd\uef09",
    });
  });

  it.each(["g000", "0g00", "00g0", "000g"])(
    "refuses a \\u escape of %s",
    (digits) => {
      expect(message(() => parse(encode(`"\\u${digits}"`)))).toBe(
        `invalid escape sequence \`\\u${digits}\` in string`,
      );
    },
  );

  it("replaces a lone surrogate, and never pairs one with an invalid byte", () => {
    const bytes = encode('"\\ud83d\\ude00 \\ud83d?\\ude00"');
    bytes[bytes.indexOf(0x3f)] = 0x80;
    expect(parse(bytes)).toEqual({
      kind: "string",
      value: "😀 \ufffd\ufffd\ufffd",
    });
  });
});

describe("decode", () => {
  const user = unnamed("Login Type", { login: string, type: string });
  const type = struct("githubapp.issuePayload", {
    number: int,
    title: string,
    open: bool,
    at: time,
    user: pointer(user),
    labels: slice(unnamed("Name", { name: string })),
  });
  const read = (text: string) => decode(type, parse(encode(text)));
  const printed =
    'struct { Login string "json:\\"login\\""; Type string "json:\\"type\\"" }';

  it("reads what is absent or null as Go's zero value", () => {
    const zero = {
      number: 0n,
      title: "",
      open: false,
      at: zeroTime,
      user: null,
      labels: [],
    };
    expect(read("null")).toEqual(zero);
    expect(read('{"number":null,"title":null,"user":null,"at":null}')).toEqual(
      zero,
    );
  });

  it("matches names under Unicode folding, a later one over an earlier", () => {
    expect(read('{"number":4,"NUMBER":5}').number).toBe(5n);
    // biome-ignore lint/security/noSecrets: a JSON test document, not a secret
    expect(read('{"label\u017f":[{"name":"a"}]}').labels).toEqual([
      { name: "a" },
    ]);
    expect(read('{"user":{"login":"a"},"user":{"type":"b"}}').user).toEqual({
      login: "a",
      type: "b",
    });
  });

  const maxInt64 = 2n ** 63n - 1n;

  it("keeps an integer exact to 64 bits", () => {
    expect(read(`{"number":${maxInt64}}`).number).toBe(maxInt64);
  });

  it.each([
    ["[]", "array into Go value of type githubapp.issuePayload"],
    [
      '{"number":"7"}',
      "string into Go struct field issuePayload.number of type int",
    ],
    [
      '{"number":7.0}',
      "number 7.0 into Go struct field issuePayload.number of type int",
    ],
    [
      `{"number":${maxInt64 + 1n}}`,
      "number 9223372036854775808 into Go struct field issuePayload.number of type int",
    ],
    [
      '{"Title":5}',
      "number into Go struct field issuePayload.Title of type string",
    ],
    [
      '{"open":1}',
      "number into Go struct field issuePayload.open of type bool",
    ],
    [
      '{"at":{}}',
      "object into Go struct field issuePayload.at of type time.Time",
    ],
    [
      '{"user":"x"}',
      `string into Go struct field issuePayload.user of type ${printed}`,
    ],
    [
      '{"user":{"login":true}}',
      "bool into Go struct field issuePayload.user.login of type string",
    ],
    [
      '{"labels":[{},1]}',
      'number into issuePayload.labels.1 of type struct { Name string "json:\\"name\\"" }',
    ],
  ])("refuses %s", (text, want) => {
    expect(message(() => read(text))).toBe(`json: cannot unmarshal ${want}`);
  });
});
