// The arguments of the backlog commands, refused in agtk's own words. They end
// up in request paths, so what GitHub does not allow is refused, not escaped.

import { quote } from "./github/gostring.js";

const ownerPattern = /^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?$/;
const repoPattern = /^[A-Za-z0-9._-]+$/;
const numberPattern = /^[1-9][0-9]*$/;
const appPattern = ownerPattern;
const sha256Pattern = /^[0-9a-f]{64}$/;

/** Splits `s` at the first `separator`; the second part is absent without one. */
function cut(s: string, separator: string): [string, string | undefined] {
  const i = s.indexOf(separator);
  return i < 0 ? [s, undefined] : [s.slice(0, i), s.slice(i + 1)];
}

function isRepository(slug: string): boolean {
  const [owner, repo = ""] = cut(slug, "/");
  return (
    ownerPattern.test(owner) &&
    repoPattern.test(repo) &&
    repo !== "." &&
    repo !== ".."
  );
}

/** Refuses what does not name one issue of one repository. */
export function checkItem(owner: string, repo: string, number: number): void {
  // Read as the one text agtk is given, so each refusal is the one agtk makes.
  const item = `${owner}/${repo}#${number}`;
  const refuse = (why: string) =>
    new Error(`${quote(item)} is not a backlog item: ${why}`);
  const [slug, digits = ""] = cut(item, "#");
  if (!isRepository(slug)) throw refuse("want owner/repo#N");
  if (!numberPattern.test(digits)) {
    throw refuse("the issue number must be a positive integer");
  }
  // Past 2^53 a number may already stand for another one.
  if (!Number.isSafeInteger(number)) {
    throw refuse("the issue number is out of range");
  }
}

/** Refuses an App slug that is set and is none. */
export function checkTrustedApp(slug: string | undefined): void {
  if (slug && !appPattern.test(slug)) {
    throw new Error(
      `--trusted-app ${quote(slug)} is not an App slug: name the App as it appears in its URL, without "[bot]"`,
    );
  }
}

/**
 * Refuses a hash that is given and is none. An empty one is a value the caller
 * failed to fill in, and must not read as no hash.
 */
export function checkSHA256(hash: string | undefined): void {
  if (hash !== undefined && !sha256Pattern.test(hash)) {
    throw new Error(
      `--sha256 ${quote(hash)} is not a SHA-256: want 64 lower-case hex digits`,
    );
  }
}
