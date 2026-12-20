package collector

import (
	"context"
	"net/http"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// forward stages rows in the Outbox and returns the status the exporter is
// answered with, adding what it let go to delta. The exporter does not retry,
// so a status of 200 means every row is held or was answered by ingest.
//
// Rows the Outbox holds are answered 200 at once and left to the flush loop,
// which is triggered. Rows it does not hold, because its bound is 0, are sent
// before the reply, under a context bounded by the request timeout and not
// cancelled by the exporter hanging up: ingest may store a row whose request
// was abandoned, and a send cut short would count it lost. A send that fails
// answers 503, since the exporter may not treat the export as delivered; the
// rows of the requests ingest answered before it failed are counted as
// accepted or rejected, and only the rest are counted lost.
func (s *Server) forward(ctx context.Context, rows []usagerow.Row, delta *usagestate.Counters) int {
	if len(rows) == 0 {
		return http.StatusOK
	}
	res, err := s.store.Stage(rows)
	// A row too large for a batch of its own is let go for the bound's sake,
	// as a displaced one is; Stage has logged it to rejected.log.
	delta.OverflowDrops += int64(res.Dropped + res.Rejected)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	if res.Staged > 0 {
		s.kickFlush()
	}
	if res.NotHeld == 0 {
		return http.StatusOK
	}
	send := firstOfEachID(rows)
	ctx = context.WithoutCancel(ctx)
	if s.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.timeout)
		defer cancel()
	}
	answer, err := s.sender.Send(ctx, send)
	if err != nil {
		delta.RejectedRows += int64(len(answer.Rejected))
		delta.LostRows += int64(len(send) - answer.Accepted - len(answer.Rejected))
		return http.StatusServiceUnavailable
	}
	delta.RejectedRows += int64(len(answer.Rejected))
	return http.StatusOK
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
