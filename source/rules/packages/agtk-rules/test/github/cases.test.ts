import { describe, expect, it } from "vitest";
import { ReadError } from "../../src/github/client.js";
import { Reader } from "../../src/github/reader.js";
import { cases, type Step, serve } from "../contract.js";

/** Makes the read that starts with a request for `path`. */
function read(reader: Reader, path: string): Promise<unknown> {
  const url = new URL(path, "https://api.github.com");
  const [, , , , kind, name, ...rest] = url.pathname
    .split("/")
    .map(decodeURIComponent);
  const number = Number(name);
  if (url.pathname === "/graphql") return reader.readIssueTrust(7);
  if (kind === "collaborators") return reader.readPermission(name);
  if (name === undefined) {
    return reader.readLabelledIssues(url.searchParams.get("labels") ?? "");
  }
  switch (rest[0]) {
    case undefined:
      return reader.readIssue(number);
    case "events":
      return reader.readLabelEvents(number);
    case "dependencies":
      return reader.readPredecessors(number);
    case "parent":
      return reader.readParentOfVisibleIssue(number);
  }
  throw new Error(`no read starts with ${path}`);
}

/** What Go says of a step that failed, and undefined for one that did not. */
function failure({ expect: { result, error } }: Step): string | undefined {
  const refusal = result as { kind?: string; message?: string } | undefined;
  if (refusal?.kind !== "could-not-determine") return error;
  // These two are refused on a record that was read.
  if (refusal.message?.endsWith("with no time")) return undefined;
  return refusal.message;
}

// `state` reads its item through the caller's store.
const steps = Object.entries(cases).flatMap(([name, { steps }]) =>
  steps
    .filter((s) => s.command !== "state" && s.github.length > 0)
    .map((step, i) => ({ name: `${name} step ${i + 1}`, step })),
);

describe("the reads of the shared cases", () => {
  it("finds them", () => expect(steps.length).toBeGreaterThan(90));

  it.each(steps)("$name", async ({ step }) => {
    const { request, left } = serve(step.github);
    const { owner = "", repo = "" } = step.arguments;
    const reader = new Reader(request, owner, repo);
    let failed = "";
    while (left.length > 0) {
      try {
        await read(reader, left[0].path);
      } catch (err) {
        const blocked =
          err instanceof ReadError && err.refusal === "graphql-unavailable";
        failed = (err as Error).message;
        if (blocked && left.length > 0) {
          failed = "";
          continue;
        }
        expect(left).toEqual([]);
      }
    }
    const want = failure(step);
    if (want?.endsWith("no login to read a permission for")) {
      await expect(reader.readPermission("\u0085 ")).rejects.toThrow(
        /^no login to read a permission for$/,
      );
    } else if (want === undefined) {
      expect(failed).toBe("");
    } else {
      expect(failed).not.toBe("");
      expect(want.endsWith(`: ${failed}`), `${want}\n${failed}`).toBe(true);
    }
  });
});
