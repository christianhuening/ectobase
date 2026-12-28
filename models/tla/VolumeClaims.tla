\* Copyright ectobase contributors
\* SPDX-License-Identifier: Apache-2.0

---------------------------- MODULE VolumeClaims ----------------------------
(***************************************************************************)
(* One Volume and two different Machine keys. One worker at a time for a   *)
(* key, but writes can land long after their pass has ended. The user can  *)
(* change either spec between any two steps.                              *)
(*                                                                         *)
(* One epoch stands for one range. One entry and grant per Machine stand   *)
(* for its assignments together. Ending the last grant includes release   *)
(* by the backend. SubjectRecord models removal of an entry against late  *)
(* grants and revocation. LiveDisk models staging and the guest. Here we   *)
(* separate taking the Volume from putting it on the assignment's record. *)
(***************************************************************************)
EXTENDS Integers, FiniteSets

CONSTANTS R, Mutation
ASSUME /\ R \in Nat /\ R >= 2
       /\ Mutation \in {"none", "ignoreConflict", "foreignRelease", "lateRelease",
                        "ignoresRecord", "noMark", "before"}

Keys == {"web", "db"}
VARIABLES
    want,           \* Machines whose spec names the Volume
    holder, first, last,  \* holder and counter, first range of the present tenure
    seen,           \* names under which a cache could list the Volume
    reads,          \* per worker, the Volume version read to take a range, 0 if idle
    pending,        \* per assignment, ranges whose record write could still land
    clears,         \* clears that could still land, each with a Volume version
    record, grant,  \* range on record (0 for none), Machines granted access
    served, raced   \* witnesses for the reachability check
vars == <<want, holder, first, last, seen, reads, pending, clears, record, grant, served, raced>>

\* Each take increments last and each clear removes a nonempty holder.
\* Other changes to resourceVersion would only refuse more writes.
Version == 2 * last + (IF holder = "" THEN 1 ELSE 0)
Zero == [m \in Keys |-> 0]

Init ==
    /\ want = {} /\ holder = "" /\ first = 0 /\ last = 0 /\ seen = {}
    /\ reads = Zero /\ pending = [m \in Keys |-> {}] /\ clears = {}
    /\ record = Zero /\ grant = {} /\ served = {} /\ raced = FALSE

Change(m) ==
    /\ want' = IF m \in want THEN want \ {m} ELSE want \cup {m}
    /\ UNCHANGED <<holder, first, last, seen, reads, pending, clears, record, grant, served, raced>>

Read(m) ==
    /\ reads[m] = 0 /\ m \in want /\ record[m] = 0
    /\ last < R /\ holder \in {"", m}
    /\ reads' = [reads EXCEPT ![m] = Version]
    /\ raced' = (raced \/ (last = 0 /\ \A k \in Keys : reads'[k] = Version))
    /\ UNCHANGED <<want, holder, first, last, seen, pending, clears, record, grant, served>>

\* A single apply sets both the holder and the higher counter. A pass
\* that loses the race can only stop and retry from a new read.
Take(m) ==
    /\ reads[m] = Version
    /\ reads' = [reads EXCEPT ![m] = 0]
    /\ first' = IF holder = m THEN first ELSE last + 1
    /\ last' = last + 1 /\ holder' = m /\ seen' = seen \cup {m}
    /\ pending' = [pending EXCEPT ![m] = @ \cup {last'}]
    /\ UNCHANGED <<want, clears, record, grant, served, raced>>

Stop(m) ==
    /\ reads[m] # 0
    /\ reads' = [reads EXCEPT ![m] = 0]
    /\ pending' = IF Mutation = "ignoreConflict" /\ reads[m] # Version
                  THEN [pending EXCEPT ![m] = @ \cup {(reads[m] \div 2) + 1}]
                  ELSE pending
    /\ UNCHANGED <<want, holder, first, last, seen, clears, record, grant, served, raced>>

\* A record write already sent can land after a timeout. It is guarded
\* by the assignment version, so at most one outstanding write wins.
\* A lost request need never land. A late claim that changes the Volume
\* but misses its assignment is covered by taking a range without booking it.
Book(m, n) ==
    /\ n \in pending[m]
    /\ record' = [record EXCEPT ![m] = n]
    /\ pending' = [pending EXCEPT ![m] = {}]
    /\ UNCHANGED <<want, holder, first, last, seen, reads, clears, grant, served, raced>>

Give(m) ==
    /\ record[m] # 0 /\ holder = m /\ m \in want /\ m \notin grant
    /\ grant' = grant \cup {m} /\ served' = served \cup {m}
    /\ UNCHANGED <<want, holder, first, last, seen, reads, pending, clears, record, raced>>

End(m) ==
    /\ m \notin want /\ m \in grant
    /\ grant' = grant \ {m}
    /\ UNCHANGED <<want, holder, first, last, seen, reads, pending, clears, record, served, raced>>

Forget(m) ==
    /\ m \notin want /\ m \notin grant /\ record[m] # 0
    /\ record' = [record EXCEPT ![m] = 0]
    /\ pending' = [pending EXCEPT ![m] = {}]
    /\ UNCHANGED <<want, holder, first, last, seen, reads, clears, grant, served, raced>>

\* The index may still show any former holder. A worker reads the Volume
\* live and checks its holder's assignments, then its attachments.
\* Checking the empty record and marking it are one step here: if Book
\* got there first, the assignment version changed and the mark loses.
\* If the mark wins, all the old record writes lose. A later Take must
\* change the Volume version, so this clear cannot then land.
SendClear(m) ==
    /\ reads[m] = 0 /\ m \in seen /\ holder # ""
    /\ (holder = m \/ Mutation \in {"foreignRelease", "before"})
    /\ holder \notin want /\ grant = {}
    /\ (record[holder] = 0 \/ Mutation = "ignoresRecord")
    /\ pending' = IF Mutation \in {"noMark", "before"} THEN pending
                  ELSE [pending EXCEPT ![holder] = {}]
    /\ clears' = clears \cup {[by |-> m, owner |-> holder, version |-> Version]}
    /\ UNCHANGED <<want, holder, first, last, seen, reads, record, grant, served, raced>>

\* Even a request of a deposed controller may still land.
Clear(c) ==
    /\ c \in clears
    /\ holder' = IF c.version = Version \/ Mutation = "lateRelease" THEN "" ELSE holder
    /\ clears' = clears \ {c}
    /\ UNCHANGED <<want, first, last, seen, reads, pending, record, grant, served, raced>>

Next(workers) ==
    \/ \E m \in Keys : Change(m) \/ Read(m) \/ Take(m) \/ Stop(m)
                     \/ Give(m) \/ End(m) \/ Forget(m) \/ (\E n \in pending[m] : Book(m, n))
    \/ \E m \in workers : SendClear(m)
    \/ \E c \in clears : Clear(c)

Spec == Init /\ [][Next(Keys)]_vars

\* db gave the disk up. web took it and no longer names it. Its record
\* write is outstanding. Each scenario singles out who sends the clear.
Between ==
    /\ want = {"db"} /\ holder = "web" /\ first = 2 /\ last = 2 /\ seen = Keys
    /\ reads = Zero /\ pending = [m \in Keys |-> IF m = "web" THEN {2} ELSE {}]
    /\ clears = {} /\ record = Zero /\ grant = {} /\ served = {} /\ raced = FALSE
ForeignRelease == Between /\ [][Next({"db"})]_vars
LateRecord == Between /\ [][Next({"web"})]_vars

OneMachine == Cardinality(grant) <= 1
RecordedHasHolder == \A m \in Keys : record[m] # 0 => holder = m /\ record[m] \in first..last
OnlyHolderClears == \A c \in clears : c.by = c.owner
NeverHandedOver == ~(raced /\ served = Keys /\ grant # {})
=============================================================================
