--------------------------- MODULE RouterHealth ---------------------------
(***************************************************************************)
(* A model of internal/router's implicit circuit-breaker state machine.     *)
(*                                                                         *)
(* Two health scopes run at once: the target (channel) scope and the        *)
(* per-model scope. A request passes through a gate (Selectable) and then   *)
(* reserves capacity (inflight). In the code at commit 1a8e9bb2 those are   *)
(* two separate critical sections (Target.canSelect, then Target.onStart),  *)
(* so concurrent callers can both observe a free probation slot.            *)
(*                                                                         *)
(* The two constants below select which implementation is being checked:    *)
(*                                                                         *)
(*   AtomicAdmission = FALSE  ... behaviour of the code being audited       *)
(*   AtomicAdmission = TRUE   ... fixed behaviour: gate + reservation in    *)
(*                                one step                                  *)
(*                                                                         *)
(*   ProbationFailureOpens = FALSE ... audited behaviour: a failed channel  *)
(*                                probation probe falls through to the      *)
(*                                default branch and reports the channel    *)
(*                                healthy again (per-model health already    *)
(*                                opens the circuit on the same event)      *)
(*   ProbationFailureOpens = TRUE  ... fixed behaviour: a failed probe      *)
(*                                re-opens the circuit window               *)
(*                                                                         *)
(* Invariants:                                                             *)
(*   ChannelProbationAdmission  at most one request is ever admitted while *)
(*                              the channel is in probation                *)
(*   ModelProbationAdmission    same, per (target, model)                  *)
(*   ProbationFailureNotHealthy a failed probation probe never yields the  *)
(*                              healthy state                              *)
(*   ModelProbationFailureNotHealthy  the per-model analogue                *)
(***************************************************************************)

EXTENDS Naturals, FiniteSets, TLC

CONSTANTS Targets, Models, MaxReq, Threshold,
          AtomicAdmission,
          ProbationFailureOpens

ASSUME Threshold \in Nat /\ Threshold >= 1
ASSUME Cardinality(Targets) >= 1
ASSUME Cardinality(Models) >= 1

HealthStates == {"healthy", "degraded", "open", "probation"}
ActiveStatuses == {"admitted", "running"}

VARIABLES
  hstate, windowUp, consecutive,
  mhstate, mwindowUp, mconsecutive,
  inflight, minflight,
  rStatus, rTarget, rModel, probationProbe, modelProbationProbe,
  lastProbeFailure, lastModelProbeFailure

vars == << hstate, windowUp, consecutive,
          mhstate, mwindowUp, mconsecutive,
          inflight, minflight,
          rStatus, rTarget, rModel, probationProbe, modelProbationProbe,
          lastProbeFailure, lastModelProbeFailure >>

ReqIds == 1..MaxReq

Init ==
  /\ hstate = [t \in Targets |-> "healthy"]
  /\ windowUp = [t \in Targets |-> FALSE]
  /\ consecutive = [t \in Targets |-> 0]
  /\ mhstate = [t \in Targets, m \in Models |-> "healthy"]
  /\ mwindowUp = [t \in Targets, m \in Models |-> FALSE]
  /\ mconsecutive = [t \in Targets, m \in Models |-> 0]
  /\ inflight = [t \in Targets |-> 0]
  /\ minflight = [t \in Targets, m \in Models |-> 0]
  /\ rStatus = [r \in ReqIds |-> "idle"]
  /\ rTarget = [r \in ReqIds |-> CHOOSE t \in Targets : TRUE]
  /\ rModel = [r \in ReqIds |-> CHOOSE m \in Models : TRUE]
  /\ probationProbe = [r \in ReqIds |-> FALSE]
  /\ modelProbationProbe = [r \in ReqIds |-> FALSE]
  /\ lastProbeFailure = [t \in Targets |-> FALSE]
  /\ lastModelProbeFailure = [t \in Targets, m \in Models |-> FALSE]

(***************************************************************************)
(* Target.canSelect: an elapsed open window is promoted lazily, then the   *)
(* gate checks the channel scope and the model scope.                      *)
(***************************************************************************)
Selectable(t, m) ==
  LET promotedChannel == IF hstate[t] = "open" THEN "probation" ELSE hstate[t]
      promotedModel == IF mhstate[t, m] = "open" THEN "probation" ELSE mhstate[t, m]
  IN
    /\ (hstate[t] # "open") \/ windowUp[t]
    /\ (promotedChannel # "probation") \/ (inflight[t] < 1)
    /\ (mhstate[t, m] # "open") \/ mwindowUp[t, m]
    /\ (promotedModel # "probation") \/ (minflight[t, m] < 1)

(***************************************************************************)
(* Selection. In the audited code, Selectable and the inflight increment    *)
(* are separated by the ranking/sticky step; the model exposes that gap as  *)
(* the "admitted" status. With AtomicAdmission there is no gap.             *)
(***************************************************************************)
Select(r, t, m) ==
  /\ rStatus[r] = "idle"
  /\ Selectable(t, m)
  /\ rTarget' = [rTarget EXCEPT ![r] = t]
  /\ rModel' = [rModel EXCEPT ![r] = m]
  /\ probationProbe' = [probationProbe EXCEPT ![r] = (hstate[t] \in {"open", "probation"})]
  /\ modelProbationProbe' = [modelProbationProbe EXCEPT ![r] = (mhstate[t, m] \in {"open", "probation"})]
  /\ hstate' = IF hstate[t] = "open" THEN [hstate EXCEPT ![t] = "probation"] ELSE hstate
  /\ windowUp' = IF hstate[t] = "open" THEN [windowUp EXCEPT ![t] = FALSE] ELSE windowUp
  /\ mhstate' = IF mhstate[t, m] = "open" THEN [mhstate EXCEPT ![t, m] = "probation"] ELSE mhstate
  /\ mwindowUp' = IF mhstate[t, m] = "open" THEN [mwindowUp EXCEPT ![t, m] = FALSE] ELSE mwindowUp
  /\ IF AtomicAdmission
     THEN /\ rStatus' = [rStatus EXCEPT ![r] = "running"]
          /\ inflight' = [inflight EXCEPT ![t] = @ + 1]
          /\ minflight' = [minflight EXCEPT ![t, m] = @ + 1]
     ELSE /\ rStatus' = [rStatus EXCEPT ![r] = "admitted"]
          /\ UNCHANGED <<inflight, minflight>>
  /\ UNCHANGED <<consecutive, mconsecutive>>
  /\ lastProbeFailure' = [u \in Targets |-> FALSE]
  /\ lastModelProbeFailure' = [u \in Targets, mm \in Models |-> FALSE]

Start(r) ==
  /\ rStatus[r] = "admitted"
  /\ rStatus' = [rStatus EXCEPT ![r] = "running"]
  /\ inflight' = [inflight EXCEPT ![rTarget[r]] = @ + 1]
  /\ minflight' = [minflight EXCEPT ![rTarget[r], rModel[r]] = @ + 1]
  /\ UNCHANGED << hstate, windowUp, consecutive,
                  mhstate, mwindowUp, mconsecutive,
                  rTarget, rModel, probationProbe, modelProbationProbe,
                  lastProbeFailure, lastModelProbeFailure >>

(***************************************************************************)
(* Target.onFinish: release, then the health switch. The switch in the      *)
(* audited code has no probation-failure case at channel scope.            *)
(***************************************************************************)
TargetStateAfter(h, cons, ok) ==
  IF ok THEN "healthy"
  ELSE IF h = "probation" /\ ProbationFailureOpens THEN "open"
  ELSE IF cons + 1 >= Threshold THEN "open"
  ELSE IF h = "open" THEN "open"
  ELSE IF h = "probation" THEN "healthy"
  ELSE "degraded"

ModelStateAfter(h, cons, ok) ==
  IF ok THEN "healthy"
  ELSE IF h = "probation" THEN "open"
  ELSE IF cons + 1 >= Threshold THEN "open"
  ELSE IF h = "open" THEN "open"
  ELSE "degraded"

Complete(r, ok) ==
  LET t == rTarget[r]
      m == rModel[r]
      nh == TargetStateAfter(hstate[t], consecutive[t], ok)
      nmh == ModelStateAfter(mhstate[t, m], mconsecutive[t, m], ok)
  IN
  /\ rStatus[r] = "running"
  /\ inflight' = [inflight EXCEPT ![t] = @ - 1]
  /\ minflight' = [minflight EXCEPT ![t, m] = @ - 1]
  /\ hstate' = [hstate EXCEPT ![t] = nh]
  /\ consecutive' = [consecutive EXCEPT ![t] =
        IF ok THEN 0 ELSE IF nh = "open" THEN 0 ELSE @ + 1]
  /\ windowUp' = [windowUp EXCEPT ![t] = IF nh = "open" THEN FALSE ELSE windowUp[t]]
  /\ mhstate' = [mhstate EXCEPT ![t, m] = nmh]
  /\ mconsecutive' = [mconsecutive EXCEPT ![t, m] =
        IF ok THEN 0 ELSE IF nmh = "open" THEN 0 ELSE @ + 1]
  /\ mwindowUp' = [mwindowUp EXCEPT ![t, m] =
        IF nmh = "open" THEN FALSE ELSE mwindowUp[t, m]]
  /\ lastProbeFailure' = [u \in Targets |-> u = t /\ ~ok /\ hstate[t] = "probation"]
  /\ lastModelProbeFailure' = [u \in Targets, mm \in Models |->
        u = t /\ mm = m /\ ~ok /\ mhstate[t, m] = "probation"]
  /\ rStatus' = [rStatus EXCEPT ![r] = "idle"]
  /\ probationProbe' = [probationProbe EXCEPT ![r] = FALSE]
  /\ modelProbationProbe' = [modelProbationProbe EXCEPT ![r] = FALSE]
  /\ UNCHANGED <<rTarget, rModel>>

(***************************************************************************)
(* Time: an open window can elapse. No action rewinds a window, which       *)
(* mirrors the monotonic `now.After(openUntil)` test.                      *)
(***************************************************************************)
Tick(t) ==
  /\ hstate[t] = "open"
  /\ windowUp[t] = FALSE
  /\ windowUp' = [windowUp EXCEPT ![t] = TRUE]
  /\ UNCHANGED << hstate, consecutive, mhstate, mwindowUp, mconsecutive,
                  inflight, minflight, rStatus, rTarget, rModel,
                  probationProbe, modelProbationProbe,
                  lastProbeFailure, lastModelProbeFailure >>

TickModel(t, m) ==
  /\ mhstate[t, m] = "open"
  /\ mwindowUp[t, m] = FALSE
  /\ mwindowUp' = [mwindowUp EXCEPT ![t, m] = TRUE]
  /\ UNCHANGED << hstate, windowUp, consecutive, mhstate, mconsecutive,
                  inflight, minflight, rStatus, rTarget, rModel,
                  probationProbe, modelProbationProbe,
                  lastProbeFailure, lastModelProbeFailure >>

(***************************************************************************)
(* Probe / discovery refresh success promotes a troubled scope to probation *)
(* immediately, even when the open window has not elapsed.                  *)
(***************************************************************************)
RefreshSuccess(t) ==
  /\ hstate' = [hstate EXCEPT ![t] =
        IF hstate[t] \in {"open", "degraded", "probation"} THEN "probation" ELSE hstate[t]]
  /\ windowUp' = [windowUp EXCEPT ![t] = FALSE]
  /\ consecutive' = [consecutive EXCEPT ![t] = 0]
  /\ mhstate' = [u \in Targets, m \in Models |->
        IF u = t /\ mhstate[u, m] \in {"open", "degraded", "probation"}
        THEN "probation" ELSE mhstate[u, m]]
  /\ mwindowUp' = [u \in Targets, m \in Models |->
        IF u = t THEN FALSE ELSE mwindowUp[u, m]]
  /\ mconsecutive' = [u \in Targets, m \in Models |->
        IF u = t /\ mconsecutive[u, m] > 0 THEN 0 ELSE mconsecutive[u, m]]
  /\ UNCHANGED << inflight, minflight, rStatus, rTarget, rModel,
                  probationProbe, modelProbationProbe,
                  lastProbeFailure, lastModelProbeFailure >>

RefreshFailure(t) ==
  LET nc == consecutive[t] + 1
      opens == nc >= Threshold
  IN
  /\ consecutive' = [consecutive EXCEPT ![t] = IF opens THEN 0 ELSE nc]
  /\ hstate' = IF opens
               THEN [hstate EXCEPT ![t] = "open"]
               ELSE IF hstate[t] # "open"
                    THEN [hstate EXCEPT ![t] = "degraded"]
                    ELSE hstate
  /\ windowUp' = IF opens THEN [windowUp EXCEPT ![t] = FALSE] ELSE windowUp
  /\ UNCHANGED << mhstate, mwindowUp, mconsecutive, inflight, minflight,
                  rStatus, rTarget, rModel, probationProbe, modelProbationProbe,
                  lastProbeFailure, lastModelProbeFailure >>

Next ==
  \/ \E r \in ReqIds, t \in Targets, m \in Models: Select(r, t, m)
  \/ \E r \in ReqIds: Start(r)
  \/ \E r \in ReqIds, ok \in BOOLEAN: Complete(r, ok)
  \/ \E t \in Targets: Tick(t)
  \/ \E t \in Targets, m \in Models: TickModel(t, m)
  \/ \E t \in Targets: RefreshSuccess(t)
  \/ \E t \in Targets: RefreshFailure(t)

Spec == Init /\ [][Next]_vars

(***************************************************************************)
(* A request counts against the admission budget for the whole time it is  *)
(* active. `admitted` is included on purpose: the audited code has already *)
(* passed the gate in that state and will run.                             *)
(***************************************************************************)
ChannelProbationAdmission ==
  \A t \in Targets:
    Cardinality({r \in ReqIds :
      rStatus[r] \in ActiveStatuses /\ probationProbe[r] /\ rTarget[r] = t}) <= 1

ModelProbationAdmission ==
  \A t \in Targets, m \in Models:
    Cardinality({r \in ReqIds :
      rStatus[r] \in ActiveStatuses /\ modelProbationProbe[r]
      /\ rTarget[r] = t /\ rModel[r] = m}) <= 1

ProbationFailureNotHealthy ==
  \A t \in Targets: lastProbeFailure[t] => hstate[t] # "healthy"

ModelProbationFailureNotHealthy ==
  \A t \in Targets, m \in Models: lastModelProbeFailure[t, m] => mhstate[t, m] # "healthy"

=======================================================================
