// The open backlog items, as `agtk backlog list` reads them. An item's labels
// and links say nothing about whether it is trusted: that is verify's.

import { checkRepository } from "./arguments.js";
import type { RequestFunction } from "./github/client.js";
import { type Issue, Reader } from "./github/reader.js";
import { isPlanningKind, label, labels, stateLabels } from "./labels.js";

export interface ListArguments {
  owner: string;
  repo: string;
}

export interface Item {
  number: number;
  title: string;
  /** Every state label the item carries, in the canonical order. */
  states: string[];
  stub: boolean;
  needs_info: boolean;
  /** The numbers of the issues the item is blocked by, ascending. */
  predecessors: number[];
  /** Whether every predecessor is closed as completed. */
  predecessors_done: boolean;
  /** The issue the item is a sub-issue of. */
  feature: { number: number; title: string } | null;
}

/** Labels under which no issue is a backlog item on that label's account. */
const marksNoItem: string[] = [
  label.initiative,
  label.feature,
  label.deferred,
  label.severityRed,
  label.severityAmber,
  label.severityGreen,
];

/** Waits for a read, and names what was read when it fails. */
async function reading<T>(read: Promise<T>, what: string): Promise<T> {
  try {
    return await read;
  } catch (err) {
    const { message } = err as Error;
    throw new Error(`reading ${what}: ${message}`, { cause: err });
  }
}

/**
 * Lists every open issue carrying a canonical label, once, in number order,
 * leaving out pull requests and planning issues. It gives the whole list or
 * throws: an item left out reads the same as an item that does not exist.
 *
 * It requests one after another, at least once for each label it reads (10) and
 * twice for each item, plus once for each further page. A caller whose platform
 * caps requests per invocation can work out from this the backlog size it
 * supports.
 */
export async function list(
  request: RequestFunction,
  { owner, repo }: ListArguments,
): Promise<Item[]> {
  checkRepository(owner, repo);
  const slug = `${owner}/${repo}`;
  const reader = new Reader(request, owner, repo);
  // GitHub filters by exact label names, so each label is read on its own.
  const found = new Map<number, Issue>();
  for (const { name } of labels()) {
    if (marksNoItem.includes(name)) continue;
    const issues = await reading(
      reader.readLabelledIssues(name),
      `the issues labelled ${name} on ${slug}`,
    );
    for (const issue of issues) {
      if (issue.pullRequest || isPlanningKind(issue.labels)) continue;
      if (!found.has(issue.number)) found.set(issue.number, issue);
    }
  }

  const items: Item[] = [];
  for (const issue of [...found.values()].sort((a, b) => a.number - b.number)) {
    const { number, title, labels: carried } = issue;
    const predecessors = await reading(
      reader.readPredecessors(number),
      `the predecessors of ${slug}#${number}`,
    );
    // The label scan returned the issue, so it is visible to the reader.
    const parent = await reading(
      reader.readParentOfVisibleIssue(number),
      `the Feature of ${slug}#${number}`,
    );
    items.push({
      number,
      title,
      states: stateLabels.filter((state) => carried.includes(state)),
      stub: carried.includes(label.stub),
      needs_info: carried.includes(label.needsInfo),
      predecessors: predecessors.map((p) => p.number).sort((a, b) => a - b),
      predecessors_done: predecessors.every(
        (p) => p.state === "closed" && p.stateReason === "completed",
      ),
      feature: parent && { number: parent.number, title: parent.title },
    });
  }
  return items;
}
