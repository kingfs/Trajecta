--------------------------- MODULE OutputIndices ---------------------------
(***************************************************************************)
(* The three Responses stream item kinds: reasoning, message text and tool  *)
(* calls. Clients key added/delta/done events by output_index, so the index *)
(* an item announces must never change.                                     *)
(*                                                                         *)
(* The audited code started all three at the same base index and shifted    *)
(* text/tool indices when reasoning first appeared. A provider that sent    *)
(* content before reasoning left the message announced at 0 while its later *)
(* deltas moved to 1. The fixed code claims an index once, on first use.    *)
(*                                                                         *)
(* Lazy = FALSE ... audited shifting behaviour                              *)
(* Lazy = TRUE  ... one index per item, claimed on first start              *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets, TLC

CONSTANTS Items, Reasoning, Lazy

ASSUME Cardinality(Items) >= 2
ASSUME Reasoning \in Items

VARIABLES started, index, assigned, next

vars == << started, index, assigned, next >>

Init ==
  /\ started = [i \in Items |-> FALSE]
  /\ index = [i \in Items |-> 0]
  /\ assigned = [i \in Items |-> 0]
  /\ next = 0

Start(i) ==
  /\ ~started[i]
  /\ started' = [started EXCEPT ![i] = TRUE]
  /\ IF Lazy
     THEN /\ assigned' = [assigned EXCEPT ![i] = next]
          /\ index' = [index EXCEPT ![i] = next]
          /\ next' = next + 1
     ELSE /\ assigned' = [assigned EXCEPT ![i] = 0]
          /\ index' = IF i = Reasoning
                      THEN [j \in Items |->
                              IF j = Reasoning THEN 0
                              ELSE index[j] + 1]
                      ELSE [index EXCEPT ![i] = 0]
          /\ next' = next

AllStarted ==
  /\ \A i \in Items: started[i]
  /\ UNCHANGED vars

Next == \/ \E i \in Items: Start(i)
        \/ AllStarted

Spec == Init /\ [][Next]_vars

(***************************************************************************)
(* Once an item starts, its current index is the index it announced.       *)
(***************************************************************************)
IndexStable ==
  \A i \in Items: started[i] => assigned[i] = index[i]

(***************************************************************************)
(* Two started items cannot share an index.                                 *)
(***************************************************************************)
IndicesUnique ==
  \A i, j \in Items:
    i # j /\ started[i] /\ started[j] => index[i] # index[j]

=======================================================================
