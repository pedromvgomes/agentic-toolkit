import { describe, expect, it } from "vitest";
import { type RequestFunction, verify } from "../src/index.js";
import { cases, type Step, serve } from "./contract.js";

const steps = Object.entries(cases).flatMap(([name, { steps }]) =>
  steps.flatMap((step, i) =>
    step.command === "verify" ? [{ name: `${name} step ${i + 1}`, step }] : [],
  ),
);

async function answer(request: RequestFunction, { arguments: a }: Step) {
  const { owner = "", repo = "", number = 0, trusted_app, sha256 } = a;
  try {
    const args = { owner, repo, number, trustedApp: trusted_app, sha256 };
    return { result: await verify(request, args) };
  } catch (err) {
    return { error: (err as Error).message };
  }
}

describe("verify", () => {
  it("runs in workerd", () => {
    expect(navigator.userAgent).toBe("Cloudflare-Workers");
  });

  it.each(steps)("$name", async ({ step }) => {
    const { request, left } = serve(step.github);
    expect(await answer(request, step)).toEqual(step.expect);
    expect(left).toEqual([]);
  });

  it.each([
    [1.5, "must be a positive integer"],
    [Number.NaN, "must be a positive integer"],
    [2 ** 53, "is out of range"],
  ])("refuses the number %d", async (number, why) => {
    const { request } = serve([]);
    await expect(
      verify(request, { owner: "octo", repo: "widgets", number }),
    ).rejects.toThrow(
      `"octo/widgets#${number}" is not a backlog item: the issue number ${why}`,
    );
  });
});
