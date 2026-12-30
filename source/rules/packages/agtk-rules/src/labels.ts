/** The canonical labels the trust check reads. */
export const label = {
  stub: "agtk:stub",
  queued: "agtk:queued",
  needsInfo: "agtk:needs-info",
  initiative: "agtk:initiative",
  feature: "agtk:feature",
  backlogItem: "agtk:backlog-item",
  deferred: "agtk:deferred",
} as const;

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
