package tests

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

const issueEventsPath = issuePath + "/events"

// restEvent renders one issue event as REST reports it.
func restEvent(id int, event, label, actor string, at time.Time) string {
	labelField := ""
	if label != "" {
		labelField = fmt.Sprintf(`,"label":{"name":%q}`, label)
	}
	return fmt.Sprintf(`{"id":%d,"event":%q,"actor":%s,"created_at":%q%s}`, id, event, actor, at.Format(time.RFC3339), labelField)
}

const octocatActor = `{"login":"octocat","type":"User"}`

// restEvents renders a page of label events numbered from first, one a second.
func restEvents(start time.Time, first, count int) string {
	events := make([]string, count)
	for i := range events {
		events[i] = restEvent(first+i, "labeled", "bug", octocatActor, start.Add(time.Duration(first+i)*time.Second))
	}
	return "[" + strings.Join(events, ",") + "]"
}

func TestLabelEventsAreReadOverRESTWithTheirActors(t *testing.T) {
	start := mustTime(t, "2026-01-01T00:00:00Z")
	c, net := readClient(t, get(issueEventsPath, 200, "["+strings.Join([]string{
		restEvent(1, "labeled", "agtk:queued", octocatActor, start),
		restEvent(2, "assigned", "", octocatActor, start),
		restEvent(3, "unlabeled", "agtk:queued", "null", start),
		restEvent(4, "labeled", "agtk:queued", `{"login":"factory[bot]","type":"Bot"}`, start.Add(time.Second)),
	}, ",")+"]"))
	events, err := c.ReadLabelEvents(context.Background(), 12)
	if err != nil {
		t.Fatal(err)
	}
	net.done()
	if len(events) != 3 {
		t.Fatalf("read %d events, want the 3 label events: %+v", len(events), events)
	}
	if !events[0].Added || events[0].Actor == nil || events[0].Actor.Login != "octocat" || events[0].Actor.Type != "User" {
		t.Errorf("first event = %+v", events[0])
	}
	if events[1].Added || events[1].Actor != nil {
		t.Errorf("a removal by a deleted account read as %+v", events[1])
	}
	if last := events[2]; last.Label != "agtk:queued" || last.Actor.Login != "factory[bot]" || last.Actor.Type != "Bot" ||
		!last.CreatedAt.Equal(start.Add(time.Second)) {
		t.Errorf("last event = %+v", last)
	}
}

func TestLabelEventsOverRESTAreReadPageByPageToTheirEnd(t *testing.T) {
	start := mustTime(t, "2026-01-01T00:00:00Z")
	c, net := readClient(t,
		get(issueEventsPath, 200, restEvents(start, 1, 100)),
		get(issueEventsPath, 200, restEvents(start, 101, 1)))
	events, err := c.ReadLabelEvents(context.Background(), 12)
	if err != nil {
		t.Fatal(err)
	}
	net.done()
	if len(events) != 101 {
		t.Errorf("read %d events, want 101", len(events))
	}
	for i, want := range []string{"per_page=100&page=1", "per_page=100&page=2"} {
		if got := net.seen[i].URL.RawQuery; got != want {
			t.Errorf("call %d asked for %q, want %q", i+1, got, want)
		}
	}
}

func TestLabelEventsOverRESTThatCannotBeReadWholeAreRefused(t *testing.T) {
	start := mustTime(t, "2026-01-01T00:00:00Z")
	endless := make([]exchange, 40)
	for i := range endless {
		endless[i] = get(issueEventsPath, 200, restEvents(start, 1+i*100, 100))
	}
	for name, tc := range map[string]struct {
		exchanges []exchange
		want      string
	}{
		"never ends":     {endless, "did not end after 40 pages"},
		"repeats a page": {[]exchange{endless[0], endless[0]}, "twice"},
		"runs backwards": {[]exchange{get(issueEventsPath, 200, "["+restEvent(1, "labeled", "a", octocatActor, start.Add(time.Second))+
			","+restEvent(2, "labeled", "b", octocatActor, start)+"]")}, "not in the order"},
		"names no label": {[]exchange{get(issueEventsPath, 200, "["+restEvent(1, "labeled", "", octocatActor, start)+"]")}, "naming no label"},
		"no id":          {[]exchange{get(issueEventsPath, 200, "["+restEvent(0, "labeled", "a", octocatActor, start)+"]")}, "with no id"},
		"zero time":      {[]exchange{get(issueEventsPath, 200, "["+restEvent(1, "labeled", "a", octocatActor, time.Time{})+"]")}, "not in the order"},
		"runs backwards across pages": {[]exchange{endless[0],
			get(issueEventsPath, 200, "["+restEvent(101, "labeled", "a", octocatActor, start)+"]")}, "not in the order"},
		"second page fails": {[]exchange{endless[0], get(issueEventsPath, 502, `{"message":"Bad Gateway"}`)}, "502"},
	} {
		t.Run(name, func(t *testing.T) {
			c, net := readClient(t, tc.exchanges...)
			events, err := c.ReadLabelEvents(context.Background(), 12)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one naming %q", err, tc.want)
			}
			if events != nil {
				t.Errorf("a refused read handed over %d events", len(events))
			}
			net.done()
		})
	}
}

func TestAnIssueCarriesItsBodyAndTheKindOfItsAuthor(t *testing.T) {
	c, _ := readClient(t, get(issuePath, 200, `{"number":12,"state":"open","body":"a\r\nb ","user":{"login":"factory[bot]","type":"Bot"}}`))
	issue, err := c.ReadIssue(context.Background(), 12)
	if err != nil {
		t.Fatal(err)
	}
	if issue.Body != "a\r\nb " || issue.AuthorType != "Bot" {
		t.Errorf("read %+v", issue)
	}
}

// An event id is a 64-bit integer, so neighbouring large ids are two events.
func TestNeighbouringLargeEventIDsAreTwoEvents(t *testing.T) {
	start := mustTime(t, "2026-01-01T00:00:00Z")
	c, _ := readClient(t, get(issueEventsPath, 200, "["+restEvent(1<<53, "labeled", "a", octocatActor, start)+
		","+restEvent(1<<53+1, "labeled", "b", octocatActor, start)+"]"))
	if events, err := c.ReadLabelEvents(context.Background(), 12); err != nil || len(events) != 2 {
		t.Errorf("events = %+v, err = %v", events, err)
	}
}

// Issue numbers start at 1, so 1 is read and 0 never reaches GitHub.
func TestLabelEventsAreReadFromTheFirstIssueOn(t *testing.T) {
	c, net := readClient(t, get("/repos/acme/widgets/issues/1/events", 200, `[]`))
	if events, err := c.ReadLabelEvents(context.Background(), 1); err != nil || len(events) != 0 {
		t.Errorf("issue 1: %+v, err = %v", events, err)
	}
	net.done()
	if _, err := c.ReadLabelEvents(context.Background(), 0); err == nil || !strings.Contains(err.Error(), "not an issue number") {
		t.Errorf("issue 0: err = %v", err)
	}
}
