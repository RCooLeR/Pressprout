package httpapi

// sessionCapabilityList reads the capabilities of a decoded session reply.
func sessionCapabilityList(session map[string]any) []string {
	raw, _ := session["capabilities"].([]any)
	names := make([]string, 0, len(raw))
	for _, item := range raw {
		if name, ok := item.(string); ok {
			names = append(names, name)
		}
	}
	return names
}
