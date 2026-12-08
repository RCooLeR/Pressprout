package editorialservice

import (
	"encoding/json"
	"testing"
)

// A draft created without a body, or with a null one, starts empty; any other
// body is kept for the native validation.
func TestCreationBody(t *testing.T) {
	for _, raw := range []string{"", "  ", "null", " null "} {
		if got := creationBody(json.RawMessage(raw)); string(got) != string(EmptyBody) {
			t.Errorf("body %q became %q", raw, got)
		}
	}
	for _, raw := range []string{"[]", `{"format":"pressprout.blocks","version":1,"blocks":[]}`, "7"} {
		if got := creationBody(json.RawMessage(raw)); string(got) != raw {
			t.Errorf("body %q was replaced with %q", raw, got)
		}
	}
}
