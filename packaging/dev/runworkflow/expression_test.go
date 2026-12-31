package main

import "testing"

func testRunner() runner {
	return runner{
		contexts: map[string]string{"github.event_name": "workflow_dispatch", "github.ref_name": "main", "inputs.version": "v1"},
		env:      map[string]string{"VERSION": "v1"},
	}
}

func TestExpand(t *testing.T) {
	for text, want := range map[string]string{
		"dist/${{ env.VERSION }}.zip": "dist/v1.zip",
		"${{ github.event_name == 'push' && github.ref_name || inputs.version }}":        "v1",
		"${{ vars.WIMLIB_COMPLIANCE_RECORD_PATH || 'docs/legal/wimlib' }}":               "docs/legal/wimlib",
		"${{ vars.RELEASE_COMPLIANCE_RECORD_PATH != '' && '1' || '0' }}":                 "0",
		"${{ vars.MACOS_PRODUCTION_READY == 'true' && secrets.SIGNING_IDENTITY || '' }}": "",
		"${{ 'it''s' }}": "it's",
		"no expression":  "no expression",
	} {
		if got, err := testRunner().expand(text); err != nil || got != want {
			t.Errorf("expand(%q) = %q, %v; want %q", text, got, err, want)
		}
	}
}

func TestExpandRejectsUnsupportedExpressions(t *testing.T) {
	for _, text := range []string{"${{ matrix.arch }}", "${{ contains('a', 'b') }}", "${{ 'a' 'b' }}"} {
		if got, err := testRunner().expand(text); err == nil {
			t.Errorf("expand(%q) = %q, want an error", text, got)
		}
	}
}

func TestSelectStepsRejectsRenamedStep(t *testing.T) {
	j := job{Steps: []step{{Name: "build"}, {Name: "test"}, {Uses: "actions/upload-artifact@v4"}}}
	if _, err := j.selectSteps([]string{"package"}); err == nil {
		t.Error("a missing step name was accepted")
	}
	steps, err := j.selectSteps([]string{"test"})
	if err != nil || len(steps) != 2 || steps[0].Name != "test" || !steps[1].isUpload() {
		t.Errorf("selectSteps = %+v, %v", steps, err)
	}
}
