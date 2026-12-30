import { describe, expect, it } from "vitest";
import { packageName } from "../src/index.js";

describe("agtk-rules", () => {
  it("runs in workerd", () => {
    expect(navigator.userAgent).toBe("Cloudflare-Workers");
    expect(packageName).toBe("agtk-rules");
  });
});
