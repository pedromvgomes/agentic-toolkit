package tests

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestTheLatestBaseChangeIsTheLastRetargetOrForcePush(t *testing.T) {
	start := mustTime(t, "2026-01-01T00:00:00Z")
	byHand := restEvent(101, "base_ref_changed", "", octocatActor, start.Add(time.Hour))
	byGitHub := restEvent(102, "automatic_base_change_succeeded", "", octocatActor, start.Add(2*time.Hour))
	forcePushed := restEvent(104, "base_ref_force_pushed", "", octocatActor, start.Add(3*time.Hour))
	others := restEvent(103, "automatic_base_change_failed", "", octocatActor, start.Add(4*time.Hour))
	for name, tc := range map[string]struct {
		lastPage string
		want     time.Time
	}{
		"never":        {others, time.Time{}},
		"by hand":      {byHand + "," + others, start.Add(time.Hour)},
		"by GitHub":    {byHand + "," + byGitHub + "," + others, start.Add(2 * time.Hour)},
		"force-pushed": {byHand + "," + byGitHub + "," + forcePushed + "," + others, start.Add(3 * time.Hour)},
	} {
		t.Run(name, func(t *testing.T) {
			c, net := readClient(t, get(issueEventsPath, 200, restEvents(start, 1, 100)), get(issueEventsPath, 200, "["+tc.lastPage+"]"))
			got, err := c.ReadLatestBaseChange(context.Background(), 12)
			if err != nil || !got.Equal(tc.want) {
				t.Errorf("got %v, %v, want %v", got, err, tc.want)
			}
			net.done()
		})
	}
}

func TestALatestBaseChangeThatCannotBeReadWholeIsAnError(t *testing.T) {
	start := mustTime(t, "2026-01-01T00:00:00Z")
	c, net := readClient(t, get(issueEventsPath, 200, restEvents(start, 1, 100)), get(issueEventsPath, 502, `{"message":"Bad Gateway"}`))
	if got, err := c.ReadLatestBaseChange(context.Background(), 12); err == nil || !strings.Contains(err.Error(), "502") || !got.IsZero() {
		t.Errorf("got %v, err = %v, want an error naming 502", got, err)
	}
	net.done()
}
