/** The canonical label names. */
export const label = {
  stub: "agtk:stub",
  blocked: "agtk:blocked",
  queued: "agtk:queued",
  inProgress: "agtk:in-progress",
  built: "agtk:built",
  inReview: "agtk:in-review",
  failed: "agtk:failed",
  needsHuman: "agtk:needs-human",
  needsInfo: "agtk:needs-info",
  initiative: "agtk:initiative",
  feature: "agtk:feature",
  backlogItem: "agtk:backlog-item",
  deferred: "agtk:deferred",
  severityRed: "agtk:severity-red",
  severityAmber: "agtk:severity-amber",
  severityGreen: "agtk:severity-green",
} as const;

export interface Label {
  name: string;
  /** Six lower-case hex digits with no leading "#". */
  color: string;
  description: string;
}

/** A label the toolkit no longer writes. */
export interface RetiredLabel {
  name: string;
  /** The canonical label that takes over its meaning, or null. */
  replaced_by: string | null;
}

// In the order they are printed.
const canonical: [name: string, color: string, description: string][] = [
  [
    label.stub,
    "57606a",
    "A goal and nothing to implement yet; removing it lets the Factory queue the item",
  ],
  [label.blocked, "fbca04", "Waiting on a predecessor that is not done"],
  [label.queued, "0e8a16", "Ready for the factory to dispatch"],
  [label.inProgress, "1d76db", "A session is working on it"],
  [
    label.built,
    "c5def5",
    "Built and pushed; waiting for its turn to open a pull request",
  ],
  [label.inReview, "5319e7", "Its pull request is open and awaiting review"],
  [label.failed, "b60205", "Its run ended without a pull request"],
  [label.needsHuman, "d93f0b", "Stopped until a person looks at it"],
  [
    label.needsInfo,
    "f9a03f",
    "Its body leaves something open; it is detailed again before it is queued",
  ],
  [
    label.initiative,
    "0052cc",
    "A request planned into Features; never dispatched",
  ],
  [
    label.feature,
    "006b75",
    "One behaviour of the product, detailed for people; never dispatched",
  ],
  [label.backlogItem, "bfdadc", "One pull request's worth of a Feature's work"],
  [
    label.deferred,
    "d4c5f9",
    "A review finding deferred to a later change; never dispatched unless also a backlog item",
  ],
  [label.severityRed, "e11d21", "The deferred finding's severity is RED"],
  [label.severityAmber, "d4a72c", "The deferred finding's severity is AMBER"],
  [label.severityGreen, "7ee787", "The deferred finding's severity is GREEN"],
];

/** The canonical label set, as `agtk backlog labels` prints it. */
export function labels(): Label[] {
  return canonical.map(([name, color, description]) => ({
    name,
    color,
    description,
  }));
}

/** The retired labels, as `agtk backlog labels --retired` prints them. */
export function retiredLabels(): RetiredLabel[] {
  return [{ name: "agtk:running", replaced_by: label.inProgress }];
}

/**
 * The labels that name an item's state, in the canonical order. agtk:stub and
 * agtk:needs-info are flags an item carries beside its state.
 */
export const stateLabels: readonly string[] = [
  label.blocked,
  label.queued,
  label.inProgress,
  label.built,
  label.inReview,
  label.failed,
  label.needsHuman,
];

/**
 * Whether an issue's labels mark it as something other than a backlog item: an
 * Initiative, a Feature, or a deferred finding that is not also a backlog item.
 * An issue with no kind label is a backlog item.
 */
export function isPlanningKind(labels: string[]): boolean {
  return (
    labels.includes(label.initiative) ||
    labels.includes(label.feature) ||
    (labels.includes(label.deferred) && !labels.includes(label.backlogItem))
  );
}
