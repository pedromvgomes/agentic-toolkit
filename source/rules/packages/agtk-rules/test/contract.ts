/// <reference types="vite/client" />
import { expect } from "vitest";
import type { RequestFunction } from "../src/github/client.js";

/** A shared case, whose format contracts/agtk-rules/README.md documents. */
export interface Case {
  description: string;
  steps: Step[];
}

export interface Step {
  command: string;
  arguments: {
    owner?: string;
    repo?: string;
    number?: number;
    trusted_app?: string;
    sha256?: string;
    to?: string;
    retired?: boolean;
  };
  github: Exchange[];
  expect: { result?: unknown; error?: string };
}

export interface Exchange {
  method: string;
  path: string;
  request?: Record<string, unknown>;
  status: number;
  headers?: Record<string, string>;
  body?: unknown;
  text?: string;
  leading_spaces?: number;
}

/** Every shared case, by file name. */
export const cases = Object.fromEntries(
  Object.entries(
    import.meta.glob<Case>(
      "../../../../../contracts/agtk-rules/v1/backlog/*.json",
      { eager: true, import: "default" },
    ),
  ).map(([path, c]) => [path.replace(/^.*\//, ""), c]),
);

const decoded = (path: string) => {
  const url = new URL(path, "https://api.github.com");
  return [decodeURIComponent(url.pathname), [...url.searchParams].sort()];
};

/** Answers requests from `exchanges`, in order; `left` are those not made. */
export function serve(exchanges: Exchange[]) {
  const left = [...exchanges];
  const request: RequestFunction = async ({ method, path, body }) => {
    const next = left.shift();
    if (!next) throw new Error(`unlisted request: ${method} ${path}`);
    expect([method, ...decoded(path)]).toEqual([
      next.method,
      ...decoded(next.path),
    ]);
    if (next.request) {
      expect(JSON.parse(body ?? "null")).toMatchObject(next.request);
    }
    const spaces = " ".repeat(next.leading_spaces ?? 0);
    const text = next.text ?? JSON.stringify(next.body) ?? "";
    return {
      status: next.status,
      headers: new Headers(next.headers),
      body: new TextEncoder().encode(spaces + text),
    };
  };
  return { request, left };
}
