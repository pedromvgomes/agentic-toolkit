package collector

import (
	"context"
	"net/http"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// forward stages rows in the Outbox and returns the status the exporter is
// answered with and what Stage did, adding what it let go to delta. The
// exporter does not retry, so a status of 200 means every row is held or was
// answered by ingest. A waiting child's rows are the exception: their exporter
// is answered 200 before they get here, and forwardSettled counts them when
// this fails.
//
// Rows the Outbox holds are answered 200 at once and left to the flush loop,
// which is triggered. Rows it does not hold, because its bound is 0, are sent
// before the reply, under ctx bounded by the request timeout. A send that fails
// answers 503, since the exporter may not treat the export as delivered; the
// rows of the requests ingest answered before it failed are counted as
// accepted or rejected, and only the rest are counted lost. The rejected rows
// are logged to rejected.log whether or not the send failed. The send is
// stamped as the last flush or the last failure, as a flush is, except that one
// cut off because ctx ended is stamped as neither.
func (s *Server) forward(ctx context.Context, rows []usagerow.Row, delta *usagestate.Counters) (int, usagestate.StageResult) {
	if len(rows) == 0 {
		return http.StatusOK, usagestate.StageResult{}
	}
	res, err := s.store.Stage(rows)
	// A row too large for a batch of its own is let go for the bound's sake,
	// as a displaced one is; Stage has logged it to rejected.log.
	delta.OverflowDrops += int64(res.Dropped + res.Rejected)
	if err != nil {
		return http.StatusServiceUnavailable, res
	}
	if res.Staged > 0 {
		s.kickFlush()
	}
	if res.NotHeld == 0 {
		return http.StatusOK, res
	}
	send := firstOfEachID(rows)
	sendCtx := ctx
	if s.timeout > 0 {
		var cancel context.CancelFunc
		sendCtx, cancel = context.WithTimeout(ctx, s.timeout)
		defer cancel()
	}
	answer, sendErr := s.sender.Send(sendCtx, send)
	answered := answer.Accepted + len(answer.Rejected)
	delta.RejectedRows += int64(len(answer.Rejected))
	if len(answer.Rejected) > 0 {
		// Failing to write the log changes neither the reply nor the counters:
		// ingest has answered these rows, and no batch holds them for a retry.
		_ = s.store.LogRejected(rejectedRows(answer.Rejected))
	}
	if sendErr != nil {
		delta.LostRows += int64(len(send) - answered)
		// Judged on ctx: the request timeout running out is a failure.
		_ = s.failed(ctx, sendErr)
		return http.StatusServiceUnavailable, res
	}
	// The stamp is a diagnostic: the rows are delivered whether or not it is
	// written.
	_, _ = s.store.RecordFlushIfDrained(s.now())
	return http.StatusOK, res
}

// firstOfEachID returns rows with every repeat of an earlier row's request id
// left out. Stage does the same for the rows it holds.
func firstOfEachID(rows []usagerow.Row) []usagerow.Row {
	seen := make(map[string]struct{}, len(rows))
	out := make([]usagerow.Row, 0, len(rows))
	for _, r := range rows {
		if _, dup := seen[r.RequestID]; dup {
			continue
		}
		seen[r.RequestID] = struct{}{}
		out = append(out, r)
	}
	return out
}

// count adds delta to the stored counters. An all-zero delta writes nothing,
// so a request that let nothing go touches no counter file. The counters are
// diagnostics: failing to write them changes nothing the exporter is
// answered, and no answer may claim a row ingest saw was lost.
func (s *Server) count(delta usagestate.Counters) {
	if delta == (usagestate.Counters{}) {
		return
	}
	_ = s.store.AddCounters(delta)
}
