--------------------------- MODULE LocalRetry ---------------------------
(***************************************************************************)
(* The local /v1/responses adapter: one request, several Chat Completions   *)
(* candidates, retryable failures, and the rule that a retry is only legal  *)
(* before any event reached the client.                                     *)
(*                                                                         *)
(* RetryEnabled = FALSE ... the audited adapter: one selection, one call    *)
(* RetryEnabled = TRUE  ... the fixed adapter: exclusion + backoff + budget *)
(*                                                                         *)
(* Safety is modelled by the guards (no retry after Emit). The property    *)
(* that actually failed before is availability: a retryable first candidate *)
(* must not end the request while an untried candidate can succeed.        *)
(***************************************************************************)
EXTENDS Naturals, TLC

CONSTANTS Candidates, SuccessTarget, RetryEnabled, MaxSteps

ASSUME SuccessTarget \in Candidates
ASSUME MaxSteps \in Nat /\ MaxSteps >= 1

VARIABLES status, current, tried, streamed, steps

vars == << status, current, tried, streamed, steps >>

Init ==
  /\ status = "selecting"
  /\ current = SuccessTarget
  /\ tried = {}
  /\ streamed = FALSE
  /\ steps = MaxSteps

Select ==
  /\ status = "selecting"
  /\ \E candidate \in Candidates \ tried:
       /\ current' = candidate
       /\ status' = "pending"
  /\ UNCHANGED << tried, streamed, steps >>

(***************************************************************************)
(* An upstream may emit a delta before it fails. Once that happened the     *)
(* client already saw part of the answer and the request must not retry.    *)
(***************************************************************************)
Emit ==
  /\ status = "pending"
  /\ current # SuccessTarget
  /\ ~streamed
  /\ streamed' = TRUE
  /\ UNCHANGED << status, current, tried, steps >>

Attempt ==
  /\ status = "pending"
  /\ status' = IF current = SuccessTarget THEN "ok" ELSE "retrying"
  /\ UNCHANGED << current, tried, streamed, steps >>

Retry ==
  /\ status = "retrying"
  /\ RetryEnabled
  /\ ~streamed
  /\ steps > 0
  /\ tried' = IF tried \cup {current} = Candidates THEN {} ELSE tried \cup {current}
  /\ steps' = steps - 1
  /\ status' = "selecting"
  /\ UNCHANGED << current, streamed >>

Fail ==
  /\ status = "retrying"
  /\ (~RetryEnabled \/ streamed \/ steps = 0)
  /\ status' = "failed"
  /\ UNCHANGED << current, tried, streamed, steps >>

Stutter ==
  /\ status \in {"ok", "failed"}
  /\ UNCHANGED vars

Next == Select \/ Emit \/ Attempt \/ Retry \/ Fail \/ Stutter

Spec == Init /\ [][Next]_vars /\ WF_vars(Next)

(***************************************************************************)
(* A retryable first candidate must not be the end of the request.         *)
(***************************************************************************)
EventuallySuccess ==
  ([] (streamed = FALSE)) => <> (status = "ok")

NoDoubleTerminal ==
  status \in {"selecting", "pending", "retrying", "ok", "failed"}

TriedBounded ==
  tried \subseteq Candidates

=======================================================================
