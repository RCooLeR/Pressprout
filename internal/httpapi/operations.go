package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"sync"

	"github.com/RCooLeR/Pressprout/internal/operationcatalog"
)

// OperationCatalog describes the complete configured-registration superset.
// Its entries never grant machine HTTP or admin MCP access. Runtime service
// availability and existing handler/domain authorization remain independent.
func OperationCatalog() (*operationcatalog.Catalog, error) { return loadOperationCatalog() }

var loadOperationCatalog = sync.OnceValues(func() (*operationcatalog.Catalog, error) { return operationcatalog.Parse(openAPI) })

type operationMux struct {
	editorialMux
	patterns []string
	// catalog and modules let a route of a built-in module answer 404
	// module_disabled while the module is off (see gateModule).
	catalog *operationcatalog.Catalog
	modules interface {
		ModuleOn(context.Context, string) bool
	}
}

func (m *operationMux) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	m.patterns = append(m.patterns, pattern)
	m.editorialMux.HandleFunc(pattern, m.gateModule(pattern, handler))
}
func operationRegistrars(c Config) []operationcatalog.Registration {
	// The editorial bearer routes are always registered; the agents module gates them.
	result := []operationcatalog.Registration{operationcatalog.ExternalEditorialRegistration}
	if c.RemoteMCP != nil {
		result = append(result, operationcatalog.RemoteMCPRegistration)
	}
	if c.SecurityAdmin != nil {
		result = append(result, operationcatalog.SecurityAdminRegistration)
	}
	return result
}
func validateOperationRegistrations(catalog *operationcatalog.Catalog, mux *operationMux, c Config) error {
	if err := catalog.ValidateRegistrations(mux.patterns, operationRegistrars(c)); err != nil {
		return fmt.Errorf("admin operation catalog: %w", err)
	}
	return nil
}
