package proxy

import (
	"net/http"

	"github.com/kingfs/Trajecta/internal/recorder"
)

// recordingPrepareFailureMessage is the stable client-visible message for a
// request rejected because its recording could not be prepared. It deliberately
// omits the underlying filesystem error so internal paths and host details do
// not leak on the data plane; the system event carries the reason for operators.
const recordingPrepareFailureMessage = "Failed to prepare recording for this request"

// recordRecordingPrepareFailure writes the recording_prepare_failed system
// event for one prepare failure. Every path that prepares a cassette calls it,
// including auxiliary failure rows that already return an error to the client:
// a recording that cannot be written must not fail silently.
func (h *Handler) recordRecordingPrepareFailure(r *http.Request, stage string, cause error) {
	if h == nil || h.recorder == nil || cause == nil {
		return
	}
	h.recorder.RecordPrepareFailure(r, stage, cause)
	recorder.NotifyFinalizeFailure(r, cause)
}

// failRecordingPrepare is the fail-closed answer for a request that cannot be
// recorded: the client gets a 5xx with the protocol-family error envelope and
// the failure is recorded as a system event.
func (h *Handler) failRecordingPrepare(w http.ResponseWriter, r *http.Request, stage string, cause error) {
	h.recordRecordingPrepareFailure(r, stage, cause)
	writeProxyError(w, r, http.StatusInternalServerError, "internal_error", recordingPrepareFailureMessage)
}
