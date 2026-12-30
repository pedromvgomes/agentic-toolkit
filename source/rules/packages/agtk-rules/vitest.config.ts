import { cloudflareTest } from "@cloudflare/vitest-plugin";
import { defineConfig } from "vitest/config";

export default defineConfig({
  test: {
    projects: [
      {
        plugins: [
          cloudflareTest({
            // The test run has no Cloudflare account to reach.
            remoteBindings: false,
            miniflare: { compatibilityDate: "2026-12-16" },
          }),
        ],
        test: { name: "workerd", include: ["test/**/*.test.ts"] },
      },
      {
        // The comparison with the Go code spawns it, which needs Node.
        test: {
          name: "compare",
          environment: "node",
          include: ["compare/**/*.test.ts"],
        },
      },
    ],
  },
});
