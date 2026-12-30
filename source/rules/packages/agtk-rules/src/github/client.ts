import type { Type } from "./gojson.js";
import { decode, parse, raw, slice, string, unnamed } from "./gojson.js";
import { decodeUtf8, trimSpace } from "./gostring.js";

/** One call to GitHub's API, without authentication. */
export interface GitHubRequest {
  method: "GET" | "POST";
  /** The path and query, to be added to https://api.github.com as it is. */
  path: string;
  headers: Record<string, string>;
  body?: string;
}

export interface GitHubResponse {
  status: number;
  /** Looks a header up without regard to case, as `Headers` does. */
  headers: { get(name: string): string | null };
  body: Uint8Array;
}

/**
 * Makes one call to GitHub. The caller adds the authentication, follows
 * redirects as `fetch` does, bounds how long it waits, and throws when no
 * answer arrived. Every answer is GitHub's own, current for this call and never
 * from a cache: the package judges what it is given and cannot tell.
 */
export type RequestFunction = (
  request: GitHubRequest,
) => Promise<GitHubResponse>;

/** A refusal GitHub made. */
export class GitHubError extends Error {
  constructor(
    readonly status: number,
    method: string,
    path: string,
    /** What GitHub said of it, empty when it said nothing. */
    readonly detail: string,
    /** Whether it was a rate limit rather than a judgement of the request. */
    readonly rateLimited: boolean,
  ) {
    const what = `GitHub answered ${status} to ${method} ${path}`;
    super(detail === "" ? what : `${what}: ${detail}`);
  }
}

const refusals = {
  "not-found": "GitHub reports no such resource, or none this token can see",
  forbidden: "GitHub refused this token access",
  "graphql-unavailable":
    "GitHub's GraphQL API is not available from this network, and an issue's edit history is exposed nowhere else",
};

/** A failed read a caller tells apart from the others. */
export class ReadError extends Error {
  constructor(
    readonly refusal: keyof typeof refusals,
    override readonly cause: Error,
  ) {
    super(`${refusals[refusal]}: ${cause.message}`);
  }
}

/** Marks a refusal of a read, and leaves every other failure as it is. */
export function classify(err: unknown): unknown {
  if (!(err instanceof GitHubError)) return err;
  if (err.status === 404) return new ReadError("not-found", err);
  // GitHub answers an exhausted rate limit with 403 too, which says nothing
  // about the token.
  if (err.status === 403 && !err.rateLimited) {
    return new ReadError("forbidden", err);
  }
  return err;
}

/**
 * How much of an answer is read. A longer one is cut, which leaves JSON that
 * does not parse, so a list is refused rather than returned short.
 */
const maxBody = 1 << 20;

/** Makes one call and reads the answer as `type`. */
export async function call<T>(
  request: RequestFunction,
  method: GitHubRequest["method"],
  path: string,
  type: Type<T>,
  body?: string,
): Promise<T> {
  const headers: Record<string, string> = {
    Accept: "application/vnd.github+json",
    "X-GitHub-Api-Version": "2022-11-28",
    "User-Agent": "agtk-rules",
  };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  let response: GitHubResponse;
  try {
    response = await request({ method, path, headers, body });
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    throw new Error(`${method} ${path}: ${message}`, { cause: err });
  }
  const answer = response.body.subarray(0, maxBody);
  if (response.status >= 300) {
    throw new GitHubError(
      response.status,
      method,
      path,
      apiMessage(answer),
      rateLimited(response.headers),
    );
  }
  return readAnswer(`${method} ${path}`, () => decode(type, parse(answer)));
}

function readAnswer<T>(what: string, read: () => T): T {
  try {
    return read();
  } catch (err) {
    const { message } = err as Error;
    throw new Error(`read GitHub's answer to ${what}: ${message}`);
  }
}

const errorBody = unnamed("Message Errors", {
  message: string,
  errors: slice(
    unnamed("Resource Field Code Message", {
      resource: string,
      field: string,
      code: string,
      message: string,
    }),
  ),
});

/** What an error body says, or the body itself when it is another shape. */
function apiMessage(body: Uint8Array): string {
  try {
    const { message, errors } = decode(errorBody, parse(body));
    if (message !== "") {
      const details = errors.map(
        (e) => e.message || trimSpace(`${e.resource} ${e.field} ${e.code}`),
      );
      return [message, ...details.filter((d) => d !== "")].join("; ");
    }
  } catch {
    // The body is not JSON of the documented shape.
  }
  return trimSpace(decodeUtf8(body).toWellFormed());
}

/**
 * Whether a refusal was a rate limit. GitHub answers 403 to an exhausted limit
 * and to a missing permission alike, and only the headers tell them apart. A
 * secondary limit sends Retry-After and no remaining count.
 */
function rateLimited(headers: GitHubResponse["headers"]): boolean {
  const name =
    headers.get("X-RateLimit-Remaining") === "0"
      ? "X-RateLimit-Reset"
      : "Retry-After";
  const value = headers.get(name) ?? "";
  return (
    /^[+-]?\d+$/.test(value) &&
    BigInt.asIntN(64, BigInt(value)) === BigInt(value)
  );
}

const envelope = unnamed("Data Errors", {
  data: raw,
  errors: slice(unnamed("Type Message", { type: string, message: string })),
});

/** A refusal GitHub made inside a 200, which is how GraphQL refuses a query. */
export class GraphQLError extends Error {
  constructor(
    operation: string,
    readonly messages: string[],
  ) {
    super(`GitHub refused the ${operation} query: ${messages.join("; ")}`);
  }
}

/** Runs one GraphQL query and reads its data as `type`. */
export async function graphql<T>(
  request: RequestFunction,
  operation: string,
  query: string,
  variables: Record<string, unknown>,
  type: Type<T>,
): Promise<T> {
  const body = JSON.stringify({ query, variables });
  const { data, errors } = await call(
    request,
    "POST",
    "/graphql",
    envelope,
    body,
  );
  if (errors.length > 0) {
    throw new GraphQLError(
      operation,
      errors.map((e) =>
        e.type === "" ? e.message : `${e.type}: ${e.message}`,
      ),
    );
  }
  if (data.kind === "null") {
    throw new GraphQLError(operation, ["the answer carried no data"]);
  }
  return readAnswer(`the ${operation} query`, () => decode(type, data));
}
