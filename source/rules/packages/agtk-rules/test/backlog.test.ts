import { describe, expect, it } from "vitest";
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
  retiredLabels,
  StateError,
  type StateStore,
  setState,
} from "../src/index.js";
import { cases, type Step, serve } from "./contract.js";

const steps = Object.entries(cases).flatMap(([name, { steps }]) =>
  steps.flatMap((step, i) =>
    ["labels", "list", "state"].includes(step.command)
      ? [{ name: `${name} step ${i + 1}`, step }]
      : [],
  ),
);

/** A store that writes, and words its failures, as agtk's does. */
function store(
  request: RequestFunction,
  owner: string,
  repo: string,
): StateStore {
  const reader = new Reader(request, owner, repo);
  const path = (n: number) => `/repos/${owner}/${repo}/issues/${n}/labels`;
  return {
    readItemLabels: async (n) => (await reader.readIssue(n)).labels,
    addLabel: async (n, label) => {
      const body = JSON.stringify({ labels: [label] });
      await call(request, "POST", path(n), raw, body);
    },
    removeLabel: async (n, label) => {
      const one = `${path(n)}/${pathEscape(label)}`;
      try {
        // The request type has no DELETE: the package never makes one.
        await call(request, "DELETE" as "POST", one, raw);
      } catch (err) {
        if (!(err instanceof GitHubError && err.status === 404)) throw err;
      }
    },
  };
}

async function answer(request: RequestFunction, step: Step) {
  const { owner = "", repo = "", number = 0, to = "" } = step.arguments;
  try {
    switch (step.command) {
      case "labels":
        return {
          result: step.arguments.retired ? retiredLabels() : labels(),
        };
      case "list":
        return { result: await list(request, { owner, repo }) };
      default: {
        const moves = store(request, owner, repo);
        return { result: await setState(moves, number, to) };
      }
    }
  } catch (err) {
    const { message } = err as Error;
    if (!(err instanceof StateError)) return { error: message };
    return { result: err.result, error: message };
  }
}

/** What the package says of a step: agtk names its token, which it has none. */
function want({ command, arguments: a, expect: expected }: Step) {
  if (command !== "list" || !expected.error) return expected;
  const prefix = `list the backlog of ${a.owner}/${a.repo} with the token in GH_TOKEN: `;
  return { ...expected, error: expected.error.replace(prefix, "") };
}

describe("labels, list and state", () => {
  it.each(steps)("$name", async ({ step }) => {
    const { request, left } = serve(step.github);
    expect(await answer(request, step)).toEqual(want(step));
    expect(left).toEqual([]);
  });

  it.each([
    [0, "must be a positive integer"],
    [1.5, "must be a positive integer"],
    [2 ** 53, "is out of range"],
  ])("refuses to move the number %d", async (number, why) => {
    const { request } = serve([]);
    await expect(
      setState(store(request, "octo", "widgets"), number, "none"),
    ).rejects.toThrow(
      `"#${number}" is not a backlog item: the issue number ${why}`,
    );
  });
});
