import type { GitHubRequest } from "../src/github/client.js";
import { label, labels, stateLabels } from "../src/labels.js";
import type { Exchange, Step } from "../test/contract.js";

type Answer = Pick<Exchange, "status" | "headers"> & { value: unknown };

/** One command, and what GitHub answers to whatever it asks. */
export interface Scenario {
  command: string;
  arguments: Step["arguments"];
  respond(request: GitHubRequest): Exchange;
}

interface Account {
  login: string;
  type: string;
}

interface Moment {
  second: number;
  nano: number;
}

// Characters that JSON, UTF-8, %q or a URL treat apart from the others.
const characters = [
  // biome-ignore lint/security/noSecrets: an alphabet of special characters for generated input, not a secret
  ..."ab \"\\\n\r\t\0\x07\x7f\x85\xa0\xad`'/<>&%?+#:;,~é世😀\u0301\u200b\u2028\ufeff\ufffd\ue000",
  "\r\n",
  "\ud800",
  "\udc00",
  "\u{e0001}",
];

// Logins that differ only in case, or that Go and JavaScript lower-case apart.
const logins = [
  ...["alice", "Alice", "ALICE", "bob", "kiss", "KISS", "\u212ai\u017f\u017f"],
  ...["\u0130da", "i\u0307da", "ida", "\u0131da", "ΣΑΣ", "σας", "σασ"],
  ...["Straße", "STRASSE", "a b", "x!'()*$&+,/:;=@?[bot]", 'é"%\\'],
];

const oddTimes = [
  ...["0001-01-01T00:00:00Z", "0001-01-01T02:00:00+02:00"],
  ...["0001-01-01T00:00:00.000Z", "0000-12-31T16:00:00-08:00"],
  ...["0000-12-31T00:00:00Z", "9999-12-31T23:59:59.999999999-24:00"],
  ...["2026-01-01T1:00:00Z", "2024-02-29T23:59:59,999999999999Z"],
  ...["2026-02-30T00:00:00Z", "2026-13-01T00:00:00Z", "2026-01-00T00:00:00Z"],
  ...["2026-01-01T24:00:00Z", "2026-01-01T12:60:00Z", "2026-01-01T12:00:60Z"],
  ...["2026-01-01T12:00:00+25:61", "2026-01-01T12:00:00+24:60"],
  ...["2026-01-01T12:00:00*01:00", "2026-01-01T12:00:00+30:x0", "2026-01-01"],
  ...["2026-01-01T12:00:00Zé", "2026-01-01 12:00:00Z", "", "x"],
];

const harmless = [
  ...[label.backlogItem, label.blocked, label.built, label.failed, "bug"],
  ...["AGTK:STUB", "agtk:need\u017f-info", " agtk:queued", "é"],
];

// JSON.rawJSON is not in the library types yet.
const { rawJSON } = JSON as unknown as { rawJSON(text: string): unknown };
const maxInt64 = 2n ** 63n - 1n;
const oddNumbers = [`${maxInt64}`, `${maxInt64 + 1n}`, "1e2", "1.0"];

const status403 = {
  message: "GraphQL is not available from this network; use the REST API",
};

const maxBody = 1 << 20;

/** Makes cases, the same ones for the same seed. */
export class Generator {
  /**
   * How often a part of the scenario is other than a trusted item has it. Most
   * scenarios have few such parts or none, so that the last checks are reached
   * as often as the first.
   */
  private trouble = 0;

  constructor(private state: number) {}

  async next(): Promise<Scenario> {
    this.trouble = this.pick([0, 0.01, 0.03, 0.03, 0.1]);
    const n = this.int(100);
    if (n < 78) return this.verify();
    if (n < 90) return this.setState();
    if (n < 99) return this.list();
    const retired = this.pick([undefined, true]);
    return this.scenario("labels", { retired }, () => null);
  }

  /** The mulberry32 generator: a number from 0 up to 1. */
  private random(): number {
    this.state = (this.state + 0x6d2b79f5) | 0;
    let t = Math.imul(this.state ^ (this.state >>> 15), 1 | this.state);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 2 ** 32;
  }

  private int(below: number): number {
    return Math.floor(this.random() * below);
  }

  private pick<T>(from: readonly T[]): T {
    return from[this.int(from.length)];
  }

  private chance(p: number): boolean {
    return this.random() < p;
  }

  /** `usual`, or as often as the scenario has trouble one of `others`. */
  private or<T>(usual: T, ...others: T[]): T {
    return this.chance(this.trouble) ? this.pick(others) : usual;
  }

  /** As `or`, for a part that only a deep check tells apart. */
  private orOften<T>(usual: T, ...others: T[]): T {
    return this.chance(this.trouble * 4) ? this.pick(others) : usual;
  }

  /** As `or`, for an argument: a bad one ends the case before any request. */
  private argument<T>(usual: T, ...others: T[]): T {
    return this.chance(0.02) ? this.pick(others) : usual;
  }

  /**
   * Whether the lists of the scenario never end. Its trouble ends there, or a
   * read would hardly ever get to the last page it asks for.
   */
  private endless(): boolean {
    const endless = this.chance(0.01);
    if (endless) this.trouble = 0;
    return endless;
  }

  private times<T>(n: number, make: (i: number) => T): T[] {
    return Array.from({ length: n }, (_, i) => make(i));
  }

  private shuffled<T>(from: T[]): T[] {
    const left = [...from];
    return from.map(() => left.splice(this.int(left.length), 1)[0]);
  }

  private text(): string {
    return this.times(this.int(9), () => this.pick(characters)).join("");
  }

  /** `s` in another case, by the characters Go's EqualFold takes as equal. */
  private recased(s: string): string {
    const forms: Record<string, string[]> = {
      s: ["\u017f"],
      k: ["\u212a"],
    };
    return Array.from(s, (c) =>
      this.pick([c, c, c.toUpperCase(), ...(forms[c] ?? [])]),
    ).join("");
  }

  /** One of the many ways to write `at`. */
  private stamp({ second, nano }: Moment): string {
    const offset = this.pick([0, 0, 0, 330, -480, 840]);
    const date = new Date((second + offset * 60) * 1000);
    const digits = String(nano).padStart(9, "0");
    const fraction =
      nano === 0
        ? this.pick(["", "", ".0", ",000"])
        : `${this.pick([".", ","])}${digits}${this.pick(["", "9"])}`;
    const two = (n: number) => String(Math.floor(n)).padStart(2, "0");
    const size = Math.abs(offset);
    const zone =
      offset === 0
        ? this.pick(["Z", "Z", "+00:00", "-00:00"])
        : `${offset < 0 ? "-" : "+"}${two(size / 60)}:${two(size % 60)}`;
    const text = `${date.toISOString().slice(0, 19)}${fraction}${zone}`;
    return this.or(text, ...oddTimes);
  }

  private account(): Account | null {
    const login = this.or(this.pick(logins), "", " ", this.text());
    const type = this.or("User", "Bot", "user", "Organization", "");
    return this.or<Account | null>({ login, type }, null);
  }

  private permission() {
    return {
      permission: this.orOften(
        this.pick(["admin", "write"]),
        ...["read", "none", "", "Write", "maintain"],
      ),
      role_name: this.orOften(
        this.pick(["admin", "maintain", "write", "custom", "Read", ""]),
        ...["triage", "read", "none"],
      ),
    };
  }

  private issue(
    number: number,
    carried: string[],
    body: string | null = this.text(),
    user = this.account(),
  ) {
    return {
      number: this.or(number, 0, -1, number === 1 ? 2 : 1),
      title: this.text(),
      state: this.or("open", "closed", "OPEN", ""),
      state_reason: this.pick([null, "completed", "reopened"]),
      body,
      user,
      labels: carried.map((name) => ({ name })),
      ...this.or({}, { pull_request: {} }, { pull_request: null }),
    };
  }

  private repository() {
    return {
      owner: this.argument(
        this.pick(["octo", "Octo-2", "o"]),
        ...["", "octo-", "a--b", "o o", "octo/x", "o#1", 'é"', "octo\n"],
      ),
      repo: this.argument(
        this.pick(["widgets", ".github", "-w_1."]),
        ...["", ".", "..", "w/x", "w#8", "é", "w\n", "w%2e"],
      ),
    };
  }

  private async verify(): Promise<Scenario> {
    const number = this.argument(
      this.pick([7, 7, Number.MAX_SAFE_INTEGER]),
      ...[0, -1],
    );
    const app = this.pick([undefined, "factory-app", "sk-i", "sk-i"]);
    const body = this.text();
    const author = this.account();
    const carried = this.shuffled([
      ...this.or<string[]>([label.queued], [], ["agtk:Queued"]),
      ...this.times(this.int(3), () => this.pick(harmless)),
      ...this.or([], [label.stub], [label.needsInfo], [label.initiative]),
      ...this.or([], [label.feature], [label.deferred], [label.stub]),
    ]);

    // The first and last years Go writes with four digits, and either side of
    // the epoch, where a division rounds the other way.
    const queuedAt = {
      second: this.pick([1767268800, 1767268800, 0, -1, -62135510400]),
      nano: this.pick([0, 0, 1, 500_000_000, 999_999_999]),
    };
    const { second, nano } = queuedAt;
    const queuer =
      app && this.chance(0.6)
        ? this.orOften(
            { login: this.recased(app), type: "Bot" },
            { login: app, type: "User" },
            { login: app.replace("i", "\u0130"), type: "Bot" },
            { login: `${app}[BOT]`, type: "Bot" },
            { login: `${app}[bot][bot]`, type: "Bot" },
            { login: `x${app}`, type: "Bot" },
          )
        : this.account();
    const event = (name: string, added: boolean, at: Moment, who = queuer) => ({
      name,
      added,
      at: this.stamp(at),
      who,
    });
    const others = [...harmless, "agtk:Queued"];
    const before = this.times(this.int(4), (i) => {
      const name = this.pick([...others, label.queued, label.queued]);
      const at = { second: second - 40 + 10 * i, nano };
      return event(name, this.chance(0.5), at, this.account());
    });
    const after = this.times(this.int(3), (i) => {
      const name = this.or(this.pick(others), label.queued, "");
      const at = { second: second + i, nano };
      return event(name, this.chance(0.5), at, this.account());
    });
    const queued = event(this.or(label.queued, "agtk:Queued"), true, queuedAt);
    const inOrder = [...before, queued, ...after];
    const events = this.or(inOrder, [...inOrder].reverse(), before);

    const actor = (who: Account | null) =>
      who && { __typename: who.type, login: who.login };
    const edits = this.times(this.pick([0, 1, 1, 2, 3, 6]), () => {
      const early = { second: second - this.pick([1, 60]), nano };
      const latest = nano > 0 ? { second, nano: nano - 1 } : early;
      const at = this.orOften(
        this.pick([early, latest]),
        queuedAt,
        { second, nano: nano + 1 },
        { second: second + 1, nano: 0 },
      );
      const deletedAt = this.orOften(null, this.stamp(at));
      const editor =
        deletedAt && this.chance(0.5)
          ? null
          : this.orOften(this.account(), null);
      return {
        editedAt: this.stamp(at),
        deletedAt,
        editor: actor(editor),
        deletedBy: null,
      };
    });
    const nodes = events.map(({ name, added, at, who }) => ({
      __typename: this.or(
        added ? "LabeledEvent" : "UnlabeledEvent",
        ...["ClosedEvent", this.text()],
      ),
      createdAt: at,
      actor: actor(who),
      label: this.or<object | null>({ name }, null),
    }));

    // Where each page after the first starts.
    const cuts = (length: number) =>
      this.times(this.pick([0, 0, 1, 2]), () => this.int(length + 1)).sort(
        (a, b) => a - b,
      );
    const endless = this.endless();
    const connection = (all: object[], starts: number[], page: number) => {
      const more = endless || page < starts.length;
      return {
        totalCount: this.or(all.length, all.length + 1),
        pageInfo: {
          hasNextPage: more,
          endCursor: more ? this.or<string | null>(`${page + 1}`, "") : null,
        },
        nodes: endless ? [] : all.slice(starts[page - 1] ?? 0, starts[page]),
      };
    };
    const editCuts = cuts(edits.length);
    const nodeCuts = cuts(nodes.length);
    const lastEdit = { second: second - 1, nano };
    const trust = ({ editsCursor, timelineCursor }: Record<string, string>) => {
      const issue = {
        number: this.or(number, number - 1),
        body: this.or(body, `${body}.`),
        lastEditedAt: this.or<string | null>(this.stamp(lastEdit), null),
        author: actor(author),
        userContentEdits: timelineCursor
          ? { totalCount: this.or(edits.length, edits.length + 1) }
          : connection(edits, editCuts, Number(editsCursor ?? 0)),
        timelineItems: editsCursor
          ? { totalCount: this.or(nodes.length, nodes.length + 1) }
          : connection(nodes, nodeCuts, Number(timelineCursor ?? 0)),
      };
      const repository = this.or<object | null>({ issue }, null, {
        issue: null,
      });
      const refused = [
        [{ type: "NOT_FOUND", message: this.text() }],
        [{ type: "X", message: "NOT_FOUND: a" }],
        [{ message: "a" }, { type: "X", message: this.text() }],
      ];
      return this.or<object>(
        { data: { repository } },
        ...refused.map((errors) => ({ data: { repository }, errors })),
        { data: null },
      );
    };

    const filler = this.pick([0, 0, 0, 99, 100, 200]);
    const misnamed = this.or(-1, this.int(filler + events.length));
    const rest = [
      ...this.times(filler, () => ({ event: "closed" })),
      ...events.map(({ name, added, at, who }) => ({
        event: added ? "labeled" : "unlabeled",
        created_at: at,
        actor: who && {
          ...who,
          login: who.login + (who.type === "Bot" ? "[bot]" : ""),
        },
        label: this.or<object | null>({ name }, null),
      })),
    ].map((e, i) => ({ id: i === misnamed ? this.pick([0, 1]) : i + 1, ...e }));

    const noGraphQL = this.chance(0.4);
    const digest = await crypto.subtle.digest(
      "SHA-256",
      new TextEncoder().encode(body),
    );
    const sum = Buffer.from(digest).toString("hex");
    const given = this.chance(noGraphQL ? 0.85 : 0.4);
    const args = {
      ...this.repository(),
      number,
      trusted_app: this.argument(app, "", "-app", "factory-app[bot]", "é"),
      sha256: this.argument(
        given ? this.orOften(sum, "0".repeat(64)) : undefined,
        ...[sum.toUpperCase(), "", "0"],
      ),
    };
    return this.scenario("verify", args, ({ path, body: sent }) => {
      if (path === "/graphql") {
        if (!noGraphQL) return trust(JSON.parse(sent ?? "").variables);
        return this.or<Answer>(
          this.refusal(403, status403),
          this.refusal(403, { message: "graphql is not available" }),
          this.refusal(404, status403),
          this.refusal(403, { message: "No", errors: [status403] }),
        );
      }
      if (path.endsWith("/permission")) return this.permission();
      const page = pageOf(path);
      if (page > 0) {
        return endless
          ? this.times(100, (i) => ({ id: page * 100 + i, event: "closed" }))
          : rest.slice(page * 100 - 100, page * 100);
      }
      return this.issue(number, carried, this.or(body, null), author);
    });
  }

  private setState(): Scenario {
    const names = [...labels().map(({ name }) => name), "bug", "agtk:Queued"];
    const carried = this.shuffled(names).slice(0, this.int(names.length));
    const targets = [
      ...stateLabels.filter(
        (name) => ![label.queued, label.blocked].some((n) => n === name),
      ),
      label.needsInfo,
      "none",
    ];
    const args = {
      owner: "octo",
      repo: "widgets",
      number: this.or(7, 0, -1),
      to: this.or(
        this.pick(targets),
        ...[label.queued, label.blocked, "", "None", this.text()],
      ).toWellFormed(),
    };
    return this.scenario("state", args, ({ method }) =>
      method === "GET"
        ? this.issue(args.number, carried)
        : this.chance(0.15)
          ? this.failure()
          : [],
    );
  }

  private list(): Scenario {
    const kinds = [label.initiative, label.feature, label.deferred];
    const count = this.pick([0, 1, 3, 6, 6, 27, 50]);
    const everywhere = this.pick(stateLabels);
    const issues = this.shuffled(
      this.times(count, (i) => {
        const carried = this.times(this.int(4), () =>
          this.pick([...stateLabels, label.stub, label.needsInfo, "bug"]),
        );
        if (this.chance(0.15)) carried.push(this.pick(kinds));
        if (this.chance(0.3)) carried.push(label.backlogItem);
        return this.issue(i + 1, [...carried, everywhere]);
      }),
    );
    const endless = this.endless();
    return this.scenario("list", this.repository(), ({ path }) => {
      if (path.endsWith("/parent")) {
        return this.chance(0.5)
          ? this.refusal(404, { message: "Not Found" })
          : this.issue(this.int(9) + 1, []);
      }
      const page = pageOf(path);
      if (path.includes("/blocked_by")) {
        const some = page > 1 || this.chance(0.95) ? this.int(4) : 25;
        return this.times(some, () => ({
          ...this.issue(this.int(99) + 1, []),
          state: this.or("closed", "open", "Closed"),
          state_reason: this.or("completed", "not_planned", null as never),
        }));
      }
      const url = new URL(path, "https://api.github.com");
      const wanted = url.searchParams.get("labels");
      const found = issues.filter(({ labels }) =>
        labels.some(({ name }) => name === wanted),
      );
      if (endless && found.length > 0) return this.times(25, () => found[0]);
      return found.slice(page * 25 - 25, page * 25);
    });
  }

  /** A scenario whose answers are now and then failed, altered or cut. */
  private scenario(
    command: string,
    args: Step["arguments"],
    answer: (request: GitHubRequest) => unknown,
  ): Scenario {
    return {
      command,
      arguments: args,
      respond: (request) => {
        const given = answer(request);
        const usual: Answer =
          given instanceof Refusal ? given : { status: 200, value: given };
        const rare = () => this.chance(this.trouble / 6);
        const { status, headers, value } = rare() ? this.failure() : usual;
        let text = JSON.stringify(rare() ? this.altered(value) : value);
        if (rare()) text = this.damaged(text);
        const { method, path, body } = request;
        return {
          method,
          path,
          ...(body && { request: JSON.parse(body) }),
          status,
          headers,
          ...carry(text),
          // Leaves the end of the answer, or all of it, past what is read.
          ...(this.chance(this.trouble / 40) && {
            leading_spaces: maxBody - this.int(text.length + 2),
          }),
        };
      },
    };
  }

  private refusal(status: number, value: unknown): Refusal {
    const seconds = [
      "0",
      "60",
      "1767312060",
      "",
      "x",
      "+5",
      "-1",
      "9".repeat(20),
    ];
    const headers: Record<string, string> = {};
    if (this.chance(0.3)) {
      headers["x-ratelimit-remaining"] = this.pick(["0", "0", "5"]);
    }
    if (this.chance(0.3)) headers["X-RateLimit-Reset"] = this.pick(seconds);
    if (this.chance(0.2)) headers["Retry-After"] = this.pick(seconds);
    return new Refusal(status, value, headers);
  }

  private failure(): Refusal {
    const details = [
      { resource: "Label", field: "name", code: "invalid" },
      { resource: "Label" },
      { message: this.text() },
      {},
      "s",
    ];
    const value = this.pick<unknown>([
      { message: "Not Found" },
      { message: this.text() },
      { message: "No", errors: [this.pick(details), this.pick(details)] },
      this.text(),
      [1],
    ]);
    const statuses = [300, 304, 400, 401, 403, 403, 403, 404, 404, 422, 500];
    return this.refusal(this.pick(statuses), value);
  }

  /** `value` with one of its members, at any depth, replaced or renamed. */
  private altered(value: unknown): unknown {
    const root = { value: structuredClone(value) };
    const places: [Record<string, unknown>, string][] = [];
    const walk = (node: object) => {
      for (const [key, member] of Object.entries(node)) {
        places.push([node as Record<string, unknown>, key]);
        if (member !== null && typeof member === "object") walk(member);
      }
    };
    walk(root);
    const [holder, key] = this.pick(places);
    const odd = () => {
      // The package reads an issue number past 2^53 as another one.
      const number = key === "number" ? "3" : this.pick(oddNumbers);
      return this.pick<unknown>([
        ...[null, true, 0, -3, 1.5, rawJSON("-0"), rawJSON(number)],
        ...["", this.text(), this.pick(oddTimes), [], {}, [null], [{}]],
        ...[{ login: "alice" }, { name: 1 }, [[]]],
      ]);
    };
    const renamed = this.pick([
      this.recased(key),
      key.toUpperCase(),
      key.replace("_", ""),
    ]);
    const change = this.int(Array.isArray(holder) ? 1 : 4);
    if (change === 0) holder[key] = odd();
    if (change === 1) delete holder[key];
    // Go reads a member under any case, and the last of two.
    if (change === 2) holder[renamed] = odd();
    if (change === 3 && renamed !== key) {
      holder[renamed] = holder[key];
      delete holder[key];
    }
    return root.value ?? null;
  }

  /** `text` cut short, or with one place in it overwritten. */
  private damaged(text: string): string {
    const at = this.int(text.length + 1);
    const junk = this.pick([
      ...['"', "\\", "\\u", "\\x", "\\ud83d", "\\u12", "{", "}", "[", "]"],
      ...[",", ":", "-", "1.", "e", "n", "t", " ", "\n", "`", "é", "\u{1f600}"],
    ]);
    return this.pick([
      text.slice(0, at),
      text.slice(0, at) + junk + text.slice(at),
      text.slice(0, at) + junk + text.slice(at + 1),
    ]).toWellFormed();
  }
}

/** An answer that is not a success. */
class Refusal implements Answer {
  constructor(
    readonly status: number,
    readonly value: unknown,
    readonly headers: Record<string, string>,
  ) {}
}

const pageOf = (path: string) =>
  Number(new URL(path, "https://api.github.com").searchParams.get("page"));

/** An answer as the contract has it: as `text` only when `body` would not do. */
function carry(text: string): Pick<Exchange, "body" | "text"> {
  try {
    const body = JSON.parse(text);
    if (JSON.stringify(body) === text) return { body };
  } catch {
    // Not JSON.
  }
  return { text };
}
