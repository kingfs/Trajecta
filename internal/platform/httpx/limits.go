package httpx

// Body size limits for management endpoints. The default is small because a
// management payload is a configuration document, not a model body; the larger
// limit is for the probe/detect calls whose request carries a full provider
// configuration.
const (
	// DefaultMaxBodyBytes bounds a normal JSON request body (1 MiB).
	DefaultMaxBodyBytes int64 = 1 << 20
	// LargeMaxBodyBytes bounds a probe/configuration payload (8 MiB).
	LargeMaxBodyBytes int64 = 8 << 20
)
