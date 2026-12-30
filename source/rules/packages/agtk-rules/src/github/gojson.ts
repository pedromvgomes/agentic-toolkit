// Go's encoding/json, for the answers GitHub gives: what it accepts, what it
// makes of it, and the text of its errors. JSON.parse differs in all three: it
// rounds an id past 2^53, keeps a lone surrogate, and words its errors its own
// way.

import { decodeUtf8, quote } from "./gostring.js";
import { parseTime, zeroTime } from "./gotime.js";

export type Node =
  | { kind: "null" }
  | { kind: "bool"; value: boolean }
  | { kind: "number"; text: string }
  | { kind: "string"; value: string }
  | { kind: "array"; items: Node[] }
  | { kind: "object"; members: [string, Node][] };

const maxDepth = 10_000;

/** Parses the whole of `bytes` as one JSON value. */
export function parse(bytes: Uint8Array): Node {
  let pos = 0;

  /** Refuses the character at `pos`, or the end of the input there. */
  const fail = (where: string) => {
    if (pos >= bytes.length) return new Error("unexpected end of JSON input");
    const [first] = decodeUtf8(bytes.subarray(pos, pos + 4));
    return new Error(`invalid character ${quote(first, "'")} ${where}`);
  };
  /** The character at `pos`, and "" at the end. */
  const peek = () =>
    pos < bytes.length ? String.fromCharCode(bytes[pos]) : "";
  const skip = (pattern: RegExp) => {
    const start = pos;
    while (pattern.test(peek())) pos++;
    return pos - start;
  };
  const space = () => skip(/[ \t\r\n]/);

  const literal = (word: string, node: Node): Node => {
    for (const c of word) {
      if (peek() !== c) {
        throw fail(`in literal ${word} (expecting ${quote(c, "'")})`);
      }
      pos++;
    }
    return node;
  };

  const number = (): Node => {
    const start = pos;
    const digits = () => {
      if (skip(/\d/) === 0) throw fail("in numeric literal");
    };
    if (peek() === "-") pos++;
    if (peek() === "0") pos++;
    else digits();
    if (peek() === ".") {
      pos++;
      digits();
    }
    if (/[eE]/.test(peek())) {
      pos++;
      if (/[+-]/.test(peek())) pos++;
      digits();
    }
    return { kind: "number", text: decodeUtf8(bytes.subarray(start, pos)) };
  };

  /** Whether `byte` is 0-9, A-F or a-f; a missing byte is none of them. */
  const isHex = (byte: number) =>
    (byte >= 0x30 && byte <= 0x39) ||
    (byte >= 0x41 && byte <= 0x46) ||
    (byte >= 0x61 && byte <= 0x66);

  const escapeSequence = () => {
    // A valid escape is read from its bytes in place: making a view or a
    // string of each one costs more CPU than a Worker has for a long body full
    // of them.
    const letter = String.fromCharCode(bytes[pos + 1]);
    if (/["\\/bfnrt]/.test(letter)) {
      pos += 2;
      return;
    }
    if (
      bytes[pos + 1] === 0x75 &&
      isHex(bytes[pos + 2]) &&
      isHex(bytes[pos + 3]) &&
      isHex(bytes[pos + 4]) &&
      isHex(bytes[pos + 5])
    ) {
      pos += 6;
      return;
    }
    const rest = bytes.subarray(pos, pos + 6);
    const found = decodeUtf8(rest);
    if (rest.length < 6 && /^\\(?:u[0-9a-fA-F]*)?$/.test(found)) {
      pos = bytes.length;
      throw fail("in string");
    }
    const what = found[1] === "u" ? found : decodeUtf8(rest.subarray(0, 2));
    const plain = /^[\p{L}\p{M}\p{N}\p{P}\p{S}]*$/u.test(what);
    const shown =
      plain && !/[`\ufffd]/.test(what) ? `\`${what}\`` : quote(what);
    throw new Error(`invalid escape sequence ${shown} in string`);
  };

  const text = (): string => {
    const start = pos;
    pos++;
    while (bytes[pos] !== 0x22) {
      if (pos >= bytes.length || bytes[pos] < 0x20) throw fail("in string");
      if (bytes[pos] === 0x5c) escapeSequence();
      else pos++;
    }
    pos++;
    // Made well formed before the escapes are read as well as after, so an
    // invalid byte never pairs up with an escaped surrogate.
    const token = decodeUtf8(bytes.subarray(start, pos)).toWellFormed();
    return (JSON.parse(token) as string).toWellFormed();
  };

  /** The name of a member, up to its value. */
  const name = (): string => {
    space();
    if (peek() !== '"') {
      throw fail("looking for beginning of object key string");
    }
    const found = text();
    space();
    if (peek() !== ":") throw fail("after object key");
    pos++;
    return found;
  };

  /** A value, of which an array or an object is only opened. */
  const value = (): Node => {
    space();
    const next = peek();
    if (next === "n") return literal("null", { kind: "null" });
    if (next === "t") return literal("true", { kind: "bool", value: true });
    if (next === "f") return literal("false", { kind: "bool", value: false });
    if (next === '"') return { kind: "string", value: text() };
    if (/[-\d]/.test(next)) return number();
    if (next !== "[" && next !== "{") {
      throw fail("looking for beginning of value");
    }
    if (open.length === maxDepth) throw new Error("exceeded max depth");
    pos++;
    return next === "["
      ? { kind: "array", items: [] }
      : { kind: "object", members: [] };
  };

  // Kept here rather than on the call stack, which overflows well before the
  // depth Go reads to.
  const open: Extract<Node, { kind: "array" | "object" }>[] = [];
  const closing = { array: "]", object: "}" };
  let root: Node | undefined;
  do {
    const parent = open.at(-1);
    let node: Node;
    if (parent?.kind === "object") {
      const key = name();
      node = value();
      parent.members.push([key, node]);
    } else {
      node = value();
      parent?.items.push(node);
    }
    root ??= node;
    if (node.kind === "array" || node.kind === "object") {
      open.push(node);
      space();
      if (peek() !== closing[node.kind]) continue;
      pos++;
      open.pop();
    }
    // Closes everything that ends here, up to the next element.
    for (let last = open.at(-1); last; last = open.at(-1)) {
      space();
      const next = peek();
      if (next !== "," && next !== closing[last.kind]) {
        throw fail(
          last.kind === "array"
            ? "after array element"
            : "after object key:value pair",
        );
      }
      pos++;
      if (next === ",") break;
      open.pop();
    }
  } while (open.length > 0);
  space();
  if (pos < bytes.length) throw fail("after top-level value");
  return root;
}

/** Where in an answer a value is, as Go names it in an error. */
interface Place {
  root: string;
  path: string;
}

/** A Go type an answer is read as. */
export interface Type<T> {
  /** The type as Go prints it. */
  go: string;
  zero: T;
  /** Reads `node` over `previous`, which a null leaves as it is. */
  read(node: Node, previous: T, at: Place): T;
}

const inside = (at: Place, name: string | number): Place => ({
  root: at.root,
  path: `${at.path}.${name}`,
});

function mismatch(
  node: Node,
  go: string,
  at: Place,
  value: string = node.kind,
) {
  const field = /\.\d+$/.test(at.path) ? "" : "Go struct field ";
  const into =
    at.path === ""
      ? `Go value of type ${go}`
      : `${field}${at.root}${at.path} of type ${go}`;
  return new Error(`json: cannot unmarshal ${value} into ${into}`);
}

export const string: Type<string> = {
  go: "string",
  zero: "",
  read(node, previous, at) {
    if (node.kind === "null") return previous;
    if (node.kind !== "string") throw mismatch(node, this.go, at);
    return node.value;
  },
};

export const bool: Type<boolean> = {
  go: "bool",
  zero: false,
  read(node, previous, at) {
    if (node.kind === "null") return previous;
    if (node.kind !== "bool") throw mismatch(node, this.go, at);
    return node.value;
  },
};

/** An int or an int64, which are the same size where agtk runs. */
const integer = (go: string): Type<bigint> => ({
  go,
  zero: 0n,
  read(node, previous, at) {
    if (node.kind === "null") return previous;
    if (node.kind !== "number") throw mismatch(node, go, at);
    if (/^-?\d+$/.test(node.text)) {
      const value = BigInt(node.text);
      if (BigInt.asIntN(64, value) === value) return value;
    }
    throw mismatch(node, go, at, `number ${node.text}`);
  },
});
export const int = integer("int");
export const int64 = integer("int64");

export const time: Type<bigint> = {
  go: "time.Time",
  zero: zeroTime,
  read(node, previous, at) {
    if (node.kind === "null") return previous;
    if (node.kind !== "string") throw mismatch(node, this.go, at);
    return parseTime(node.value);
  },
};

/** A `json.RawMessage`, which Go prints by the name it is an alias of. */
export const raw: Type<Node> = {
  go: "jsontext.Value",
  zero: { kind: "null" },
  read: (node) => node,
};

export function pointer<T>(to: Type<T>): Type<T | null> {
  return {
    go: `*${to.go}`,
    zero: null,
    read: (node, previous, at) =>
      node.kind === "null" ? null : to.read(node, previous ?? to.zero, at),
  };
}

export function slice<T>(of: Type<T>): Type<T[]> {
  const go = `[]${of.go}`;
  return {
    go,
    zero: [],
    read(node, previous, at) {
      if (node.kind === "null") return [];
      if (node.kind !== "array") throw mismatch(node, go, at);
      return node.items.map((item, i) =>
        of.read(item, previous[i] ?? of.zero, inside(at, i)),
      );
    },
  };
}

/** A struct, its fields by JSON name. Go matches those without regard to case. */
export function struct<T extends object>(
  go: string,
  fields: { [K in keyof T]: Type<T[K]> },
): Type<T> {
  const names = Object.keys(fields) as (keyof T & string)[];
  const folded = names.map(
    (name) => [name, new RegExp(`^${name}$`, "iu")] as const,
  );
  return {
    go,
    zero: Object.fromEntries(names.map((n) => [n, fields[n].zero])) as T,
    read(node, previous, at) {
      if (node.kind === "null") return previous;
      if (node.kind !== "object") throw mismatch(node, go, at);
      const out = { ...previous };
      for (const [key, member] of node.members) {
        const name = folded.find(([, pattern]) => pattern.test(key))?.[0];
        if (name !== undefined) {
          out[name] = fields[name].read(member, out[name], inside(at, key));
        }
      }
      return out;
    },
  };
}

/** A struct type with no name, given the Go names of its fields in order. */
export function unnamed<T extends object>(
  names: string,
  fields: { [K in keyof T]: Type<T[K]> },
): Type<T> {
  const keys = Object.keys(fields) as (keyof T & string)[];
  const printed = names
    .split(" ")
    .map((name, i) => `${name} ${fields[keys[i]].go} "json:\\"${keys[i]}\\""`);
  return struct(`struct { ${printed.join("; ")} }`, fields);
}

/** Reads `node` as `type`. */
export function decode<T>(type: Type<T>, node: Node): T {
  // Go names the root by its type's name, and an unnamed type by nothing.
  const root = /^githubapp\.(\w+)$/.exec(type.go)?.[1] ?? "";
  return type.read(node, type.zero, { root, path: "" });
}
