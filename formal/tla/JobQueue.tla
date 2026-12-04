--------------------------- MODULE JobQueue ---------------------------
(***************************************************************************)
(* A model of the parse/analysis job state machine in internal/store       *)
(* (parse_jobs / analysis_jobs) and the two workers that drive it           *)
(* (internal/observeworker, internal/reanalysis).                          *)
(*                                                                         *)
(* The audited code (commit 1a8e9bb2) has four independent hazards that     *)
(* this model makes explicit:                                              *)
(*                                                                         *)
(*   1. EnqueueParseJobsInLane's ON CONFLICT resets status to 'queued'      *)
(*      without a running guard, so a re-enqueue (resource backfill, the    *)
(*      historical sweep) demotes a row another worker is parsing.          *)
(*      -> AtomicEnqueue = FALSE                                          *)
(*                                                                         *)
(*   2. MarkAnalysisJobRunning is an unguarded `WHERE id = ?` while the     *)
(*      HTTP handler runs the job inline, and the worker claims from        *)
(*      'queued'. Two executors can own one job.                           *)
(*      -> SyncClaimGated = FALSE                                         *)
(*                                                                         *)
(*   3. Completion/failure/release are unguarded by the claim token, so a   *)
(*      worker that overran the stale cutoff can write a row a newer claim *)
(*      now owns (ABA).                                                    *)
(*      -> OwnershipChecked = FALSE                                       *)
(*                                                                         *)
(*   4. SaveObservation writes trace_observations' status ('parsed' /      *)
(*      'unsupported') into parse_jobs.status. A crash after it and before  *)
(*      MarkParseJobDone strands the row in a value no transition claims.   *)
(*      -> SaveObservationKeepsStatus = FALSE                             *)
(*                                                                         *)
(* Fixed configuration turns all four constants on and must satisfy every   *)
(* invariant. The audited configuration produces a counterexample for each. *)
(***************************************************************************)

EXTENDS Naturals, FiniteSets, TLC

CONSTANTS Workers, MaxAttempts, ClaimLimit,
          AtomicEnqueue,
          SyncClaimGated,
          OwnershipChecked,
          SaveObservationKeepsStatus,
          OverrunPossible

ASSUME MaxAttempts \in Nat /\ MaxAttempts >= 1
ASSUME ClaimLimit \in Nat /\ ClaimLimit >= MaxAttempts + 1
ASSUME Cardinality(Workers) >= 2

JobStatuses == {"queued", "running", "parsed", "failed"}
AuditedExtraStatuses == {"unsupported"}

VARIABLES
  status, attempts, owner, token, processing, stale,
  lastCompleteToken, lastFailToken, observationStatus

vars == << status, attempts, owner, token, processing, stale,
          lastCompleteToken, lastFailToken, observationStatus >>

Init ==
  /\ status = "queued"
  /\ attempts = 0
  /\ owner = "none"
  /\ token = [w \in Workers |-> 0]
  /\ processing = [w \in Workers |-> FALSE]
  /\ stale = FALSE
  /\ lastCompleteToken = 0
  /\ lastFailToken = 0
  /\ observationStatus = "parsed"

(***************************************************************************)
(* Enqueue (fresh trace, historical sweep, resource backfill, import).     *)
(* The conflict branch resets the whole row in the audited code.           *)
(***************************************************************************)
Enqueue ==
  /\ IF AtomicEnqueue /\ status = "running"
     THEN UNCHANGED <<status, attempts, owner, token>>
     ELSE /\ status' = "queued"
          /\ attempts' = 0
          /\ owner' = "none"
          /\ token' = [w \in Workers |-> 0]
  /\ UNCHANGED << processing, stale, lastCompleteToken, lastFailToken, observationStatus >>

(***************************************************************************)
(* Worker claim: single UPDATE ... RETURNING moves queued -> running and    *)
(* increments attempts. The claimed attempt number is the ownership token. *)
(***************************************************************************)
Claim(w) ==
  /\ status = "queued"
  /\ ~processing[w]
  /\ attempts < ClaimLimit
  /\ status' = "running"
  /\ attempts' = attempts + 1
  /\ owner' = w
  /\ token' = [token EXCEPT ![w] = attempts + 1]
  /\ processing' = [processing EXCEPT ![w] = TRUE]
  /\ UNCHANGED << stale, lastCompleteToken, lastFailToken, observationStatus >>

(***************************************************************************)
(* The inline reanalysis path: createTraceJob writes 'queued', then the     *)
(* handler calls MarkAnalysisJobRunning and executes. In the audited code   *)
(* neither step checks the row's current owner.                            *)
(***************************************************************************)
SyncMarkRunning(w) ==
  /\ (SyncClaimGated => status = "queued")
  /\ ~processing[w]
  /\ attempts < ClaimLimit
  /\ status' = "running"
  /\ attempts' = attempts + 1
  /\ owner' = w
  /\ token' = [token EXCEPT ![w] = attempts + 1]
  /\ processing' = [processing EXCEPT ![w] = TRUE]
  /\ UNCHANGED << stale, lastCompleteToken, lastFailToken, observationStatus >>

Abandon(w) ==
  /\ processing[w]
  /\ token[w] # attempts
  /\ processing' = [processing EXCEPT ![w] = FALSE]
  /\ UNCHANGED << status, attempts, owner, token, stale,
                  lastCompleteToken, lastFailToken, observationStatus >>

(***************************************************************************)
(* SaveObservation runs inside the worker while the row is 'running'.      *)
(* The audited upsert copies the observation status into parse_jobs.status.*)
(***************************************************************************)
WriteObservation(w, obsStatus) ==
  /\ processing[w]
  /\ status = "running"
  /\ obsStatus \in {"parsed", "unsupported"}
  /\ IF SaveObservationKeepsStatus
     THEN UNCHANGED <<status, observationStatus>>
     ELSE /\ status' = obsStatus
          /\ observationStatus' = obsStatus
  /\ lastCompleteToken' = IF SaveObservationKeepsStatus \/ obsStatus # "parsed"
                           THEN lastCompleteToken ELSE attempts
  /\ UNCHANGED << attempts, owner, token, processing, stale, lastFailToken >>

Complete(w) ==
  /\ processing[w]
  /\ (OwnershipChecked => token[w] = attempts)
  /\ status' = "parsed"
  /\ processing' = [processing EXCEPT ![w] = FALSE]
  /\ lastCompleteToken' = token[w]
  /\ owner' = "none"
  /\ attempts' = attempts
  /\ UNCHANGED << token, stale, lastFailToken, observationStatus >>

Fail(w) ==
  /\ processing[w]
  /\ (OwnershipChecked => token[w] = attempts)
  /\ IF attempts < MaxAttempts
     THEN status' = "queued"
     ELSE status' = "failed"
  /\ attempts' = attempts
  /\ lastFailToken' = token[w]
  /\ processing' = [processing EXCEPT ![w] = FALSE]
  /\ owner' = "none"
  /\ UNCHANGED << token, stale, lastCompleteToken, observationStatus >>

(***************************************************************************)
(* A row left 'running' past the stale cutoff goes back to the queue. The   *)
(* audited code decides this from updated_at alone, so it can fire while    *)
(* the original worker is still executing (a slow parse, a paused process). *)
(***************************************************************************)
Reclaim ==
  /\ status = "running"
  /\ stale
  /\ \A w \in Workers: ~processing[w]
  /\ status' = "queued"
  /\ stale' = FALSE
  /\ UNCHANGED << attempts, owner, token, processing,
                  lastCompleteToken, lastFailToken, observationStatus >>

(***************************************************************************)
(* A live worker that overran the 5 minute cutoff. The code cannot tell it  *)
(* apart from a dead one, so the row is handed to another worker while the  *)
(* first is still executing. The claim-token invariant is checked here.     *)
(***************************************************************************)
ReclaimOverrun ==
  /\ OverrunPossible
  /\ status = "running"
  /\ stale
  /\ \E w \in Workers: processing[w]
  /\ status' = "queued"
  /\ stale' = FALSE
  /\ UNCHANGED << attempts, owner, token, processing,
                  lastCompleteToken, lastFailToken, observationStatus >>

Crash(w) ==
  /\ processing[w]
  /\ processing' = [processing EXCEPT ![w] = FALSE]
  /\ UNCHANGED << status, attempts, owner, token, stale,
                  lastCompleteToken, lastFailToken, observationStatus >>

Tick ==
  /\ stale' = TRUE
  /\ UNCHANGED << status, attempts, owner, token, processing,
                  lastCompleteToken, lastFailToken, observationStatus >>

Next ==
  \/ Enqueue
  \/ \E w \in Workers: Claim(w)
  \/ \E w \in Workers: SyncMarkRunning(w)
  \/ \E w \in Workers: Abandon(w)
  \/ \E w \in Workers, s \in {"parsed", "unsupported"}: WriteObservation(w, s)
  \/ \E w \in Workers: Complete(w)
  \/ \E w \in Workers: Fail(w)
  \/ Reclaim
  \/ ReclaimOverrun
  \/ \E w \in Workers: Crash(w)
  \/ Tick

Spec == Init /\ [][Next]_vars

(***************************************************************************)
(* The queue promises at most one executor per job, a closed status         *)
(* vocabulary, and completions attributed to the claim that currently owns  *)
(* the row.                                                                *)
(***************************************************************************)
AtMostOneExecutor ==
  \A w1 \in Workers, w2 \in Workers:
    w1 # w2 => ~(processing[w1] /\ processing[w2])

StatusInVocabulary ==
  status \in JobStatuses

CompletionFromCurrentClaim ==
  (status = "parsed" => lastCompleteToken = attempts)
  /\ (status = "failed" => lastFailToken = attempts)

=======================================================================
