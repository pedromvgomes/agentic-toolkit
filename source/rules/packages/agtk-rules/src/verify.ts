import { checkItem, checkSHA256, checkTrustedApp } from "./arguments.js";
import { ReadError, type RequestFunction } from "./github/client.js";
import { equalFold, quote, toLower } from "./github/gostring.js";
import { formatTime, zeroTime } from "./github/gotime.js";
import {
  type Actor,
  canWrite,
  type Issue,
  type LabelEvent,
  Reader,
} from "./github/reader.js";
import { isPlanningKind, label } from "./labels.js";

export interface VerifyArguments {
  owner: string;
  repo: string;
  number: number;
  /**
   * The slug of the App whose agtk:queued label is trusted. Without it, only
   * accounts with write access are.
   */
  trustedApp?: string;
  /**
   * The hash a full verification of this body gave whoever started the run. It
   * stands in for the edit history where the network refuses GraphQL, so one
   * computed from the body proves nothing (ADR 0064).
   */
  sha256?: string;
}

/** A trusted item's work: the body as verified, and the SHA-256 of its bytes. */
export interface Verified {
  repo: string;
  number: number;
  sha256: string;
  body: string;
}

/** Reasons a read failed: nothing about the item was learned. */
const undetermined = [
  "issue-unreadable",
  "history-unreadable",
  "graphql-unavailable",
  "permission-unreadable",
] as const;

type Undetermined = (typeof undetermined)[number];

/** Why an item was refused. */
export type Reason =
  | Undetermined
  | "pull-request"
  | "closed"
  | "stub"
  | "needs-info"
  | "not-a-backlog-item"
  | "not-queued"
  | "no-queued-event"
  | "label-actor-untrusted"
  | "author-deleted"
  | "author-lacks-write"
  | "editor-deleted"
  | "editor-lacks-write"
  | "revision-deleted"
  | "edited-after-queued"
  | "body-hash-mismatch";

export interface Refused {
  repo: string;
  number: number;
  /** A read that failed, or a record that shows the item fails a condition. */
  kind: "could-not-determine" | "not-trusted";
  reason: Reason;
  /** What was found, for a person. Logins from GitHub are quoted in it. */
  message: string;
}

/** Ends a verification that does not hand the item over. */
class Refusal extends Error {
  constructor(
    readonly reason: Reason,
    message: string,
  ) {
    super(message);
  }
}

/** Waits for a read, and refuses with `reason` when it fails. */
async function answered<T>(
  read: Promise<T>,
  reason: Undetermined,
  what: string,
): Promise<T> {
  try {
    return await read;
  } catch (err) {
    throw new Refusal(reason, `could not read ${what}: ${messageOf(err)}`);
  }
}

const messageOf = (err: unknown) => (err as Error).message;

/**
 * Decides whether an issue may be acted on, as `agtk backlog verify` does (ADR
 * 0028). It is trusted only when all of these hold:
 *
 * 1. The body is the work: no comment is read.
 * 2. The author and every editor of the body have write access now.
 * 3. The latest agtk:queued label was applied by the trusted App or by an
 *    account with write access.
 * 4. No edit of the body is at or after that label.
 *
 * The result is worth what `request` answers: a stored permission or history can
 * make it accept an item agtk refuses (ADR 0077).
 *
 * It throws on an argument agtk refuses, and gives every failed read as a
 * refusal.
 */
export async function verify(
  request: RequestFunction,
  { owner, repo, number, trustedApp, sha256 }: VerifyArguments,
): Promise<Verified | Refused> {
  checkSHA256(sha256);
  checkItem(owner, repo, number);
  checkTrustedApp(trustedApp);
  const slug = `${owner}/${repo}`;
  const reader = new Reader(request, owner, repo);
  const verification = new Verification(
    reader,
    `${slug}#${number}`,
    trustedApp,
    sha256,
  );
  try {
    return { repo: slug, number, ...(await verification.run(number)) };
  } catch (err) {
    if (!(err instanceof Refusal)) throw err;
    const { reason, message } = err;
    const kind = (undetermined as readonly Reason[]).includes(reason)
      ? "could-not-determine"
      : "not-trusted";
    return { repo: slug, number, kind, reason, message };
  }
}

type Work = Pick<Verified, "sha256" | "body">;

class Verification {
  /** Whether each account looked up has write access, by lower-case login. */
  private readonly access = new Map<string, boolean>();

  constructor(
    private readonly reader: Reader,
    /** The item as messages name it. */
    private readonly item: string,
    private readonly trustedApp: string | undefined,
    private readonly sha256: string | undefined,
  ) {}

  async run(number: number): Promise<Work> {
    const { item, reader } = this;
    const issue = await answered(
      reader.readIssue(number),
      "issue-unreadable",
      item,
    );
    this.checkIssue(issue);

    let trust: Awaited<ReturnType<Reader["readIssueTrust"]>>;
    try {
      trust = await reader.readIssueTrust(number);
    } catch (err) {
      if (
        !(err instanceof ReadError && err.refusal === "graphql-unavailable")
      ) {
        throw new Refusal(
          "history-unreadable",
          `could not read the edit history of ${item}: ${messageOf(err)}`,
        );
      }
      if (this.sha256 !== undefined) return this.byHash(issue);
      throw new Refusal(
        "graphql-unavailable",
        `could not read the edit history of ${item}: GraphQL is not reachable from this network. Run \`agtk backlog verify ${item}\` where it is, and pass the hash it prints as --sha256: ${messageOf(err)}`,
      );
    }

    // The record is judged on what it says before any permission is read, so an
    // item it refuses is reported as untrusted even when a lookup would fail.
    const queued = this.queuingInForce(trust.labelEvents);
    if (queued.createdAt === zeroTime) {
      throw new Refusal(
        "history-unreadable",
        `GitHub reported the ${label.queued} event on ${item} with no time`,
      );
    }
    if (trust.author === null) throw this.deletedAuthor();
    const edits = trust.edits.map(({ editor, editedAt, deleted }, i) => {
      const revision = `revision ${i + 1} of the body of ${item}`;
      if (deleted) {
        throw new Refusal(
          "revision-deleted",
          `${revision} has been deleted, hiding what it said and who wrote it`,
        );
      }
      if (editor === null) {
        throw new Refusal(
          "editor-deleted",
          `${revision} was made by a deleted account, whose access cannot be checked`,
        );
      }
      if (editedAt === zeroTime) {
        throw new Refusal(
          "history-unreadable",
          `GitHub reported ${revision} with no time`,
        );
      }
      if (editedAt >= queued.createdAt) {
        throw new Refusal(
          "edited-after-queued",
          `the body of ${item} was edited by ${quote(editor.login)} at ${formatTime(editedAt)}, not before it was queued at ${formatTime(queued.createdAt)}`,
        );
      }
      return { editor, revision };
    });

    await this.checkQueuerAndAuthor(queued.actor, trust.author);
    for (const [i, { editor, revision }] of edits.entries()) {
      if (!(await this.canWrite(editor, `who made revision ${i + 1} of`))) {
        throw new Refusal(
          "editor-lacks-write",
          `${revision} was made by ${describe(editor)}, who does not have write access`,
        );
      }
    }
    return this.handOver(trust.body);
  }

  private checkIssue({ pullRequest, state, labels }: Issue): void {
    const { item } = this;
    if (pullRequest) {
      throw new Refusal(
        "pull-request",
        `${item} is a pull request, not an issue`,
      );
    }
    if (state !== "open") {
      throw new Refusal(
        "closed",
        `${item} is ${quote(state)}, and only an open item is acted on`,
      );
    }
    if (isPlanningKind(labels)) {
      throw new Refusal(
        "not-a-backlog-item",
        `${item} is an Initiative, a Feature or a deferred finding that is not a backlog item, which is never acted on`,
      );
    }
    if (labels.includes(label.needsInfo)) {
      throw new Refusal(
        "needs-info",
        `${item} carries ${label.needsInfo}: its body leaves something open`,
      );
    }
    if (labels.includes(label.stub)) {
      throw new Refusal(
        "stub",
        `${item} carries ${label.stub}: it holds nothing to implement yet`,
      );
    }
    if (!labels.includes(label.queued)) {
      throw new Refusal("not-queued", `${item} does not carry ${label.queued}`);
    }
  }

  /**
   * Decides where the network refuses GraphQL, the only place that says who
   * edited the body and when. The hash answers for both, and the queuing and
   * the author's access are judged as they are now. The body is the one of the
   * answer the labels were judged on.
   */
  private async byHash(issue: Issue): Promise<Work> {
    const events = await answered(
      this.reader.readLabelEvents(issue.number),
      "history-unreadable",
      `the label events of ${this.item}`,
    );
    const queued = this.queuingInForce(events);
    if (issue.author === "") throw this.deletedAuthor();
    const work = await this.handOver(issue.body);
    await this.checkQueuerAndAuthor(queued.actor, {
      login: issue.author,
      type: issue.authorType,
    });
    return work;
  }

  /** The body with its hash, refused when the caller's hash is of another. */
  private async handOver(body: string): Promise<Work> {
    const bytes = new TextEncoder().encode(body);
    const sum = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
    const sha256 = Array.from(sum, (b) => b.toString(16).padStart(2, "0")).join(
      "",
    );
    if (this.sha256 !== undefined && sha256 !== this.sha256) {
      throw new Refusal(
        "body-hash-mismatch",
        `the body of ${this.item} hashes to ${sha256}, not to the ${this.sha256} this run was given: it is not the body that was verified`,
      );
    }
    return { sha256, body };
  }

  private deletedAuthor(): Refusal {
    return new Refusal(
      "author-deleted",
      `the author of ${this.item} is a deleted account, whose access cannot be checked`,
    );
  }

  /** The event that queued the item, of `events` given oldest first. */
  private queuingInForce(events: LabelEvent[]): LabelEvent {
    const latest = events.findLast((event) => event.label === label.queued);
    if (!latest?.added) {
      throw new Refusal(
        "no-queued-event",
        `${this.item} carries ${label.queued}, but its timeline holds no ${label.queued} labeled event that is still in force`,
      );
    }
    return latest;
  }

  private async checkQueuerAndAuthor(
    queuer: Actor | null,
    author: Actor,
  ): Promise<void> {
    const { item } = this;
    if (
      !this.isTrustedApp(queuer) &&
      !(await this.canWrite(queuer, "who queued"))
    ) {
      throw new Refusal(
        "label-actor-untrusted",
        `${item} was queued by ${describe(queuer)}, which is neither the trusted app nor an account with write access`,
      );
    }
    if (!(await this.canWrite(author, "the author of"))) {
      throw new Refusal(
        "author-lacks-write",
        `the author of ${item}, ${describe(author)}, does not have write access`,
      );
    }
  }

  /**
   * Whether `actor` is the trusted App's bot account. Its login is the App's
   * slug, which REST gives with the suffix "[bot]" and GraphQL without.
   */
  private isTrustedApp(actor: Actor | null): boolean {
    return (
      !!this.trustedApp &&
      actor?.type === "Bot" &&
      equalFold(this.trustedApp, actor.login.replace(/\[bot\]$/, ""))
    );
  }

  /**
   * Whether `actor`, whose part in the item is `role`, has write access. Only a
   * User is looked up: a bot's login is its App's slug, which GitHub would read
   * as a user of the same name.
   */
  private async canWrite(actor: Actor | null, role: string): Promise<boolean> {
    if (actor?.type !== "User" || actor.login === "") return false;
    const key = toLower(actor.login);
    const known = this.access.get(key);
    if (known !== undefined) return known;
    const permission = await answered(
      this.reader.readPermission(actor.login),
      "permission-unreadable",
      `the permission of ${quote(actor.login)}, ${role} ${this.item}`,
    );
    const writes = canWrite(permission);
    this.access.set(key, writes);
    return writes;
  }
}

/** Names an account for a message. */
function describe(actor: Actor | null): string {
  if (actor === null) return "a deleted account";
  return `${quote(actor.login)} (type ${quote(actor.type)})`;
}
