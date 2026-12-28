------------------------------ MODULE LiveDisk ------------------------------
(***************************************************************************)
(* A disk that comes to a guest while it runs, leaves it, is used by       *)
(* another Machine, and comes back to the same run, again and again        *)
(* (docs/specs 2026-12-28-live-disk-design). One Machine, and one name     *)
(* under which it has a volume. With Volumes = 2 another volume can get    *)
(* that name while the host still has the one before.                       *)
(*                                                                         *)
(* Each time the Machine gets a volume, central gives a new attachment,    *)
(* 1..R. The host stages it, plugs it (AttachVolume), unplugs it           *)
(* (DetachVolume), and lets go of it (Unstage). A copy of every            *)
(* AttachVolume ever sent may arrive at any time and again, also one that  *)
(* was given up. A call that arrives opens the path that it names: after   *)
(* the Unstage that may be the disk of anybody.                            *)
(*                                                                         *)
(* A live move may be asked for at any step, a host may be lost at any     *)
(* step, and the Machine deleted at any step. How an attachment ends at    *)
(* its backend is AttachmentRelease.tla, the course of a move CellLive.tla *)
(* and Handover.tla.                                                       *)
(***************************************************************************)
EXTENDS Integers, FiniteSets

CONSTANTS
    R,          \* the attachments 1..R, one for each time that the Machine gets a volume
    Volumes,    \* the volumes 1..Volumes that get the name
    Moves,      \* how often a live move is asked for
    Faults, FaultKinds,
    Mutation

FaultSet == {"lose",     \* a call never arrives
             "other",    \* another disk is unplugged: that call has a number, too
             "cancel",   \* a move is taken back
             "hostLost", "delete"}
MutationSet == {"none", "ignoresOrder", "detachByRecord", "unstageWhileOpen", "sameAttachment", "noRepeat",
                "migrateUncompared", "migrateWhileOpen", "plugWhileMigrating", "waitsForPlug",
                "nextBeforeReleased", "fenceWhatIsPlugged", "fenceWhatIsNamed", "detachByName", "plugWhileTaken"}
ASSUME R \in 1..4 /\ Volumes \in 1..2 /\ FaultKinds \subseteq FaultSet /\ Mutation \in MutationSet
Mut(x) == Mutation = x
Atts == 1..R
Vols == 1..Volumes

VARIABLES
    want,    \* the attachment it names, 0: none
    last,    \* the last attachment that central gave
    of,      \* per attachment: its volume, 0: not given
    gr,      \* per attachment: "none" | "ready" | "over" (the host let go of it) | "fenced"
    away,    \* another Machine has volume 1
    \* the host
    staged, ref,   \* the attachments that are staged; those that are never staged again
    out,           \* those whose DetachVolume was answered OK
    open,          \* the attachment whose AttachVolume has no known outcome, 0: none
    net,           \* the calls ever sent: <<attachment, late>>; late: a DetachVolume with a higher number came first
    \* its machine runtime
    disk,    \* what the guest has
    rec,     \* what the runtime's record says: written after the plug
    ej,      \* the guest was asked to let go
    \* the Machine
    mig, tgt, asks,  \* "no" | "asked" | "checked" | "run"; the disk that the target has
    life,    \* "runs" | "deleted" | "gone" | "over": the run ended by a Fence
    barred,  \* the runtime answered the DeleteMachine
    lost,
    kept,    \* no guest arrived without a disk that it had, or with one that it lacked
    moved,   \* the disk that a guest last arrived with, 0: none
    budget
vars == <<want, last, of, gr, away, staged, ref, out, open, net, disk, rec, ej, mig, tgt, asks, life, barred, lost, kept, moved, budget>>
cent == <<want, last, of, gr, away>>
host == <<staged, ref, out, open, net>>
rt == <<disk, rec, ej>>
move == <<mig, tgt, asks, kept, moved>>
end == <<life, barred, lost>>

Init ==
    /\ want = 0 /\ last = 0 /\ of = [a \in Atts |-> 0] /\ gr = [a \in Atts |-> "none"] /\ away = FALSE
    /\ staged = {} /\ ref = {} /\ out = {} /\ open = 0 /\ net = {}
    /\ disk = 0 /\ rec = 0 /\ ej = FALSE
    /\ mig = "no" /\ tgt = 0 /\ asks = 0 /\ life = "runs" /\ barred = FALSE /\ lost = FALSE
    /\ kept = TRUE /\ moved = 0 /\ budget = Faults

Fault(f) == f \in FaultKinds /\ budget > 0 /\ budget' = budget - 1
Late == {<<c[1], TRUE>> : c \in net}
Runs == life = "runs" /\ ~lost
\* What the plugin knows the attachment by.
Id(a) == IF Mut("sameAttachment") THEN of[a] ELSE a

-----------------------------------------------------------------------------
(* Central and the cell. While a move is on record no disk comes or goes.  *)
Names(v) == IF want = 0 THEN FALSE ELSE of[want] = v
Free(v) == \A a \in Atts : of[a] = v =>
    \/ gr[a] \in {"over", "fenced"} \/ Mut("nextBeforeReleased")
    \/ (Mut("fenceWhatIsPlugged") \/ Mut("fenceWhatIsNamed")) /\ life = "over"
\* Also in place of the other volume, whose host may still have it.
Give(v) ==
    /\ life = "runs" /\ mig = "no" /\ last < R /\ Free(v) /\ (v = 1 => ~away)
    /\ ~Names(v)
    /\ last' = last + 1 /\ want' = last + 1 /\ of' = [of EXCEPT ![last + 1] = v] /\ gr' = [gr EXCEPT ![last + 1] = "ready"]
    /\ UNCHANGED <<away, host, rt, move, end, budget>>
Take ==
    /\ life = "runs" /\ mig = "no" /\ want # 0
    /\ want' = 0
    /\ UNCHANGED <<last, of, gr, away, host, rt, move, end, budget>>
Elsewhere ==
    /\ ~Names(1)
    /\ \E a \in Atts : of[a] = 1
    /\ \/ ~away /\ Free(1) /\ away' = TRUE
       \/ away /\ away' = FALSE
    /\ UNCHANGED <<want, last, of, gr, host, rt, move, end, budget>>

-----------------------------------------------------------------------------
(* The host: one step at a time for this Machine.                          *)
Stage ==
    /\ Runs /\ mig = "no" /\ want # 0 /\ gr[want] = "ready" /\ want \notin staged /\ Id(want) \notin ref
    /\ staged' = staged \cup {want}
    /\ UNCHANGED <<cent, ref, out, open, net, rt, move, end, budget>>
\* Also the repeat of a call without an answer. The name is free once the DetachVolume of each
\* attachment before was answered.
Call ==
    /\ Runs /\ (mig = "no" \/ Mut("plugWhileMigrating")) /\ want # 0 /\ want \in staged /\ open \in {0, want}
    /\ open = want \/ rec # want
    /\ staged \ {want} \subseteq out \/ Mut("plugWhileTaken")
    /\ <<want, FALSE>> \notin net
    /\ Mut("noRepeat") => \A c \in net : c[1] # want
    /\ open' = want /\ net' = net \cup {<<want, FALSE>>}
    /\ UNCHANGED <<cent, staged, ref, out, rt, move, end, budget>>
\* The answer, or the list of the runtime, says that the guest has it.
Answer ==
    /\ Runs /\ open # 0 /\ rec = open
    /\ open' = 0
    /\ UNCHANGED <<cent, staged, ref, out, net, rt, move, end, budget>>
\* OK once the machine has it no more. The runtime keeps the number of the call first, so that
\* every AttachVolume sent before is late.
Has(a) == IF Mut("detachByRecord") THEN rec = a ELSE disk = a
\* It is repeated for as long as the Unstage fails, but not once another has the name.
Detach(a) ==
    /\ Runs /\ mig = "no" /\ a \in staged /\ a # want
    /\ a \notin out \/ rec = 0 \/ Mut("detachByName")
    /\ net' = Late
    /\ LET b == IF Mut("detachByName") /\ rec # 0 THEN rec ELSE a
       IN IF Has(b) THEN ~ej /\ ej' = TRUE /\ UNCHANGED <<out, open>>
                    ELSE out' = out \cup {a} /\ open' = (IF open = a THEN 0 ELSE open) /\ UNCHANGED ej
    /\ UNCHANGED <<cent, staged, ref, disk, rec, move, end, budget>>
\* The host keeps no list of the answers: another that has the name says it as well.
Unstage(a) ==
    /\ ~lost /\ a \in staged /\ a # want
    /\ a \in out \/ (rec \notin {0, a} /\ open # a) \/ (Mut("unstageWhileOpen") /\ rec # a)
    /\ staged' = staged \ {a} /\ ref' = ref \cup {Id(a)} /\ gr' = [gr EXCEPT ![a] = "over"]
    /\ open' = IF open = a THEN 0 ELSE open
    /\ UNCHANGED <<want, last, of, away, out, net, rt, move, end, budget>>

-----------------------------------------------------------------------------
(* The machine runtime. Any copy of a call, at any time.                   *)
Land(c) ==
    /\ ~barred /\ disk = 0 /\ ~ej
    /\ ~c[2] \/ Mut("ignoresOrder")
    /\ mig # "run" \/ Mut("plugWhileMigrating")
    /\ disk' = c[1]
    /\ UNCHANGED <<cent, host, rec, ej, move, end, budget>>
\* The same call, or its repeat if the runtime died in between.
Record ==
    /\ disk # 0 /\ rec # disk
    /\ rec' = disk
    /\ UNCHANGED <<cent, host, disk, ej, move, end, budget>>
\* The guest lets go, or it starts anew without the disk.
Eject ==
    /\ ej /\ mig # "run"
    /\ disk' = 0 /\ rec' = 0 /\ ej' = FALSE
    /\ UNCHANGED <<cent, host, move, end, budget>>
Lose(c) ==
    /\ Fault("lose") /\ net' = net \ {c}
    /\ UNCHANGED <<cent, staged, ref, out, open, rt, move, end>>
\* Another disk leaves the guest.
Other ==
    /\ Runs /\ mig = "no" /\ Fault("other")
    /\ net' = Late
    /\ UNCHANGED <<cent, staged, ref, out, open, rt, move, end>>

-----------------------------------------------------------------------------
(* A live move. It may be asked for at any time: whoever asks goes by a    *)
(* status that may be old. The host decides, and refuses for good; the cell *)
(* tries again later.                                                       *)
Ask ==
    /\ Runs /\ mig = "no" /\ asks < Moves
    /\ mig' = "asked" /\ tgt' = want /\ asks' = asks + 1
    /\ UNCHANGED <<cent, host, rt, kept, moved, end, budget>>
Differs == (rec # tgt \/ ej) /\ ~Mut("migrateUncompared")
Unknown == open # 0 /\ ~Mut("migrateWhileOpen")
Check ==
    /\ Runs /\ mig = "asked"
    /\ IF Differs \/ Unknown THEN ~Mut("waitsForPlug") /\ mig' = "no" ELSE mig' = "checked"
    /\ UNCHANGED <<cent, host, rt, tgt, asks, kept, moved, end, budget>>
Start ==
    /\ Runs /\ mig = "checked" /\ mig' = "run"
    /\ UNCHANGED <<cent, host, rt, tgt, asks, kept, moved, end, budget>>
Cancel ==
    /\ mig # "no" /\ Fault("cancel") /\ mig' = "no"
    /\ UNCHANGED <<cent, host, rt, tgt, asks, kept, moved, end>>
\* The guest goes on elsewhere, at a runtime that never had a call for it.
Move ==
    /\ Runs /\ mig = "run"
    /\ kept' = (kept /\ disk = tgt) /\ moved' = (IF tgt # 0 THEN tgt ELSE moved) /\ mig' = "no"
    /\ disk' = tgt /\ rec' = tgt /\ ej' = FALSE /\ open' = 0 /\ net' = {}
    /\ UNCHANGED <<cent, staged, ref, out, tgt, asks, end, budget>>

-----------------------------------------------------------------------------
(* The end. DeleteMachine bars the machine's id, so it settles every call. *)
Delete ==
    /\ life = "runs" /\ mig # "run" /\ Fault("delete")
    /\ life' = "deleted" /\ want' = 0 /\ mig' = "no"
    /\ UNCHANGED <<last, of, gr, away, host, rt, tgt, asks, kept, moved, barred, lost>>
Gone ==
    /\ life = "deleted" /\ ~lost
    /\ life' = "gone" /\ barred' = TRUE /\ disk' = 0 /\ rec' = 0 /\ ej' = FALSE /\ open' = 0 /\ out' = out \cup staged
    /\ UNCHANGED <<cent, staged, ref, net, move, lost, budget>>
Lost ==
    /\ life # "over" /\ ~lost /\ Fault("hostLost") /\ lost' = TRUE
    /\ UNCHANGED <<cent, host, rt, move, life, barred>>
\* Everything that the record has: an attachment is on it before the grant is made, and
\* leaves it once the host let go.
Fence ==
    /\ lost /\ life # "over"
    /\ gr' = [a \in Atts |-> IF gr[a] = "ready" /\ (Mut("fenceWhatIsPlugged") => rec = a) /\ (Mut("fenceWhatIsNamed") => want = a)
                             THEN "fenced" ELSE gr[a]]
    /\ life' = "over" /\ want' = 0 /\ mig' = "no"
    /\ UNCHANGED <<last, of, away, host, rt, tgt, asks, kept, moved, barred, lost, budget>>
\* The host is back, and removes what was cut off.
Back ==
    /\ lost /\ life = "over"
    /\ lost' = FALSE /\ barred' = TRUE /\ disk' = 0 /\ rec' = 0 /\ ej' = FALSE /\ open' = 0 /\ staged' = {}
    /\ UNCHANGED <<cent, ref, out, net, move, life, budget>>

Next ==
    \/ Take \/ Elsewhere \/ Stage \/ Call \/ Answer \/ Record \/ Eject \/ Other
    \/ Ask \/ Check \/ Start \/ Cancel \/ Move \/ Delete \/ Gone \/ Lost \/ Fence \/ Back
    \/ \E v \in Vols : Give(v)
    \/ \E a \in Atts : Detach(a) \/ Unstage(a)
    \/ \E c \in net : Land(c) \/ Lose(c)
Fairness ==
    /\ WF_vars(Stage) /\ WF_vars(Call) /\ WF_vars(Answer) /\ WF_vars(Record) /\ WF_vars(Eject)
    /\ WF_vars(Check) /\ WF_vars(Start) /\ WF_vars(Move) /\ WF_vars(Gone) /\ WF_vars(Fence) /\ WF_vars(Back)
    /\ WF_vars(\E c \in net : Land(c))
    /\ \A a \in Atts : WF_vars(Detach(a)) /\ WF_vars(Unstage(a))
FairSpec == Init /\ [][Next]_vars /\ Fairness

-----------------------------------------------------------------------------
\* What the guest has is staged for it. Else it may be the disk of anybody.
DiskIsStaged == disk # 0 => disk \in staged
\* One Machine can write a volume, whatever is still staged on a host that was cut off.
OneWriter ==
    LET writers(v) == {a \in staged : of[a] = v /\ gr[a] # "fenced"}
    IN (\A v \in Vols : Cardinality(writers(v)) <= 1) /\ (away => writers(1) = {})
\* No guest is asked to let go of a disk that its Machine names.
NamedStays == ej => disk # want
\* A guest arrives with exactly the disks that it had.
KeepsItsDisks == kept
\* Once nobody changes anything any more, the guest has what the Machine names, no call
\* and no move is open, and nothing is left of what it gave back.
Settled ==
    /\ mig = "no" /\ open = 0 /\ ~lost /\ life # "deleted"
    /\ disk = want /\ rec = want /\ staged = (IF want = 0 THEN {} ELSE {want})
Settles == <>[]Settled
\* Reached: a guest arrived with a disk that came live, gave it back there, and got it again.
NeverReturns == ~(moved \in 1..(R - 1) /\ kept /\ disk = R /\ life = "runs")
\* Reached: the guest has the volume that got the name while the one before is still staged.
NeverOverlaps == ~(rec # 0 /\ rec = want /\ rec = disk /\ staged # {want})
=============================================================================
