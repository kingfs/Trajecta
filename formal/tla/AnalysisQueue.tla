------------------------- MODULE AnalysisQueue -------------------------
(***************************************************************************)
(* A model of the current analysis task ledger (analysis_jobs) and its    *)
(* delivery, as implemented by internal/store/job_store.go,                *)
(* internal/reanalysis and internal/jobqueue.                             *)
(*                                                                         *)
(* analysis_jobs is authoritative. A queued job is created either by a    *)
(* serving process (direct publish, phase pending) or offline (CLI/import  *)
(* writes the row and the outbox relay publishes it later, phase idle).   *)
(* A synchronous inline call creates the row already running with          *)
(* attempts = 1 and no broker message (phase inline).                      *)
(*                                                                         *)
(* The deployment supports one serve process; jobLocks serializes          *)
(* duplicate deliveries for the same job, so this model uses one delivery  *)
(* slot. Cross-instance concurrency, NATS MaxDeliver exhaustion and loss   *)
(* of the queue store are out of scope and documented as boundaries.       *)
(* AttemptLimit is a bounded-model-checking bound for the unbounded         *)
(* attempts counter (analysis has no business retry cap); it is not an     *)
(* implementation limit.                                                   *)
(***************************************************************************)

EXTENDS Naturals

CONSTANTS AttemptLimit

ASSUME AttemptLimit \in Nat /\ AttemptLimit >= 2

AnalysisStatuses == {"queued", "running", "completed", "failed", "canceled"}

VARIABLES
  astatus, aattempts, aphase, atoken,
  alastCompleteToken, alastFailToken

vars == << astatus, aattempts, aphase, atoken,
          alastCompleteToken, alastFailToken >>

(***************************************************************************)
(* Reachable initial states of one job:                                    *)
(*   1. created queued and announced to the broker;                        *)
(*   2. created queued offline, waiting for the relay;                     *)
(*   3. created inline as running/attempts=1 with no broker message.       *)
(***************************************************************************)
Init ==
  /\ alastCompleteToken = 0
  /\ alastFailToken = 0
  /\ (   (astatus = "queued" /\ aattempts = 0 /\ aphase = "pending" /\ atoken = 0)
      \/ (astatus = "queued" /\ aattempts = 0 /\ aphase = "idle" /\ atoken = 0)
      \/ (astatus = "running" /\ aattempts = 1 /\ aphase = "inline" /\ atoken = 1)
     )

(***************************************************************************)
(* The outbox relay publishes an offline-created queued row.               *)
(***************************************************************************)
RelayPublish ==
  /\ astatus = "queued"
  /\ aphase = "idle"
  /\ aphase' = "pending"
  /\ UNCHANGED << astatus, aattempts, atoken,
                  alastCompleteToken, alastFailToken >>

(***************************************************************************)
(* StartAnalysisJob: a broker delivery starts a queued row or resumes a    *)
(* running row left by a crashed worker. attempts + 1 is the token owned  *)
(* by this delivery.                                                       *)
(***************************************************************************)
StartQueued ==
  /\ aphase = "pending"
  /\ astatus \in {"queued", "running"}
  /\ aattempts < AttemptLimit
  /\ astatus' = "running"
  /\ aattempts' = aattempts + 1
  /\ aphase' = "inflight"
  /\ atoken' = aattempts + 1
  /\ UNCHANGED << alastCompleteToken, alastFailToken >>

(***************************************************************************)
(* A queued message for a terminal row (a duplicate or a stale delivery    *)
(* delivered after completion/cancellation) is acknowledged unchanged.     *)
(***************************************************************************)
DropStaleDelivery ==
  /\ aphase = "pending"
  /\ astatus \in {"completed", "failed", "canceled"}
  /\ aphase' = "idle"
  /\ atoken' = 0
  /\ UNCHANGED << astatus, aattempts,
                  alastCompleteToken, alastFailToken >>

(***************************************************************************)
(* MarkAnalysisJobCompleted: only the running owner with the current       *)
(* attempts token can complete the job.                                    *)
(***************************************************************************)
Complete ==
  /\ aphase \in {"inflight", "inline"}
  /\ astatus = "running"
  /\ atoken = aattempts
  /\ astatus' = "completed"
  /\ aphase' = "idle"
  /\ atoken' = 0
  /\ alastCompleteToken' = aattempts
  /\ UNCHANGED << aattempts, alastFailToken >>

(***************************************************************************)
(* Non-ctx failure is terminal (no business retry): the service marks the  *)
(* job failed and writes a system event; the worker then acknowledges it.  *)
(***************************************************************************)
Fail ==
  /\ aphase \in {"inflight", "inline"}
  /\ astatus = "running"
  /\ atoken = aattempts
  /\ astatus' = "failed"
  /\ aphase' = "idle"
  /\ atoken' = 0
  /\ alastFailToken' = aattempts
  /\ UNCHANGED << aattempts, alastCompleteToken >>

(***************************************************************************)
(* A cancelled delivery: the service releases the row to queued without    *)
(* changing attempts; the unacknowledged message is redelivered and the    *)
(* release may also re-publish the queued row (duplicates are absorbed).   *)
(***************************************************************************)
Interrupt ==
  /\ aphase \in {"inflight", "inline"}
  /\ astatus = "running"
  /\ atoken = aattempts
  /\ astatus' = "queued"
  /\ aphase' = "pending"
  /\ atoken' = 0
  /\ UNCHANGED << aattempts, alastCompleteToken, alastFailToken >>

(***************************************************************************)
(* The service failed but could not record a terminal state, so the worker *)
(* returns the error and NATS redelivers while the row stays running; the  *)
(* next Start increments attempts again.                                   *)
(***************************************************************************)
TransientFailure ==
  /\ aphase = "inflight"
  /\ astatus = "running"
  /\ atoken = aattempts
  /\ aattempts < AttemptLimit
  /\ aphase' = "pending"
  /\ atoken' = 0
  /\ UNCHANGED << astatus, aattempts,
                  alastCompleteToken, alastFailToken >>

(***************************************************************************)
(* Worker crash while a broker delivery is in flight: NATS redelivers the *)
(* message after AckWait, the row keeps its state and attempts.            *)
(***************************************************************************)
Crash ==
  /\ aphase = "inflight"
  /\ aphase' = "pending"
  /\ atoken' = 0
  /\ UNCHANGED << astatus, aattempts,
                  alastCompleteToken, alastFailToken >>

(***************************************************************************)
(* Inline jobs have no broker message: a process crash during an inline    *)
(* run leaves the row running with no redelivery (modelled as the phase    *)
(* returning to idle). Such a row can only be cancelled or superseded.     *)
(***************************************************************************)
InlineCrash ==
  /\ aphase = "inline"
  /\ aphase' = "idle"
  /\ atoken' = 0
  /\ UNCHANGED << astatus, aattempts,
                  alastCompleteToken, alastFailToken >>

(***************************************************************************)
(* MarkAnalysisJobCanceled: the operator can cancel a queued or running    *)
(* job; queued/running completion, failure or release transitions then     *)
(* require status=running and no longer match. The phase is kept until the *)
(* message/handler unwinds.                                                *)
(***************************************************************************)
Cancel ==
  /\ astatus \in {"queued", "running"}
  /\ astatus' = "canceled"
  /\ UNCHANGED << aattempts, aphase, atoken,
                  alastCompleteToken, alastFailToken >>

(***************************************************************************)
(* A cancelled message or handler unwinds: the broker message is acked and *)
(* the in-process handler lock is released without touching the ledger.    *)
(***************************************************************************)
UnwindCanceled ==
  /\ astatus = "canceled"
  /\ aphase \in {"inflight", "inline"}
  /\ aphase' = "idle"
  /\ atoken' = 0
  /\ UNCHANGED << astatus, aattempts,
                  alastCompleteToken, alastFailToken >>

(* A terminal job can sit still while another job proceeds. The stutter keeps
   TLC from reporting a false deadlock at a completed/failed/canceled state
   that has already released its delivery slot. *)
Stutter ==
  /\ astatus \in {"completed", "failed", "canceled"}
  /\ UNCHANGED vars

Next ==
  \/ RelayPublish
  \/ StartQueued
  \/ DropStaleDelivery
  \/ Complete
  \/ Fail
  \/ Interrupt
  \/ TransientFailure
  \/ Crash
  \/ InlineCrash
  \/ Cancel
  \/ UnwindCanceled
  \/ Stutter

Spec == Init /\ [][Next]_vars

(***************************************************************************)
(* Safety invariants for the current implementation.                       *)
(***************************************************************************)
StatusInVocabulary ==
  astatus \in AnalysisStatuses

ExecutingTokenMatches ==
  (aphase \in {"inflight", "inline"}) => atoken = aattempts

CompletionFromCurrentToken ==
  /\ ((astatus = "completed") => alastCompleteToken = aattempts)
  /\ ((astatus = "failed") => alastFailToken = aattempts)

TerminalIsIdle ==
  (astatus \in {"completed", "failed"}) => aphase = "idle"

CanceledHasNoCompletion ==
  (astatus = "canceled") => (alastCompleteToken = 0 /\ alastFailToken = 0)

RunningHasAttempts ==
  (astatus = "running") => aattempts >= 1

=============================================================================
