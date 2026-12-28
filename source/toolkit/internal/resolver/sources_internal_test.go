package resolver

import (
	"reflect"
	"testing"
)

func TestDefinitionSourcesAreOrderedByURLThenRefThenSHAAndAPinBeforeALiveOne(t *testing.T) {
	ts := &traversalState{sources: newSourceTable()}
	for _, s := range []struct {
		url string
		rr  ResolvedRef
	}{
		{"b.git", ResolvedRef{Ref: "main", SHA: "1"}},
		{"a.git", ResolvedRef{Ref: "v2", SHA: "1"}},
		{"a.git", ResolvedRef{Ref: "v1", SHA: "2"}},
		{"a.git", ResolvedRef{Ref: "v1", SHA: "1", Live: true}},
		{"a.git", ResolvedRef{Ref: "v1", SHA: "1"}},
	} {
		ts.sources.add(s.url, s.rr.Ref, s.rr, SourceDefinition)
	}

	var got []srcKey
	for _, s := range ts.orderedSources() {
		got = append(got, srcKey{URL: s.URL, Ref: s.Ref, SHA: s.SHA, Live: s.Live})
	}
	want := []srcKey{
		{"a.git", "v1", "1", false},
		{"a.git", "v1", "1", true},
		{"a.git", "v1", "2", false},
		{"a.git", "v2", "1", false},
		{"b.git", "main", "1", false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("order = %+v, want %+v", got, want)
	}
}
