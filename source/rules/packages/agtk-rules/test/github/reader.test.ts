import { describe, expect, it } from "vitest";
import type { GitHubRequest } from "../../src/github/client.js";
import { canWrite, Reader } from "../../src/github/reader.js";
import { type Exchange, serve } from "../contract.js";

const reader = (...exchanges: Partial<Exchange>[]) =>
  new Reader(
    serve(
      exchanges.map((x) => ({ method: "GET", path: "/", status: 200, ...x })),
    ).request,
    "octo",
    "widgets",
  );

describe("Reader", () => {
  it("sends what GitHub needs and no credential", async () => {
    const sent: GitHubRequest[] = [];
    const recording = new Reader(
      async (request) => {
        sent.push(request);
        const body = new TextEncoder().encode('{"number":7}');
        return { status: 200, headers: new Headers(), body };
      },
      "octo",
      "widgets",
    );
    await recording.readIssue(7);
    await expect(recording.readIssueTrust(7)).rejects.toThrow("no data");
    const headers = {
      Accept: "application/vnd.github+json",
      "X-GitHub-Api-Version": "2022-11-28",
      "User-Agent": "agtk-rules",
    };
    expect(sent).toEqual([
      { method: "GET", path: "/repos/octo/widgets/issues/7", headers },
      {
        method: "POST",
        path: "/graphql",
        headers: { ...headers, "Content-Type": "application/json" },
        body: expect.stringContaining('"number":7'),
      },
    ]);
  });

  it("refuses when no answer arrived", async () => {
    const failing = new Reader(
      () => Promise.reject(new Error("connection reset")),
      "octo",
      "widgets",
    );
    await expect(failing.readIssue(7)).rejects.toThrow(
      /^GET \/repos\/octo\/widgets\/issues\/7: connection reset$/,
    );
  });

  it("asks GitHub nothing about what cannot be an issue, login or label", async () => {
    const none = reader();
    const refused: [Promise<unknown>, string][] = [
      [none.readIssue(0), "0 is not an issue number"],
      [none.readIssueTrust(0), "0 is not an issue number"],
      [none.readLabelEvents(-1), "-1 is not an issue number"],
      [none.readPredecessors(0), "0 is not an issue number"],
      [none.readParentOfVisibleIssue(0), "0 is not an issue number"],
      [none.readPermission(" "), "no login to read a permission for"],
      [none.readLabelledIssues("\t"), "no label to read issues by"],
      [
        none.readLabelledIssues('a",b'),
        'label "a\\",b" contains a comma, which GitHub reads as two labels',
      ],
    ];
    for (const [read, message] of refused) {
      await expect(read).rejects.toThrow(
        expect.objectContaining({ message }) as Error,
      );
    }
  });

  it("reads an issue's fields, and a deleted author as an empty login", async () => {
    const issue = await reader({
      path: "/repos/octo/widgets/issues/7",
      text: '{"number":7,"title":"T","state":"closed","state_reason":"completed","body":null,"user":null,"labels":[{"name":"a"}],"pull_request":{}}',
    }).readIssue(7);
    expect(issue).toEqual({
      number: 7,
      title: "T",
      state: "closed",
      stateReason: "completed",
      author: "",
      authorType: "",
      body: "",
      labels: ["a"],
      pullRequest: true,
    });
  });

  it("reads who made and deleted each revision, and nobody as null", async () => {
    const actor = { __typename: "User", login: "alice" };
    const connection = (nodes: unknown[]) => ({
      totalCount: nodes.length,
      nodes,
    });
    const issue = {
      number: 7,
      body: "b",
      author: null,
      userContentEdits: connection([
        { editedAt: "1970-01-01T00:00:01.5Z", editor: actor },
        { editedAt: null, deletedAt: "1970-01-01T00:00:00Z", editor: null },
      ]),
      timelineItems: connection([
        {
          __typename: "UnlabeledEvent",
          createdAt: "1970-01-01T01:00:00+01:00",
          actor: null,
          label: { name: "a" },
        },
      ]),
    };
    const trust = await reader({
      method: "POST",
      path: "/graphql",
      body: { data: { repository: { issue } } },
    }).readIssueTrust(7);
    expect(trust).toEqual({
      body: "b",
      author: null,
      edits: [
        {
          editor: { login: "alice", type: "User" },
          editedAt: 1_500_000_000n,
          deleted: false,
        },
        { editor: null, editedAt: -62135596800000000000n, deleted: true },
      ],
      labelEvents: [{ label: "a", added: false, actor: null, createdAt: 0n }],
    });
  });

  it("reads a 404 of a parent as none", async () => {
    const path = "/repos/octo/widgets/issues/7/parent";
    const none = reader({ path, status: 404, body: {} });
    expect(await none.readParentOfVisibleIssue(7)).toBeNull();
  });
});

describe("canWrite", () => {
  it.each([
    ["admin", "admin", true],
    ["write", "", true],
    ["write", "maintain", true],
    ["write", "triage", false],
    ["admin", "read", false],
    ["admin", "none", false],
    ["read", "admin", false],
    ["none", "none", false],
    ["maintain", "maintain", false],
    ["Write", "write", false],
  ])("permission %s with role %s: %s", (permission, roleName, want) => {
    expect(canWrite({ permission, roleName })).toBe(want);
  });
});
