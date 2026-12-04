package storage

// SetTaxonomyDeleteTestHook exposes the existing provision seam to external integration tests.
func SetTaxonomyDeleteTestHook(s *Store, hook func(string) error) { s.provisionHook = hook }
