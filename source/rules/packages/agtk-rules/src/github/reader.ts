// The reads the backlog rules decide on. Each gives the whole record or
// throws: a short list would name the wrong event as the latest, or hide an
// edit or a blocker.

import {
  call,
  classify,
  GitHubError,
  GraphQLError,
  graphql,
  ReadError,
  type RequestFunction,
} from "./client.js";
import {
  bool,
  int,
  int64,
  pointer,
  slice,
  string,
  struct,
  type Type,
  time,
  unnamed,
} from "./gojson.js";
import { pathEscape, queryEscape, quote, trimSpace } from "./gostring.js";
import { zeroTime } from "./gotime.js";

/** One issue. */
export interface Issue {
  /** Exact up to 2^53. */
  number: number;
  title: string;
  state: string;
  /** Why the issue is in its state, empty when GitHub records nothing. */
  stateReason: string;
  /** The author's login, empty when the account has been deleted. */
  author: string;
  authorType: string;
  body: string;
  labels: string[];
  /** GitHub serves pull requests through the issue endpoints. */
  pullRequest: boolean;
}

/** An account GitHub names as having done something. */
export interface Actor {
  login: string;
  /** "User", "Bot", or another type GitHub reports. */
  type: string;
}

/** One revision of an issue's body. A time is in nanoseconds since the epoch. */
export interface BodyEdit {
  /** Null when the account has been deleted. */
  editor: Actor | null;
  editedAt: bigint;
  /** Whether the revision was deleted, which hides what the body said. */
  deleted: boolean;
}

/** A label applied to or removed from an issue. */
export interface LabelEvent {
  label: string;
  added: boolean;
  /** Null when GitHub names nobody. */
  actor: Actor | null;
  createdAt: bigint;
}

/** An issue's body with the record of who shaped it. */
export interface IssueTrust {
  body: string;
  /** Null when the account has been deleted. */
  author: Actor | null;
  edits: BodyEdit[];
  /** Oldest first. */
  labelEvents: LabelEvent[];
}

/** An account's access to a repository. */
export interface Permission {
  /** "admin", "write", "read" or "none": maintain is write, triage is read. */
  permission: string;
  /** The role as granted, which may be a custom one. */
  roleName: string;
}

/**
 * Whether `p` includes write access. A role below write refuses even under a
 * permission that says otherwise.
 */
export function canWrite(p: Permission): boolean {
  return (
    ["admin", "write"].includes(p.permission) &&
    !["triage", "read", "none"].includes(p.roleName)
  );
}

const named = unnamed("Name", { name: string });
const account = unnamed("Login Type", { login: string, type: string });

const issuePayload = struct("githubapp.issuePayload", {
  number: int,
  repository_url: string,
  title: string,
  state: string,
  state_reason: string,
  body: string,
  user: pointer(account),
  labels: slice(named),
  pull_request: pointer(struct("struct {}", {})),
});

type Payload<T> = T extends Type<infer P> ? P : never;

const issueOf = (p: Payload<typeof issuePayload>): Issue => ({
  number: Number(p.number),
  title: p.title,
  state: p.state,
  stateReason: p.state_reason,
  author: p.user?.login ?? "",
  authorType: p.user?.type ?? "",
  body: p.body,
  labels: p.labels.map((label) => label.name),
  pullRequest: p.pull_request !== null,
});

const labelEvents = slice(
  unnamed("ID Event CreatedAt Actor Label", {
    id: int64,
    event: string,
    created_at: time,
    actor: pointer(account),
    label: pointer(named),
  }),
);

const permissionPayload = unnamed("Permission RoleName", {
  permission: string,
  role_name: string,
});

const trustActor = pointer(
  struct("githubapp.trustActor", { __typename: string, login: string }),
);

const actorOf = (a: Payload<typeof trustActor>): Actor | null =>
  a && { login: a.login, type: a.__typename };

interface Connection<N> {
  totalCount: bigint;
  pageInfo: { hasNextPage: boolean; endCursor: string };
  nodes: N[];
}

const connection = <N>(node: Type<N>): Type<Connection<N>> =>
  struct(
    `struct { githubapp.trustConnection; Nodes []${node.go} "json:\\"nodes\\"" }`,
    {
      totalCount: int,
      pageInfo: struct("githubapp.pageInfo", {
        hasNextPage: bool,
        endCursor: string,
      }),
      nodes: slice(node),
    },
  );

const trustIssue = struct("githubapp.trustIssue", {
  number: int,
  body: string,
  lastEditedAt: pointer(time),
  author: trustActor,
  userContentEdits: connection(
    struct("githubapp.trustEditNode", {
      editedAt: time,
      deletedAt: pointer(time),
      editor: trustActor,
      deletedBy: trustActor,
    }),
  ),
  timelineItems: connection(
    struct("githubapp.trustTimelineNode", {
      __typename: string,
      createdAt: time,
      actor: trustActor,
      label: pointer(named),
    }),
  ),
});

type TrustIssue = Payload<typeof trustIssue>;

const trustAnswer = unnamed("Repository", {
  repository: pointer(unnamed("Issue", { issue: pointer(trustIssue) })),
});

/** How many pages of a list are read before it is refused as endless. */
const maxPages = 40;
/** An issue comes with its body, so a full page stays under the size read. */
const issuesPerPage = 25;
const eventsPerPage = 100;
const trustPageSize = 100;

/** The page and the count of the timeline are of the same events. */
const timelineTypes = "[LABELED_EVENT,UNLABELED_EVENT]";

const editsPage = `userContentEdits(first:${trustPageSize},after:$editsCursor){
        totalCount
        pageInfo{hasNextPage endCursor}
        nodes{editedAt deletedAt editor{__typename login} deletedBy{__typename login}}
      }`;
const timelinePage = `timelineItems(first:${trustPageSize},after:$timelineCursor,itemTypes:${timelineTypes}){
        totalCount
        pageInfo{hasNextPage endCursor}
        nodes{
          __typename
          ... on LabeledEvent{createdAt actor{__typename login} label{name}}
          ... on UnlabeledEvent{createdAt actor{__typename login} label{name}}
        }
      }`;
const editsCount = "userContentEdits(first:1){totalCount}";
const timelineCount = `timelineItems(first:1,itemTypes:${timelineTypes}){totalCount}`;

const trustQuery = (cursors: string, edits: string, timeline: string) =>
  `query($owner:String!,$repo:String!,$number:Int!${cursors}){
  repository(owner:$owner,name:$repo){
    issue(number:$number){
      number
      body
      lastEditedAt
      author{__typename login}
      ${edits}
      ${timeline}
    }
  }
}`;

const firstQuery = trustQuery(
  ",$editsCursor:String,$timelineCursor:String",
  editsPage,
  timelinePage,
);
// A later page of one history reads the size of the other, to compare it with
// the first answer.
const editsQuery = trustQuery(
  ",$editsCursor:String!",
  editsPage,
  timelineCount,
);
const timelineQuery = trustQuery(
  ",$timelineCursor:String!",
  editsCount,
  timelinePage,
);

/** Refuses a later page that describes another issue than the first did. */
function sameState(first: TrustIssue, later: TrustIssue): void {
  if (later.body !== first.body || later.lastEditedAt !== first.lastEditedAt) {
    throw new Error("the issue body changed while its history was read");
  }
  if (later.userContentEdits.totalCount !== first.userContentEdits.totalCount) {
    throw new Error("the issue body's edit history changed while it was read");
  }
  if (later.timelineItems.totalCount !== first.timelineItems.totalCount) {
    throw new Error("the issue's label events changed while they were read");
  }
}

/** Reads one repository through the caller's request function. */
export class Reader {
  private readonly slug: string;

  constructor(
    private readonly request: RequestFunction,
    private readonly owner: string,
    private readonly repo: string,
  ) {
    this.slug = `${owner}/${repo}`;
  }

  async readIssue(number: number): Promise<Issue> {
    checkNumber(number);
    const payload = await this.get(
      `/repos/${this.slug}/issues/${number}`,
      issuePayload,
    );
    if (payload.number === 0n) {
      throw new Error(
        `GitHub reported issue ${number} on ${this.slug} with no number`,
      );
    }
    if (payload.number !== BigInt(number)) {
      throw new Error(
        `GitHub answered issue ${number} on ${this.slug} with issue ${payload.number}`,
      );
    }
    return issueOf(payload);
  }

  async readPermission(login: string): Promise<Permission> {
    if (trimSpace(login) === "") {
      throw new Error("no login to read a permission for");
    }
    const { permission, role_name } = await this.get(
      `/repos/${this.slug}/collaborators/${pathEscape(login)}/permission`,
      permissionPayload,
    );
    if (permission === "") {
      throw new Error(
        `GitHub reported no permission for ${login} on ${this.slug}`,
      );
    }
    return { permission, roleName: role_name };
  }

  /** Reads every open issue and pull request carrying `label`. */
  async readLabelledIssues(label: string): Promise<Issue[]> {
    if (trimSpace(label) === "") throw new Error("no label to read issues by");
    if (label.includes(",")) {
      throw new Error(
        `label ${quote(label)} contains a comma, which GitHub reads as two labels`,
      );
    }
    return this.issuePages(
      `the open issues labelled ${quote(label)} on ${this.slug}`,
      (page) =>
        `/repos/${this.slug}/issues?labels=${queryEscape(label)}&page=${page}&per_page=${issuesPerPage}&state=open`,
    );
  }

  /** Reads every issue the numbered one is blocked by. */
  async readPredecessors(number: number): Promise<Issue[]> {
    checkNumber(number);
    return this.issuePages(
      `the issues blocking ${this.slug}#${number}`,
      (page) =>
        `/repos/${this.slug}/issues/${number}/dependencies/blocked_by?page=${page}&per_page=${issuesPerPage}`,
    );
  }

  /**
   * Reads the parent of an issue this reader has returned, and null when it
   * has none. GitHub answers 404 to an issue it does not show too, so for a
   * number nobody has read, null would mean either.
   */
  async readParentOfVisibleIssue(number: number): Promise<Issue | null> {
    checkNumber(number);
    let payload: Payload<typeof issuePayload>;
    try {
      payload = await this.get(
        `/repos/${this.slug}/issues/${number}/parent`,
        issuePayload,
      );
    } catch (err) {
      if (err instanceof ReadError && err.refusal === "not-found") return null;
      throw err;
    }
    if (payload.number === 0n) {
      throw new Error(
        `GitHub reported a parent of ${this.slug}#${number} with no number`,
      );
    }
    return issueOf(payload);
  }

  /**
   * Reads the label events of an issue without GraphQL, oldest first. A bot's
   * login has the "[bot]" suffix here, and has none in readIssueTrust.
   */
  async readLabelEvents(number: number): Promise<LabelEvent[]> {
    checkNumber(number);
    const what = `the events on ${this.slug}#${number}`;
    const out: LabelEvent[] = [];
    const seen = new Set<bigint>();
    let latest = zeroTime;
    const pages = this.pages(
      what,
      eventsPerPage,
      labelEvents,
      (page) =>
        `/repos/${this.slug}/issues/${number}/events?per_page=${eventsPerPage}&page=${page}`,
    );
    for await (const node of pages) {
      if (node.id === 0n || seen.has(node.id)) {
        throw new Error(
          `${what} returned event ${node.id} twice or with no id`,
        );
      }
      seen.add(node.id);
      if (node.event !== "labeled" && node.event !== "unlabeled") continue;
      if (!node.label?.name) {
        throw new Error(`${what} hold a label event naming no label`);
      }
      if (node.created_at === zeroTime || node.created_at < latest) {
        throw new Error(`${what} are not in the order they happened`);
      }
      latest = node.created_at;
      out.push({
        label: node.label.name,
        added: node.event === "labeled",
        actor: node.actor,
        createdAt: node.created_at,
      });
    }
    return out;
  }

  /**
   * Reads an issue's body, its author, every edit of the body and every label
   * event. The body and the first page of both histories are one answer. A
   * later page that disagrees with it on the body, the time of its last edit or
   * the size of either history refuses the read.
   */
  async readIssueTrust(number: number): Promise<IssueTrust> {
    checkNumber(number);
    const item = `${this.slug}#${number}`;
    const first = await this.trustPage(number, firstQuery, {});
    if (first.number !== BigInt(number)) {
      throw new Error(
        `GitHub answered issue ${number} on ${this.slug} with issue ${first.number}`,
      );
    }

    /** Reads the rest of one history, and its size as GitHub reports it. */
    const whole = async <N>(
      history: (issue: TrustIssue) => Connection<N>,
      query: string,
      cursor: string,
      what: string,
    ): Promise<N[]> => {
      const nodes = [...history(first).nodes];
      let info = history(first).pageInfo;
      for (let page = 1; info.hasNextPage; page++) {
        if (page >= maxPages || info.endCursor === "") {
          throw new Error(
            `the ${what} of ${item} did not end after ${page} pages of ${trustPageSize}`,
          );
        }
        const next = await this.trustPage(number, query, {
          [cursor]: info.endCursor,
        });
        try {
          sameState(first, next);
        } catch (err) {
          throw new Error(`${item}: ${(err as Error).message}`);
        }
        nodes.push(...history(next).nodes);
        info = history(next).pageInfo;
      }
      return nodes;
    };

    const edits = await whole(
      (issue) => issue.userContentEdits,
      editsQuery,
      "editsCursor",
      "edit history",
    );
    const reportedEdits = first.userContentEdits.totalCount;
    if (BigInt(edits.length) !== reportedEdits) {
      throw new Error(
        `GitHub reports ${reportedEdits} edits to the body of ${item} and its pages held ${edits.length}`,
      );
    }
    const events = await whole(
      (issue) => issue.timelineItems,
      timelineQuery,
      "timelineCursor",
      "label events",
    );
    const reportedEvents = first.timelineItems.totalCount;
    if (BigInt(events.length) !== reportedEvents) {
      throw new Error(
        `GitHub reports ${reportedEvents} label events on ${item} and its pages held ${events.length}`,
      );
    }

    return {
      body: first.body,
      author: actorOf(first.author),
      edits: edits.map((node) => ({
        editor: actorOf(node.editor),
        editedAt: node.editedAt,
        deleted: node.deletedAt !== null,
      })),
      labelEvents: events.map((node) => {
        const added = node.__typename === "LabeledEvent";
        if (!added && node.__typename !== "UnlabeledEvent") {
          throw new Error(
            `GitHub reported a ${quote(node.__typename)} among the label events of ${item}`,
          );
        }
        if (!node.label?.name) {
          throw new Error(
            `GitHub reported a label event on ${item} naming no label`,
          );
        }
        return {
          label: node.label.name,
          added,
          actor: actorOf(node.actor),
          createdAt: node.createdAt,
        };
      }),
    };
  }

  private async trustPage(
    number: number,
    query: string,
    cursor: Record<string, string>,
  ): Promise<TrustIssue> {
    const { owner, repo } = this;
    const variables = { owner, repo, number, ...cursor };
    try {
      const { repository } = await graphql(
        this.request,
        "issue trust",
        query,
        variables,
        trustAnswer,
      );
      if (repository?.issue) return repository.issue;
    } catch (err) {
      throw classifyGraphQL(err);
    }
    throw new ReadError(
      "not-found",
      new Error(`GitHub reported no issue ${number} on ${this.slug}`),
    );
  }

  private async get<T>(path: string, type: Type<T>): Promise<T> {
    try {
      return await call(this.request, "GET", path, type);
    } catch (err) {
      throw classify(err);
    }
  }

  /** Reads a list to its end, which is the first page shorter than asked for. */
  private async *pages<T>(
    what: string,
    perPage: number,
    type: Type<T[]>,
    path: (page: number) => string,
  ): AsyncGenerator<T> {
    for (let page = 1; page <= maxPages; page++) {
      const batch = await this.get(path(page), type);
      yield* batch;
      if (batch.length < perPage) return;
    }
    throw new Error(
      `${what} did not end after ${maxPages} pages of ${perPage}`,
    );
  }

  private async issuePages(
    what: string,
    path: (page: number) => string,
  ): Promise<Issue[]> {
    const out: Issue[] = [];
    const pages = this.pages(what, issuesPerPage, slice(issuePayload), path);
    for await (const payload of pages) out.push(issueOf(payload));
    return out;
  }
}

function checkNumber(number: number): void {
  if (number < 1) throw new Error(`${number} is not an issue number`);
}

/**
 * Marks a refusal of a GraphQL query. A network that blocks GraphQL is not a
 * refusal of the token: the same token reads the history elsewhere.
 */
function classifyGraphQL(err: unknown): unknown {
  if (
    err instanceof GitHubError &&
    err.status === 403 &&
    err.detail.includes("GraphQL is not available")
  ) {
    return new ReadError("graphql-unavailable", err);
  }
  if (
    err instanceof GraphQLError &&
    err.messages.some((message) => message.startsWith("NOT_FOUND: "))
  ) {
    return new ReadError("not-found", err);
  }
  return classify(err);
}
