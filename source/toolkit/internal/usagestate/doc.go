// Package usagestate holds the usage Collector's per-machine state: the
// Outbox of rows Ingest has not yet answered, and the stamps and log a
// flusher keeps beside it. All of it lives under
// ${XDG_STATE_HOME:-~/.local/state}/agentic-toolkit/usage/, a directory agtk
// owns (mode 0700, files 0600) and nothing commits.
//
// Layout:
//
//	usage.lock      flock target serialising the writers of the state and the readers but ReadReport and FlushState
//	deliver.lock    flock target held by the one flusher posting the Outbox and stamping its outcome
//	outbox/         one file per pending batch: {"version": 2, "id": "<hex>", "destination": "...", "rows": [...]}
//	flush.json      {"version": 1, "destination": "...", "last_flush": "<RFC 3339>", "last_failure": "<RFC 3339>", "failure_reason": "..."}
//	counters.json   {"version": 1, "unregistered_drops": n, "overflow_drops": n, "ignored_events": n, "rejected_rows": n, "lost_rows": n}
//	sessions.json   {"version": 1, "sessions": {"<session id>": {"project": "...", "repo": "...", "monitoring_environment": "...", "parent_session_id": "...", "destination": "...", "cwd_digest": "<sha256 hex>", "last_seen": "<RFC 3339>", "last_event": "<RFC 3339>", "source": "..."}}}
//	log.lock        flock target serialising appends to, and rotation of, the log
//	rejected.log    one JSON line per rejected row, keyed by request_id; rejected.log.1 the generation before
//
// Other files in the directory are not read.
//
// The Outbox holds the rows themselves, keyed by request_id, so a batch
// Ingest has not answered is retried until it is. A row is staged unless its
// request_id is already pending; nothing records which rows were delivered,
// so a row given again after its batch was acknowledged is sent again, and
// Ingest's upsert on request_id counts it once. The Outbox is bounded in
// bytes of serialised batches by the Store's bound: when a new batch does not
// fit, the oldest batches are deleted until it does and their rows are
// counted as dropped, and a bound of 0 holds nothing. A batch Ingest answers
// is acknowledged even when some of its rows were rejected: a rejected row is
// invalid for the contract and re-sending it cannot succeed, so it is written
// to rejected.log and never retried. A row too large for a batch of its own
// to fit the bound is logged there too, and so is a rejected row that was sent
// without the Outbox; neither names a batch.
//
// The flush stamps record the last flush that left nothing pending for its
// destination and the last that failed. They belong to the one destination the
// file names: a Store bound to another starts them from zero when it writes.
// FlushState reads them without the lock so a caller can decide to return
// before waiting for it. The log is capped at 256 KiB with one rotated
// generation.
//
// The counters and the session table are read and written under the same lock.
// A session idle for SessionIdle is removed by EvictSessions; times are passed
// in by the caller, as with the flush stamps.
//
// Caller contract:
//
//   - Every state file is read and written under the lock, except that
//     ReadReport reads every one, and FlushState reads flush.json, without it,
//     and the log is appended to under the log lock, taken while the state
//     lock is held. Every state file is replaced by an atomic rename, so a
//     read without the lock sees a whole file, and a process killed at any
//     point leaves each one whole. Callers in one process take the state lock in the order they
//     asked for it. A caller that cannot take a lock within a bounded wait
//     gets ErrBusy rather than hanging.
//   - A flusher takes the delivery lock with TryDeliver before reading the
//     pending batches and holds it until the flush's outcome is stamped. One
//     that cannot take it does not post: another flusher is delivering. The
//     delivery lock is always taken before the state lock, never while
//     holding it.
//   - Stage does not take the delivery lock, so it may drop a batch a flusher
//     has read through Pending or PendingHere and is sending. That batch's rows then count
//     as dropped and may still be delivered; acknowledging it is a no-op.
//   - A batch file that cannot be read, or carries another version, is moved
//     aside to a quarantine name and treated as absent. A flush file that
//     cannot be read reads as no stamps and is moved aside by the next write.
//
// The lock is flock(2), so the package builds on unix only. Releases target
// darwin and linux, and no other platform has a stub.
package usagestate
