package bump

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

func TestReachedListsLiveSourcesByURLThenRef(t *testing.T) {
	live := NewLive(nil, time.Time{}, 0)
	p := NewProvider(nil, nil, live, nil)
	for _, k := range []srcKey{{"https://b", "v1"}, {"https://a", "v9"}, {"https://a", "v10"}, {"https://c", "v0"}, {"https://a", "v2"}} {
		live.reached[k] = Reached{URL: k.URL, Ref: k.Ref}
		p.liveKeys[k] = true
	}
	live.reached[srcKey{"https://z", "v1"}] = Reached{URL: "https://z", Ref: "v1"}

	got := p.Reached()
	want := []srcKey{{"https://a", "v10"}, {"https://a", "v2"}, {"https://a", "v9"}, {"https://b", "v1"}, {"https://c", "v0"}}
	if len(got) != len(want) {
		t.Fatalf("Reached = %+v, want %+v", got, want)
	}
	for i, w := range want {
		if got[i].URL != w.URL || got[i].Ref != w.Ref {
			t.Errorf("Reached[%d] = %s@%s, want %s@%s", i, got[i].URL, got[i].Ref, w.URL, w.Ref)
		}
	}
}

func TestLiveRefusesWhatItCannotProbe(t *testing.T) {
	boom := errors.New("boom")
	tags := sourcestore.RemoteRefs{Tags: []sourcestore.RemoteRef{{Name: "v1"}}, Heads: []sourcestore.RemoteRef{{Name: "main"}}}
	for name, tc := range map[string]struct {
		prober *fakeProber
		ref    string
	}{
		"the default branch":                  {&fakeProber{defaultErr: boom}, ""},
		"the default branch's own resolution": {&fakeProber{refsErr: boom}, ""},
		"the refs":                            {&fakeProber{refsErr: boom}, "v1"},
		"a tag's date":                        {&fakeProber{refs: tags, dateErr: boom}, "v1"},
		"a branch's head":                     {&fakeProber{refs: tags, branchErr: boom}, "main"},
		"a commit's date":                     {&fakeProber{refs: tags, dateErr: boom}, strings.Repeat("a", 40)},
	} {
		live := NewLive(tc.prober, time.Unix(0, 0), time.Hour)
		if _, err := live.resolve("https://h/o/r.git", tc.ref); !errors.Is(err, boom) {
			t.Errorf("%s: error = %v, want the probe's own", name, err)
		}
		if live.has("https://h/o/r.git", tc.ref) {
			t.Errorf("%s: a failed resolution was remembered", name)
		}
	}
}
