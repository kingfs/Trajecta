--------------------------- MODULE PluginConfig ---------------------------
(***************************************************************************)
(* Two admin PATCHes for different plugins, both enabling their plugin.     *)
(*                                                                         *)
(* The audited handler read the whole app_settings document, mutated its    *)
(* plugin's entry, and wrote the whole document back. Two overlapping       *)
(* requests therefore start from the same snapshot and the second write     *)
(* erases the first. The fixed handler does the read-modify-write inside    *)
(* the configuration transaction, which is one atomic step.                *)
(*                                                                         *)
(* Atomic = FALSE ... read and write are separate actions (audited)         *)
(* Atomic = TRUE  ... one read-modify-write action (fixed)                  *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets, TLC

CONSTANTS A, B, Atomic

ASSUME A # B

VARIABLES cfg, snapA, snapB, readA, readB, doneA, doneB

vars == << cfg, snapA, snapB, readA, readB, doneA, doneB >>

Init ==
  /\ cfg = {}
  /\ snapA = {}
  /\ snapB = {}
  /\ readA = FALSE
  /\ readB = FALSE
  /\ doneA = FALSE
  /\ doneB = FALSE

ReadA ==
  /\ ~Atomic
  /\ ~readA
  /\ ~doneA
  /\ snapA' = cfg
  /\ readA' = TRUE
  /\ UNCHANGED << cfg, snapB, readB, doneA, doneB >>

ReadB ==
  /\ ~Atomic
  /\ ~readB
  /\ ~doneB
  /\ snapB' = cfg
  /\ readB' = TRUE
  /\ UNCHANGED << cfg, snapA, readA, doneA, doneB >>

WriteA ==
  /\ (IF Atomic THEN ~doneA ELSE readA /\ ~doneA)
  /\ cfg' = IF Atomic THEN cfg \cup {A} ELSE snapA \cup {A}
  /\ doneA' = TRUE
  /\ UNCHANGED << snapA, snapB, readA, readB, doneB >>

WriteB ==
  /\ (IF Atomic THEN ~doneB ELSE readB /\ ~doneB)
  /\ cfg' = IF Atomic THEN cfg \cup {B} ELSE snapB \cup {B}
  /\ doneB' = TRUE
  /\ UNCHANGED << snapA, snapB, readA, readB, doneA >>

Done ==
  /\ doneA
  /\ doneB
  /\ UNCHANGED vars

Next == ReadA \/ ReadB \/ WriteA \/ WriteB \/ Done

Spec == Init /\ [][Next]_vars

(***************************************************************************)
(* If both requests completed successfully, both plugins must be enabled.   *)
(***************************************************************************)
BothApplied ==
  (doneA /\ doneB) => (A \in cfg /\ B \in cfg)

NoSpuriousEnable ==
  \A p \in cfg: p = A \/ p = B

=======================================================================
