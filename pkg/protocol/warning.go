package protocol

import "fmt"

// Warning is one lossy conversion finding. It survives here after the legacy
// conversion engine was deleted (Task 3.50) because the gateway still reports
// conversion losses in this shape to the client.
type Warning struct {
	Field  string
	Reason string
	Fatal  bool
}

func (w Warning) Error() string { return fmt.Sprintf("protocol: %s: %s", w.Field, w.Reason) }
