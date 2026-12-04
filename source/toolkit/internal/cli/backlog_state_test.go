package cli

import (
	"testing"
)

// The flags are what a skill passes, so each is declared with its usage text
// and `--to` is required.
func TestTheStateCommandDeclaresItsFlags(t *testing.T) {
	cmd := newBacklogStateCmd(nil, clientSeam{})
	to := cmd.Flags().Lookup("to")
	if to == nil || to.Usage == "" || to.DefValue != "" {
		t.Errorf("--to = %+v, want a flag with usage text and no default", to)
	}
	if cmd.Flags().Lookup("to").Annotations["cobra_annotation_bash_completion_one_required_flag"] == nil {
		t.Error("--to is not required")
	}
	json := cmd.Flags().Lookup("json")
	if json == nil || json.Usage == "" || json.DefValue != "false" {
		t.Errorf("--json = %+v, want a boolean flag with usage text", json)
	}
}

func TestTheClosesCommandDeclaresItsJSONFlag(t *testing.T) {
	json := newBacklogClosesCmd(nil, clientSeam{}).Flags().Lookup("json")
	if json == nil || json.Usage == "" || json.DefValue != "false" {
		t.Errorf("--json = %+v, want a boolean flag with usage text", json)
	}
}
