package usageingest

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

func TestARowThatCannotBeEncodedFailsTheSendBeforeAnyRequest(t *testing.T) {
	doer := &fakeDoer{answer: func(*http.Request, int) reply { return reply{status: http.StatusOK} }}
	s, _ := newTestSender(t, doer)
	row := testRow(1)
	row.Timestamp = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)

	if _, err := s.Send(context.Background(), []usagerow.Row{row}); err == nil {
		t.Error("Send accepted a row json cannot encode")
	}
	if len(doer.requests) != 0 {
		t.Errorf("%d requests, want none", len(doer.requests))
	}
}

func TestFlushOfNoBatchesAcknowledgesNothing(t *testing.T) {
	s, _ := newTestSender(t, &fakeDoer{})
	fr, err := s.Flush(context.Background(), nil, func(usagestate.Batch, []Rejection) error {
		t.Error("ack called with no batch")
		return nil
	})
	if err != nil || fr.Acked != 0 || fr.Accepted != 0 || fr.Rejected != 0 {
		t.Errorf("Flush = %+v, %v; want nothing acknowledged", fr, err)
	}
}
