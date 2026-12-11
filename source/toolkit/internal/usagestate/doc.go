// Package usagestate holds the usage Collector's per-machine state: the
// Ledger of rows already handed off, the Outbox of rows Ingest has not yet
// answered, and the stamps and logs a flusher keeps beside them. All of it
// lives under ${XDG_STATE_HOME:-~/.local/state}/agentic-toolkit/usage/, a
// directory agtk owns (mode 0700, files 0600) and nothing commits.
//
// Layout:
//
//	usage.lock      flock target serialising every reader and writer of the state
//	deliver.lock    flock target held by the one flusher posting the Outbox and stamping its outcome
//	ledger.json     {"version": 1, "files": {"<transcript path>": {"sent": ["<message id>", ...]}}}
//	outbox/         one file per pending batch
//	scan.json       {"version": 1, "files": {"<transcript path>": {"size": 123, "mtime_ns": 456, "dev": 1, "ino": 2, "resume_offset": 100, "resume_digest": "<hex>", "resume_stopped_ids": ["<message id>"]}}}
//	flush.json      {"version": 1, "last_flush": "<RFC 3339>", "last_failure": "<RFC 3339>", "failure_reason": "..."}
//	log.lock        flock target serialising appends to, and rotation of, the logs
//	rejected.log    one JSON line per row Ingest rejected; rejected.log.1 the generation before
//	hook.log        one timestamped line per hook-mode message; hook.log.1 the generation before
//
// The Ledger records which message ids of each Transcript have been recorded,
// so a repeated flush ships nothing twice. It is an efficiency device only:
// Ingest upserts on (session_id, message_id), so a row sent again is counted
// once. The Outbox holds the rows themselves, so a batch Ingest has not
// answered survives a deleted transcript and is retried; it does not outlive a
// reclaimed container. A batch Ingest answers is acknowledged even when some
// of its rows were rejected: a rejected row is invalid for the contract and
// re-sending it cannot succeed, so it is written to rejected.log and never
// retried.
//
// A scan stamp is a transcript's size and modification time when its rows
// were last all handed off; a transcript whose stamp is unchanged is skipped
// without parsing. Beside it is the transcript's resume point, the
// usage.Resume its parse returned as Next, where the next parse of the grown
// transcript starts. The flush stamps record the last flush that delivered
// everything and the last that failed, and are read without the lock so a
// hook can decide to return before waiting for it. Each log is capped at
// 256 KiB with one rotated generation.
//
// Caller contract:
//
//   - Callers pass usage.Result.Rows and never usage.Result.Held. A message
//     still being streamed is absent from the Ledger, so it ships once it
//     completes.
//   - A fileKey is the absolute transcript path exactly as usage.ParseSession
//     sees it. Subagent transcripts are keyed by their own paths, each its own
//     key. On every flush whose scan stamp changed the caller parses the
//     transcript from its recorded resume point, or whole when it shrank or no
//     point is recorded; the message ids say which of the rows it gets back
//     are new.
//   - Every state file is read and written under the lock, except that
//     flush.json is read without it and the logs are appended to under the
//     log lock alone. Every state file is replaced by an atomic rename, so a
//     process killed at any point leaves each one whole. A process that cannot
//     take a lock within a bounded wait gets ErrBusy rather than hanging a
//     hook.
//   - A flusher takes the delivery lock with TryDeliver before reading the
//     pending batches and holds it until the flush's outcome is stamped. One
//     that cannot take it does not post: another flusher is delivering. The
//     delivery lock is always taken before the state lock, never while
//     holding it.
//   - A Ledger, batch or scan file that cannot be read is moved aside to a
//     quarantine name and treated as empty; re-sent rows are harmless. A flush
//     file that cannot be read reads as no stamps and is moved aside by the
//     next write.
//
// The lock is flock(2), so the package builds on unix only. Releases target
// darwin and linux, and no other platform has a stub.
package usagestate
