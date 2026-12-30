// The moves between state labels, as `agtk backlog state` makes them. The
// package orders the moves and the caller's store does every read and write.

import { checkNumber } from "./arguments.js";
import { quote } from "./github/gostring.js";
import { label, stateLabels } from "./labels.js";

/** Reads and writes the labels of one repository's issues. */
export interface StateStore {
  readItemLabels(number: number): Promise<string[]>;
  addLabel(number: number, label: string): Promise<void>;
  /** A label the issue does not carry is not an error. */
  removeLabel(number: number, label: string): Promise<void>;
}

export interface StateFailure {
  label: string;
  op: "add" | "remove";
  error: string;
}

/** What setState did to one item. */
export interface StateResult {
  number: number;
  to: string;
  added: string[];
  removed: string[];
  failed: StateFailure[];
  /**
   * The item carried agtk:queued and still does: the Factory dispatches it
   * again until a person takes the label off.
   */
  still_queued: boolean;
  /**
   * The target could not be added and the item carries no other state label.
   * A detailed item in that shape reads as ready to queue.
   */
  no_state_label: boolean;
}

/** A read or a write failed. `result` lists what was written all the same. */
export class StateError extends Error {
  constructor(
    message: string,
    readonly result: StateResult,
    options?: ErrorOptions,
  ) {
    super(message, options);
  }
}

// agtk:queued is never a target: the trust check judges who queued an item by
// who applied that label (ADR 0028).
const targets: string[] = [
  label.inProgress,
  label.built,
  label.inReview,
  label.failed,
  label.needsHuman,
  label.needsInfo,
];

/**
 * Moves one item to the state `to`, a state label or "none". agtk:queued comes
 * off first, because an item left queued while a session works on it is
 * dispatched again. The target goes on next, and when it cannot the item keeps
 * its other labels: a detailed item with no state label reads as ready to
 * queue. Any other failed write is recorded and the next still attempted.
 *
 * It throws an Error on an argument agtk refuses, and a StateError when a read
 * or a write fails.
 */
export async function setState(
  store: StateStore,
  number: number,
  to: string,
): Promise<StateResult> {
  checkNumber(number);
  if (to !== "none" && !targets.includes(to)) {
    throw new Error(
      `--to ${quote(to)} is not a state: want ${targets.join(", ")} or none`,
    );
  }
  const result: StateResult = {
    number,
    to,
    added: [],
    removed: [],
    failed: [],
    still_queued: false,
    no_state_label: false,
  };

  let carried: string[];
  try {
    carried = await store.readItemLabels(number);
  } catch (err) {
    const { message } = err as Error;
    throw new StateError(
      `reading the labels of #${number}: ${message}`,
      result,
      { cause: err },
    );
  }

  const write = async (op: StateFailure["op"], name: string) => {
    try {
      if (op === "add") await store.addLabel(number, name);
      else await store.removeLabel(number, name);
    } catch (err) {
      const { message } = err as Error;
      result.failed.push({ label: name, op, error: message });
      return false;
    }
    (op === "add" ? result.added : result.removed).push(name);
    return true;
  };
  const remove = async (...names: string[]) => {
    for (const name of names) {
      if (name !== to && carried.includes(name)) await write("remove", name);
    }
  };

  await remove(label.queued);
  const inState =
    to === "none" || carried.includes(to) || (await write("add", to));
  if (inState) {
    await remove(label.inProgress, label.inReview);
    const stops: string[] = [
      label.inReview,
      label.failed,
      label.needsHuman,
      label.needsInfo,
    ];
    if (stops.includes(to)) await remove(label.built);
    // A pickup takes off each label that says why the item was waiting.
    if (to === label.inProgress) {
      await remove(label.blocked, label.built, label.failed, label.needsHuman);
    }
  }

  result.still_queued =
    carried.includes(label.queued) && !result.removed.includes(label.queued);
  result.no_state_label =
    !inState &&
    !stateLabels.some((s) => s !== label.queued && carried.includes(s));
  if (result.failed.length > 0) {
    const parts = result.failed.map((f) => `${f.op} ${f.label}: ${f.error}`);
    throw new StateError(
      `could not write every label of #${number}: ${parts.join("; ")}`,
      result,
    );
  }
  return result;
}
