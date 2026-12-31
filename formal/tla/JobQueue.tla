--------------------------- MODULE JobQueue ---------------------------
(***************************************************************************)
(* A model of the current parse task ledger (parse_jobs) and its NATS     *)
(* delivery, as implemented by internal/store/job_store.go,               *)
(* internal/observeworker and internal/jobqueue.                          *)
(*                                                                         *)
(* The database row is authoritative; a broker message only wakes a       *)
(* handler, which reads the row, starts an attempt and settles the row.   *)
(* There is no database claim, lease, heartbeat or stale reclaim anymore. *)
(* NATS redelivers an unacknowledged message after AckWait; a handler     *)
(* that is still running is kept in flight by InProgress heartbeats.      *)
(*                                                                         *)
(* Scope: one trace and its single broker delivery slot. The deployment   *)
(* supports one serve process, where keyedMutex serializes deliveries for *)
(* the same trace; duplicate deliveries are therefore folded into the     *)
(* single slot and acked, and cross-instance concurrency is out of scope. *)
(* The model covers crash/redelivery, graceful cancellation, the parse    *)
(* attempt budget, findings degradation/repair and ownership tokens.      *)
(* NATS MaxDeliver exhaustion and loss of the queue store are documented  *)
(* liveness boundaries, not modelled transitions.                         *)
(***************************************************************************)

EXTENDS Naturals

CONSTANTS MaxAttempts

ASSUME MaxAttempts \in Nat /\ MaxAttempts >= 1

ParseStatuses == {"queued", "running", "parsed", "degraded", "failed"}

VARIABLES
  pstatus, pattempts, pdelivery, ptoken,
  plastCompleteToken, plastFailToken

vars == << pstatus, pattempts, pdelivery, ptoken,
          plastCompleteToken, plastFailToken >>

(***************************************************************************)
(* A fresh ledger row is queued with zero attempts. It either already has *)
(* a broker message (direct publish by the serving process) or waits for  *)
(* the outbox relay (a row written by the CLI or an import).              *)
(***************************************************************************)
Init ==
  /\ pstatus = "queued"
  /\ pattempts = 0
  /\ pdelivery \in {"none", "pending"}
  /\ ptoken = 0
  /\ plastCompleteToken = 0
  /\ plastFailToken = 0

(***************************************************************************)
(* Enqueue/upsert: a non-running row becomes queued with attempts reset.  *)
(* A running row is left untouched, including its attempts and timestamp; *)
(* that row's existing message or redelivery owns the work.               *)
(* The dispatch branch is either a direct publish or an offline write     *)
(* that the relay publishes later.                                         *)
(***************************************************************************)
Enqueue ==
  /\ pstatus # "running"
  /\ pstatus' = "queued"
  /\ pattempts' = 0
  /\ (pdelivery' = "none" \/ pdelivery' = "pending")
  /\ ptoken' = 0
  /\ UNCHANGED << plastCompleteToken, plastFailToken >>

(***************************************************************************)
(* Outbox relay: a queued row with no message is published as pending.    *)
(***************************************************************************)
RelayPublish ==
  /\ pstatus = "queued"
  /\ pdelivery = "none"
  /\ pdelivery' = "pending"
  /\ UNCHANGED << pstatus, pattempts, ptoken,
                  plastCompleteToken, plastFailToken >>

(***************************************************************************)
(* StartParseJob: a delivery starts (or resumes a crashed running row)    *)
(* and increments attempts. The resulting attempts value is the token     *)
(* held by this delivery.                                                 *)
(***************************************************************************)
Start ==
  /\ pdelivery = "pending"
  /\ pstatus \in {"queued", "running"}
  /\ pattempts < MaxAttempts
  /\ pstatus' = "running"
  /\ pattempts' = pattempts + 1
  /\ pdelivery' = "inflight"
  /\ ptoken' = pattempts + 1
  /\ UNCHANGED << plastCompleteToken, plastFailToken >>

(***************************************************************************)
(* HandleTrace finds that attempts already reached MaxAttempts (a prior   *)
(* delivery started, consumed the last attempt, then crashed before       *)
(* settling). It records failed and acknowledges the message.             *)
(***************************************************************************)
Exhausted ==
  /\ pdelivery = "pending"
  /\ pstatus \in {"queued", "running"}
  /\ pattempts >= MaxAttempts
  /\ pstatus' = "failed"
  /\ pdelivery' = "none"
  /\ ptoken' = 0
  /\ plastFailToken' = pattempts
  /\ UNCHANGED << pattempts, plastCompleteToken >>

(***************************************************************************)
(* SaveObservationAndDerived commits the observation, derived indexes and *)
(* parse_jobs.status = parsed atomically. The handler is still running,   *)
(* so the broker delivery stays in flight until it returns.               *)
(***************************************************************************)
WriteObservation ==
  /\ pdelivery = "inflight"
  /\ pstatus = "running"
  /\ ptoken = pattempts
  /\ pstatus' = "parsed"
  /\ plastCompleteToken' = pattempts
  /\ UNCHANGED << pattempts, pdelivery, ptoken, plastFailToken >>

(***************************************************************************)
(* The automatic findings scan failed after the observation committed:    *)
(* mark degraded and record an operator-visible event; the parse is not   *)
(* retried and the message is still acknowledged after the handler returns.*)
(***************************************************************************)
FindingsFailure ==
  /\ pdelivery = "inflight"
  /\ pstatus = "parsed"
  /\ ptoken = pattempts
  /\ pstatus' = "degraded"
  /\ UNCHANGED << pattempts, pdelivery, ptoken,
                  plastCompleteToken, plastFailToken >>

(***************************************************************************)
(* Handler returned nil for a parsed/degraded row, so the message is acked.*)
(* MarkParseJobDone is an idempotent no-op after WriteObservation already  *)
(* promoted the row.                                                       *)
(***************************************************************************)
Ack ==
  /\ pdelivery = "inflight"
  /\ pstatus \in {"parsed", "degraded"}
  /\ ptoken = pattempts
  /\ pdelivery' = "none"
  /\ ptoken' = 0
  /\ UNCHANGED << pstatus, pattempts,
                  plastCompleteToken, plastFailToken >>

(***************************************************************************)
(* RequeueOrFailParseJob: below the cap the row returns to queued and NATS *)
(* redelivers the same message after RetryAfter; at the cap the row turns  *)
(* failed (+ system event) and the message is acknowledged.                *)
(***************************************************************************)
Fail ==
  /\ pdelivery = "inflight"
  /\ pstatus = "running"
  /\ ptoken = pattempts
  /\ (IF pattempts >= MaxAttempts
      THEN (pstatus' = "failed" /\ pdelivery' = "none")
      ELSE (pstatus' = "queued" /\ pdelivery' = "pending"))
  /\ plastFailToken' = pattempts
  /\ ptoken' = 0
  /\ UNCHANGED << pattempts, plastCompleteToken >>

(***************************************************************************)
(* A context cancellation interrupts a running parse: ReleaseParseJob      *)
(* returns the row to queued, refunds this attempt, and the message is     *)
(* left unacknowledged for redelivery.                                    *)
(***************************************************************************)
Interrupt ==
  /\ pdelivery = "inflight"
  /\ pstatus = "running"
  /\ ptoken = pattempts
  /\ pstatus' = "queued"
  /\ pattempts' = pattempts - 1
  /\ pdelivery' = "pending"
  /\ ptoken' = 0
  /\ UNCHANGED << plastCompleteToken, plastFailToken >>

(***************************************************************************)
(* The handler dies while the message is in flight; NATS redelivers it     *)
(* after AckWait. The row keeps whatever state it reached (running, parsed *)
(* or degraded) and the attempts already consumed.                        *)
(***************************************************************************)
Crash ==
  /\ pdelivery = "inflight"
  /\ pdelivery' = "pending"
  /\ ptoken' = 0
  /\ UNCHANGED << pstatus, pattempts,
                  plastCompleteToken, plastFailToken >>

(***************************************************************************)
(* A redelivered message for a row that is already terminal (for example  *)
(* after a crash between the observation commit and the ack, or a stale   *)
(* duplicate) is acknowledged without changing the ledger.                 *)
(***************************************************************************)
DropTerminalDelivery ==
  /\ pdelivery = "pending"
  /\ pstatus \in {"parsed", "degraded", "failed"}
  /\ pdelivery' = "none"
  /\ UNCHANGED << pstatus, pattempts, ptoken,
                  plastCompleteToken, plastFailToken >>

(***************************************************************************)
(* A later successful SaveFindings (for example a manual reanalysis)      *)
(* repairs degraded to parsed; it does not touch attempts or updated_at.   *)
(***************************************************************************)
RepairFindings ==
  /\ pstatus = "degraded"
  /\ pstatus' = "parsed"
  /\ UNCHANGED << pattempts, pdelivery, ptoken,
                  plastCompleteToken, plastFailToken >>

Next ==
  \/ Enqueue
  \/ RelayPublish
  \/ Start
  \/ Exhausted
  \/ WriteObservation
  \/ FindingsFailure
  \/ Ack
  \/ Fail
  \/ Interrupt
  \/ Crash
  \/ DropTerminalDelivery
  \/ RepairFindings

Spec == Init /\ [][Next]_vars

(***************************************************************************)
(* Safety invariants for the current implementation.                       *)
(***************************************************************************)
StatusInVocabulary ==
  pstatus \in ParseStatuses

AttemptsWithinCap ==
  pattempts <= MaxAttempts

RunningWithinCap ==
  (pstatus = "running") => (pattempts >= 1 /\ pattempts <= MaxAttempts)

FailedOnlyAtCap ==
  (pstatus = "failed") => pattempts >= MaxAttempts

QueuedBelowCap ==
  (pstatus = "queued") => pattempts < MaxAttempts

InflightOwnsAttempt ==
  (pdelivery = "inflight") => ptoken = pattempts

CompletionFromCurrentAttempt ==
  /\ ((pstatus \in {"parsed", "degraded"}) => plastCompleteToken = pattempts)
  /\ ((pstatus = "failed") => plastFailToken = pattempts)

TerminalHasAttempts ==
  (pstatus \in {"parsed", "degraded", "failed"}) => pattempts >= 1

=============================================================================
