package reviewloop

import (
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"
)

func TestALedgerWhoseAnswerMissesAKeyIsUnreadable(t *testing.T) {
	good := obj{"question": "q", "option": "defer", "by": "o", "url": "u", "at": "t", "passes": int64(1)}
	if err := checkAnswerShape(0, good); err != nil {
		t.Errorf("a whole answer is refused: %v", err)
	}
	for _, key := range ledgerdoc.SortedKeys(map[string]bool{"question": true, "option": true, "by": true, "url": true, "at": true, "passes": true}) {
		bad := obj{}
		for k, v := range good {
			if k != key {
				bad[k] = v
			}
		}
		if checkAnswerShape(0, bad) == nil {
			t.Errorf("an answer without %s is read", key)
		}
	}
}
