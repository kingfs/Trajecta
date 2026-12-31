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

// responseCassetteBodyWrite is the low-level write seam used by the bounded
// async body writer. It reads responseCassetteWrite at call time so the
// existing failure-injection hook keeps covering the asynchronous body path
// even when a test replaces it after the writer was created.
func responseCassetteBodyWrite(f *os.File, data []byte) (int, error) {
	return responseCassetteWrite(f, data)
}

// responseCassetteBody returns the bounded async writer a response pipeline
// records its body into, or nil when the recording is unavailable or has
// already been aborted. Headers and separators are still written synchronously
// before this writer is created, so the cassette layout keeps headers before
// body. The body writer uses responseCassetteWrite as its low-level write seam
// so tests can still inject ENOSPC/EDQUOT/EIO failures into the async path.
func responseCassetteBody(rec *recorder.Recorder, logInfo *recorder.LogInfo, stage string) io.Writer {
	if logInfo == nil || logInfo.File == nil {
		return nil
	}
	writer := rec.BeginBodyWriter(logInfo, stage, responseCassetteBodyWrite)
	if writer == nil {
		return nil
	}
	return writer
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
