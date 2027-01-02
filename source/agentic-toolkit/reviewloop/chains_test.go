package reviewloop

import (
	"reflect"
	"strings"
	"testing"
)

// finding is a triaged ledger entry of pass at a.go's line, as the triage
// checker records one.
func finding(pass int64, fp, severity, decision, outcome string) obj {
	return obj{"pass": pass, "fingerprint": fp, "path": "a.go", "line": int64(3), "severity": severity,
		"decision": decision, "escalation": nil, "outcome": outcome, "reason": "", "evidence": []any{},
		"dismissal_check": nil}
}

// fixed is an entry of pass fixed by commit, landing on lands when it is given.
func fixed(pass int64, fp, commit string, lands ...any) obj {
	e := finding(pass, fp, "RED", "fix", "fixed")
	e["commit"] = commit
	if len(lands) > 0 {
		e["lands_on"] = lands[0]
	}
	return e
}

func landing(commit string, fps ...any) map[string]any {
	return map[string]any{"commit": commit, "fingerprints": fps}
}

// What joins two findings in one chain is a fix they share, by making it or by
// landing on it, or the redesign they were carried from. Nothing else does.
func TestAChainHoldsOnlyWhatSharesAFixOrARedesign(t *testing.T) {
	from := func(fp, chain string) obj {
		f := finding(1, fp, "RED", "fix", "unfixed")
		f["redesigned_chain"] = chain
		return f
	}
	ledger := obj{"entries": []any{
		fixed(1, "one", "c1"), fixed(1, "same-commit", "c1"), fixed(1, "alone", "c2"),
		from("carried", "r1"), from("carried-too", "r1"), from("carried-alone", "r2"),
		finding(1, "in-none", "RED", "fix", "unfixed"), fixed(2, "on-one", "c3", landing("c1", "one")),
	}}
	var got []string
	for _, chain := range chains(ledger) {
		var fps []string
		for _, e := range chain {
			fps = append(fps, e["fingerprint"].(string))
		}
		got = append(got, strings.Join(fps, " "))
	}
	want := []string{"alone", "carried carried-too", "carried-alone", "one same-commit on-one"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the chains are %q, want %q", got, want)
	}
}
