package collector

import (
	"context"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usageingest"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// flushInterval is the time between two flushes nothing triggered.
const flushInterval = 30 * time.Second

// kickFlush triggers a flush without waiting for it. A trigger made while one
// is already waiting is absorbed by it.
func (s *Server) kickFlush() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// flushLoop flushes on every trigger and every interval until Shutdown. After
// a flush that failed it ignores triggers until the next interval, so an
// endpoint that refuses the token, or is down, is not posted to on every
// export. Each interval also drops the labels and parent stamps of idle sessions.
func (s *Server) flushLoop() {
	defer close(s.flushDone)
	t := time.NewTicker(s.interval)
	defer t.Stop()
	failed := false
	for {
		select {
		case <-s.flushCtx.Done():
			return
		case <-t.C:
			s.labels.evict(s.now())
			s.children.evict(s.now())
		case <-s.kick:
			if failed {
				continue
			}
		}
		failed = s.flush(s.flushCtx) != nil
	}
}

// flush sends every batch bound to the Server's destination and acknowledges
// each that ingest answered. It sends nothing while another flusher holds the
// delivery lock. A batch bound to another destination is held for the token
// that names it. A failure leaves the failed batch and every later one
// pending and is stamped, unless ctx ended, which is Shutdown and not a
// failure of the endpoint.
func (s *Server) flush(ctx context.Context) error {
	release, ok, err := s.store.TryDeliver()
	if err != nil || !ok {
		return err
	}
	defer func() { _ = release() }()
	mine, err := s.store.PendingHere()
	if err != nil {
		return s.failed(ctx, err)
	}
	if len(mine) == 0 {
		return nil
	}
	if _, err := s.sender.Flush(ctx, mine, s.ack); err != nil {
		return s.failed(ctx, err)
	}
	_, err = s.store.RecordFlushIfDrained(s.now())
	return err
}

// ack removes a batch ingest answered, logging its rejected rows to
// rejected.log and counting them.
//
// A Stage that displaces a batch this flush is already sending counts the
// batch's rows as overflow drops, and ingest receives them all the same. The
// rows AckRejected reports gone are taken back out of OverflowDrops, so a row
// ingest answered is never counted as let go. They were each added once by
// that Stage, so OverflowDrops never ends below zero; it can read -n for the
// moment between this ack and the receiver adding the Stage's count.
func (s *Server) ack(b usagestate.Batch, rejected []usageingest.Rejection) error {
	gone, err := s.store.AckRejected(b, rejectedRows(rejected))
	if err != nil {
		return err
	}
	s.count(usagestate.Counters{RejectedRows: int64(len(rejected)), OverflowDrops: -int64(gone)})
	return nil
}

// rejectedRows returns ingest's rejections as the Store logs them.
func rejectedRows(rejected []usageingest.Rejection) []usagestate.Rejected {
	rs := make([]usagestate.Rejected, 0, len(rejected))
	for _, r := range rejected {
		rs = append(rs, usagestate.Rejected{RequestID: r.RequestID, Reason: r.Reason})
	}
	return rs
}

// failed stamps err as the last failed flush, unless ctx ended, and returns
// err. The Sender's errors carry no token.
func (s *Server) failed(ctx context.Context, err error) error {
	if ctx.Err() == nil {
		_ = s.store.RecordFailure(s.now(), err.Error())
	}
	return err
}
