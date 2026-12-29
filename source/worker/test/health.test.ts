import { env, exports } from "cloudflare:workers";
import { afterEach, describe, expect, it, vi } from "vitest";

async function call(path: string, method = "GET") {
  const response = await exports.default.fetch(
    new Request(`https://worker.test${path}`, { method }),
  );
  return {
    status: response.status,
    body: await response.json(),
    cache: response.headers.get("Cache-Control"),
    allow: response.headers.get("Allow"),
  };
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("GET /health", () => {
  it("answers ok when the database answers", async () => {
    expect(await call("/health")).toEqual({
      status: 200,
      body: { status: "ok" },
      cache: "no-store",
      allow: null,
    });
  });

  it("answers unavailable, without the cause, when the database fails", async () => {
    vi.spyOn(env.DB, "prepare").mockImplementation(() => {
      throw new Error("D1_ERROR: secret detail");
    });
    const log = vi.spyOn(console, "error").mockImplementation(() => {});

    expect(await call("/health")).toEqual({
      status: 503,
      body: { status: "unavailable" },
      cache: "no-store",
      allow: null,
    });
    expect(log).toHaveBeenCalledOnce();
  });
});

describe("routing", () => {
  it("answers 404 for an unknown path", async () => {
    expect(await call("/nope")).toEqual({
      status: 404,
      body: { status: "not_found" },
      cache: "no-store",
      allow: null,
    });
  });

  it("answers 405 for a known path with another method", async () => {
    expect(await call("/health", "POST")).toEqual({
      status: 405,
      body: { status: "method_not_allowed" },
      cache: "no-store",
      allow: "GET",
    });
  });
});
