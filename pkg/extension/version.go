package extension

import "pressprout/internal/apiversion"

const (
	HostVersion        = "1.2.0"
	coreContentVersion = "1.0.0"
)

// ValidVersion reports whether raw is a supported stable major.minor.patch version.
func ValidVersion(raw string) bool {
	return apiversion.Valid(raw)
}

// CompareVersions compares two supported stable versions. The second result
// reports whether both versions were syntactically valid.
func CompareVersions(a, b string) (int, bool) {
	return apiversion.Compare(a, b)
}
