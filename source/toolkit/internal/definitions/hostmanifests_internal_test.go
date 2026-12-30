package definitions

import (
	"testing"
	"testing/fstest"
)

func TestAHostManifestNotNamedAfterAComponentIsRefused(t *testing.T) {
	t.Cleanup(func() { hostErr = nil })
	loadHost(fstest.MapFS{"hostmanifests/other.yaml": {}})
	const want = `host manifest other.yaml: name must start with "component."`
	if hostErr == nil || hostErr.Error() != want {
		t.Errorf("error = %v, want %s", hostErr, want)
	}
}
