--------------------------- MODULE KeyRotation ---------------------------
(***************************************************************************)
(* The crash window of the local secret rotation, reduced to its essentials.*)
(*                                                                         *)
(* A ciphertext row was sealed by some key. For the installation to be      *)
(* readable after a crash, every row's key must be in the keyring at every  *)
(* reachable state. The audited code overwrote the only key file before the *)
(* rows were re-encrypted, so a crash in between left rows whose key the    *)
(* installation no longer had.                                             *)
(*                                                                         *)
(* Safe = FALSE  ... old behaviour: the keyring/file hold only the new key  *)
(* Safe = TRUE   ... fixed behaviour: the old key stays in the keyring      *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets, TLC

CONSTANTS Rows, Keys, Old, New, Safe

ASSUME Old \in Keys /\ New \in Keys /\ Old # New
ASSUME Cardinality(Rows) >= 1

VARIABLES ring, active, fileKey, rowKey, crashed

vars == << ring, active, fileKey, rowKey, crashed >>

Init ==
  /\ ring = {Old}
  /\ active = Old
  /\ fileKey = Old
  /\ rowKey = [r \in Rows |-> Old]
  /\ crashed = FALSE

(***************************************************************************)
(* Persist the new key. The fixed path keeps the old key; the audited path  *)
(* replaces the only copy and also overwrites the compatibility key file.   *)
(***************************************************************************)
RotateWrite ==
  /\ ~crashed
  /\ ring' = IF Safe THEN ring \cup {New} ELSE {New}
  /\ active' = New
  /\ fileKey' = IF Safe THEN fileKey ELSE New
  /\ UNCHANGED << rowKey, crashed >>

(***************************************************************************)
(* Re-encrypt every row with the active key. This may happen before or after *)
(* the key file is updated; both orders are legal.                          *)
(***************************************************************************)
Reencrypt ==
  /\ ~crashed
  /\ rowKey' = [r \in Rows |-> active]
  /\ UNCHANGED << ring, active, fileKey, crashed >>

PromoteFile ==
  /\ ~crashed
  /\ fileKey' = active
  /\ UNCHANGED << ring, active, rowKey, crashed >>

Crash ==
  /\ ~crashed
  /\ crashed' = TRUE
  /\ UNCHANGED << ring, active, fileKey, rowKey >>

Stutter ==
  /\ crashed
  /\ UNCHANGED vars

Next ==
  \/ RotateWrite
  \/ Reencrypt
  \/ PromoteFile
  \/ Crash
  \/ Stutter

Spec == Init /\ [][Next]_vars

(***************************************************************************)
(* Every stored ciphertext must name a key the installation still has, and  *)
(* the active key must itself be present.                                  *)
(***************************************************************************)
EveryRowDecryptable ==
  \A r \in Rows: rowKey[r] \in ring

ActiveKeyPresent ==
  active \in ring

FileKeyPresent ==
  fileKey \in ring

=======================================================================
