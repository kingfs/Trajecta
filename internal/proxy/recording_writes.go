package proxy

import (
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/kingfs/Trajecta/internal/recorder"
	"github.com/kingfs/Trajecta/internal/redaction"
)

// responseCassetteWrite writes response bytes to an open cassette. It is a
// variable so tests can inject ENOSPC/EDQUOT/EIO without filling the test
// machine's disk; production uses the standard file write.
var responseCassetteWrite = func(f *os.File, data []byte) (int, error) {
	return f.Write(data)
}

// cassetteWriter adapts an open cassette file to io.Writer for the response
// pipelines so their body writes go through responseCassetteWrite too.
type cassetteWriter struct{ file *os.File }

func (w cassetteWriter) Write(data []byte) (int, error) {
	return responseCassetteWrite(w.file, data)
}

// responseCassetteBody returns the writer a response pipeline records into, or
// nil when the recording is unavailable or has already been aborted.
func responseCassetteBody(logInfo *recorder.LogInfo) io.Writer {
	if logInfo == nil || logInfo.File == nil {
		return nil
	}
	return cassetteWriter{file: logInfo.File}
}

// abortRecordingWrite closes and removes a cassette whose response write
// failed. The recorder classifies ENOSPC/EDQUOT as the single capacity event
// and any other cause (or a failed removal) as `recording_write_failed`; the
// error message and cassette path are redacted at the metadata boundary. For
// the direct response write paths (pass-through, entry and auxiliary rows) the
// client-facing response is never altered by the abort; the local Responses
// internal model-call path instead wraps the cause in runtime.RecordingWriteError
// so its failure stays fail-closed without exposing the redacted detail to the
// client.
func abortRecordingWrite(rec *recorder.Recorder, logInfo *recorder.LogInfo, stage string, cause error) error {
	if rec == nil || logInfo == nil || cause == nil {
		return cause
	}
	abortErr := rec.AbortIncompleteRecording(logInfo, stage, cause)
	message := redaction.MetadataText(fmt.Sprint(abortErr))
	slog.Error("Failed to record response to cassette",
		"stage", stage,
		"path", redaction.MetadataText(logInfo.Path),
		"error", redaction.MetadataText(cause.Error()),
		"abort_error", message,
	)
	// Keep the classified cause reachable through errors.Is/As while the
	// operator-visible text (which callers may put in Meta.Error or audit event
	// messages) carries the same metadata redaction as the system event.
	return redactedError{message: message, err: abortErr}
}

type redactedError struct {
	message string
	err     error
}

func (e redactedError) Error() string { return e.message }
func (e redactedError) Unwrap() error { return e.err }
