package httpapi

import (
	"fmt"
	"net/http"
	"sync"

	"pressprout/internal/operationcatalog"
)

// OperationCatalog describes the complete configured-registration superset.
// Its entries never grant machine HTTP or admin MCP access. Runtime service
// availability and existing handler/domain authorization remain independent.
func OperationCatalog() (*operationcatalog.Catalog, error) { return loadOperationCatalog() }

var loadOperationCatalog = sync.OnceValues(func() (*operationcatalog.Catalog, error) { return operationcatalog.Parse(openAPI) })

type operationMux struct {
	editorialMux
	patterns []string
}

func (m *operationMux) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	m.patterns = append(m.patterns, pattern)
	m.editorialMux.HandleFunc(pattern, handler)
}
func operationRegistrars(c Config) []operationcatalog.Registration {
	var result []operationcatalog.Registration
	if c.ExternalEditorial {
		result = append(result, operationcatalog.ExternalEditorialRegistration)
	}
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
