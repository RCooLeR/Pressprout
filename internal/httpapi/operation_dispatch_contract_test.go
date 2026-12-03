package httpapi

import (
	"testing"

	"pressprout/internal/machineops"
)

func TestPerCallOperationDispatchAllowlist(t *testing.T) {
	for _, route := range machineops.PerCallRoutes() {
		if actual := personalKeyOperation(route.Method, route.Pattern); actual != route.ID {
			t.Errorf("%s %s: got %q, want %q", route.Method, route.Pattern, actual, route.ID)
		}
	}
}
