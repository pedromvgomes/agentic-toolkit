// biome-ignore-all lint/correctness/noNodejsModules: this test runs in Node, where it spawns the Go toolkit and reads files
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { env } from "node:process";
import { isDeepStrictEqual } from "node:util";
import { expect, it } from "vitest";
import {
  call,
  GitHubError,
  type RequestFunction,
} from "../src/github/client.js";
import { raw } from "../src/github/gojson.js";
import { pathEscape } from "../src/github/gostring.js";
import { Reader } from "../src/github/reader.js";
import {
  labels,
  list,
  type Reason,
  retiredLabels,
  StateError,
  type StateStore,
  setState,
  verify,
} from "../src/index.js";
import type { Case, Exchange, Step } from "../test/contract.js";
import { Generator, type Scenario } from "./generate.js";

const count = 4000;
const toolkit = join(import.meta.dirname, "../../../../toolkit");

type Answer = Step["expect"];

/**
 * A store that writes, and words its failures, as agtk's does: only GitHub's
 * refusal of a write is one, and what it says of a write it made is not read.
 */
function store(request: RequestFunction, slug: string): StateStore {
  const [owner, repo] = slug.split("/");
  const write = async (method: string, path: string, body?: string) => {
    try {
      // The request type has no DELETE: the package never makes one.
      await call(request, method as "POST", path, raw, body);
    } catch (err) {
      if (!(err instanceof GitHubError)) return;
      if (method !== "DELETE" || err.status !== 404) throw err;
    }
  };
  const path = (n: number) => `/repos/${slug}/issues/${n}/labels`;
  return {
    readItemLabels: async (n) =>
      (await new Reader(request, owner, repo).readIssue(n)).labels,
    addLabel: (n, label) =>
      write("POST", path(n), JSON.stringify({ labels: [label] })),
    removeLabel: (n, label) =>
      write("DELETE", `${path(n)}/${pathEscape(label)}`),
  };
}

function run(request: RequestFunction, { command, arguments: a }: Scenario) {
  const { owner = "", repo = "", number = 0, to = "" } = a;
  switch (command) {
    case "labels":
      return a.retired ? retiredLabels() : labels();
    case "list":
      return list(request, { owner, repo });
    case "state":
      return setState(store(request, `${owner}/${repo}`), number, to);
    default: {
      const { trusted_app: trustedApp, sha256 } = a;
      return verify(request, { owner, repo, number, trustedApp, sha256 });
    }
  }
}

/** The package's answer, and every request it made on the way. */
async function answer(scenario: Scenario) {
  const github: Exchange[] = [];
  const request: RequestFunction = async (sent) => {
    const exchange = scenario.respond(sent);
    github.push(exchange);
    const { status, headers, body, text, leading_spaces = 0 } = exchange;
    const bytes = new TextEncoder().encode(
      " ".repeat(leading_spaces) + (text ?? JSON.stringify(body)),
    );
    return { status, headers: new Headers(headers), body: bytes };
  };
  let expected: Answer;
  try {
    expected = { result: await run(request, scenario) };
  } catch (err) {
    const { message } = err as Error;
    expected = { error: message };
    if (err instanceof StateError) expected.result = err.result;
  }
  return { github, answer: JSON.parse(JSON.stringify(expected)) as Answer };
}

/** Go's answer in the words of the package, where the contract parts them. */
function reworded({ command, arguments: a }: Step, go: Answer): Answer {
  const slug = `${a.owner}/${a.repo}`;
  const own =
    command === "list"
      ? go.error?.replace(
          `list the backlog of ${slug} with the token in GH_TOKEN: `,
          "",
        )
      : command === "state"
        ? go.error?.replace(`"${slug}#`, '"#')
        : go.error;
  return own === undefined ? go : { ...go, error: own };
}

it("answers random cases as the Go code does", {
  timeout: 600_000,
}, async () => {
  const seed = Number(
    env.AGTK_RULES_SEED ?? Math.floor(Math.random() * 2 ** 32),
  );
  console.log(`seed ${seed}: set AGTK_RULES_SEED to it to repeat this run`);
  const reached: Record<Reason | "trusted" | "trusted by hash", number> = {
    trusted: 0,
    "trusted by hash": 0,
    "issue-unreadable": 0,
    "history-unreadable": 0,
    "graphql-unavailable": 0,
    "permission-unreadable": 0,
    "pull-request": 0,
    closed: 0,
    stub: 0,
    "needs-info": 0,
    "not-a-backlog-item": 0,
    "not-queued": 0,
    "no-queued-event": 0,
    "label-actor-untrusted": 0,
    "author-deleted": 0,
    "author-lacks-write": 0,
    "editor-deleted": 0,
    "editor-lacks-write": 0,
    "revision-deleted": 0,
    "edited-after-queued": 0,
    "body-hash-mismatch": 0,
  };

  const dir = mkdtempSync(join(tmpdir(), "agtk-rules-"));
  try {
    const generator = new Generator(seed);
    const cases: { name: string; step: Step; answer: Answer }[] = [];
    for (let i = 0; i < count; i++) {
      const scenario = await generator.next();
      const { github, answer: own } = await answer(scenario);
      const step = {
        command: scenario.command,
        arguments: scenario.arguments,
        clock: "2026-01-02T00:00:00Z",
        github,
        expect: {},
      };
      const name = `${String(i).padStart(5, "0")}.json`;
      const written: Case = { description: `Seed ${seed}.`, steps: [step] };
      writeFileSync(join(dir, name), JSON.stringify(written));
      cases.push({ name, step, answer: own });
      if (step.command === "verify" && own.result) {
        const { reason } = own.result as { reason?: Reason };
        const byHash = github.some(({ path }) => path.includes("/events?"));
        reached[reason ?? (byHash ? "trusted by hash" : "trusted")]++;
      }
    }

    const go = spawnSync(
      "go",
      [
        "test",
        "-count=1",
        "-run=^TestAnswerGeneratedCases$",
        "./internal/rulescontract",
      ],
      {
        cwd: toolkit,
        env: { ...env, AGTK_RULES_CASES: dir },
        encoding: "utf8",
        maxBuffer: 1 << 30,
      },
    );
    const said = `${go.error ?? ""}${go.stdout}${go.stderr}`;
    let answers: Record<string, Answer>;
    try {
      answers = JSON.parse(readFileSync(join(dir, "answers"), "utf8"));
    } catch {
      throw new Error(`Go answered nothing: ${said}`);
    }
    for (const { name, step, answer: own } of cases) {
      const theirs = answers[name];
      if (theirs && isDeepStrictEqual(own, reworded(step, theirs))) continue;
      // Go gives no answer when it makes other requests than the package.
      const why = theirs ? "" : said.slice(said.indexOf(`/${name} `));
      const wanted = JSON.stringify({ ...step, expect: theirs });
      throw new Error(
        `seed ${seed}, case ${name}: the package answered ${JSON.stringify(own)}\nto the step, which has the answer of Go: ${wanted}\n${why.slice(0, 2000)}`,
      );
    }
    expect(go.status, said).toBe(0);
  } finally {
    rmSync(dir, { recursive: true });
  }
  console.log(reached);
  const missed = Object.entries(reached).filter(([, times]) => times === 0);
  expect(missed, `seed ${seed} reached too little`).toEqual([]);
});
