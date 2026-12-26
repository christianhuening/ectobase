----------------------------- MODULE PowerOrder -----------------------------
(***************************************************************************)
(* The power of one machine: the computelet's UpdatePower calls, whose     *)
(* answers may be lost and whose copies may arrive at any later time, any  *)
(* number of times; the MachineRuntime that keeps the highest generation   *)
(* it applied (eri.ectobase.dev/safe-retry); the journal's open power-ons, *)
(* and the runtime's list that resolves them (Journal.ResolveListed). The  *)
(* guest may shut itself down. The answer to a power-off resolves the open *)
(* power-ons of earlier generations (Journal.PoweredOff). DeleteMachine is *)
(* not here: it bars the id, see JournalResolution.                        *)
(***************************************************************************)
EXTENDS Integers, FiniteSets

CONSTANTS
    G,          \* the generations of the instance, 1..G
    OffIsSent,  \* "ifOpen": a power-off is sent to a machine that is on, or of which a
                \* power-on is open; its answer resolves that one (the code)
                \* "ifOn": only to a machine that is on (as it was before)
    Mutation
MutationSet == {"none", "ignoresGeneration", "startsEnded", "listedOff", "givenLate", "lostOffResolves", "listedAll"}
ASSUME G \in 1..5 /\ OffIsSent \in {"ifOn", "ifOpen"} /\ Mutation \in MutationSet
Mut(x) == Mutation = x
Gens == 1..G
Powers == {"on", "off"}

VARIABLES
    gen, want,  \* the instance: its generation, and the power it asked for at each
    net,        \* the calls ever made, <<generation, power>>: a copy of each may still come
    open,       \* the generations whose power-on the journal has as unresolved
    said,       \* the last generation at which the host reported the machine stopped
    high,       \* the runtime: the highest generation it applied,
    power,      \* the power it shows,
    stopping,   \* whether the guest shuts down on its order,
    ended,      \* whether the machine is TERMINATED: the guest ended by itself
    by,         \* the generation of the call that started the guest last
    list        \* the pass that asks for the list: "no" | "asked" | "on" | "off", and given
vars == <<gen, want, net, open, said, high, power, stopping, ended, by, list>>
inst == <<gen, want>>
runtime == <<high, power, stopping, ended, by>>

Init ==
    /\ gen = 1 /\ want \in {[g \in Gens |-> IF g = 1 THEN p ELSE "off"] : p \in Powers}
    /\ net = {} /\ open = {} /\ said = 0
    /\ high = 0 /\ power = "off" /\ stopping = FALSE /\ ended = FALSE /\ by = 0
    /\ list = [is |-> "no", given |-> {}]

-----------------------------------------------------------------------------
(* The runtime.                                                             *)
Accepts(c) ==
    /\ c[1] >= high \/ Mut("ignoresGeneration")
    /\ c[2] = "on" => ~ended \/ Mut("startsEnded")
Apply(c) ==
    /\ Accepts(c)
    /\ high' = IF c[1] > high THEN c[1] ELSE high
    /\ IF c[2] = "on"
       THEN (/\ power' = "on" /\ stopping' = FALSE /\ ended' = FALSE
             /\ by' = IF power = "on" THEN by ELSE c[1])
       ELSE (stopping' = (power = "on") /\ UNCHANGED <<power, ended, by>>)
Stopped ==
    /\ stopping
    /\ power' = "off" /\ stopping' = FALSE
    /\ UNCHANGED <<inst, net, open, said, high, ended, by, list>>
GuestEnds ==
    /\ power = "on"
    /\ power' = "off" /\ stopping' = FALSE /\ ended' = TRUE
    /\ UNCHANGED <<inst, net, open, said, high, by, list>>
\* A copy of a call that was made before, answered to nobody.
Late(c) ==
    /\ c \in net /\ Apply(c)
    /\ UNCHANGED <<inst, net, open, said, list>>

-----------------------------------------------------------------------------
(* The user and the computelet's pass. A power-on goes on record before it  *)
(* is made; its answer takes it off again. A power-off is not on record.    *)
Change(p) ==
    /\ gen < G
    /\ gen' = gen + 1 /\ want' = [want EXCEPT ![gen + 1] = p]
    /\ UNCHANGED <<net, open, said, runtime, list>>
Call(p) == <<gen, p>>
On ==
    /\ want[gen] = "on" /\ power = "off" /\ ~ended
    /\ net' = net \cup {Call("on")}
    /\ \/ Apply(Call("on")) /\ open' = open \ {gen}
       \/ open' = open \cup {gen} /\ UNCHANGED runtime
    /\ UNCHANGED <<inst, said, list>>
Off ==
    /\ want[gen] = "off" /\ (power = "on" \/ (OffIsSent = "ifOpen" /\ open # {}))
    /\ net' = net \cup {Call("off")}
    \* It is applied and answered, applied without an answer, or not applied yet.
    /\ LET resolved == IF OffIsSent = "ifOpen" THEN {g \in open : g < gen} ELSE {}
       IN \/ Apply(Call("off")) /\ open' = open \ resolved
          \/ Apply(Call("off")) /\ UNCHANGED open
          \/ UNCHANGED runtime /\ open' = IF Mut("lostOffResolves") THEN open \ resolved ELSE open
    /\ UNCHANGED <<inst, said, list>>
ReportStopped ==
    /\ want[gen] = "off" /\ power = "off" /\ said < gen
    /\ OffIsSent = "ifOpen" => open = {}
    /\ said' = gen
    /\ UNCHANGED <<inst, net, open, runtime, list>>
\* The inventory: what is open, then the runtime's list, then what it resolves: nothing if
\* two are open, as the list does not tell which of them took effect.
Ask ==
    /\ list.is = "no" /\ open # {}
    /\ list' = [is |-> "asked", given |-> open]
    /\ UNCHANGED <<inst, net, open, said, runtime>>
Answer ==
    /\ list.is = "asked"
    /\ list' = [list EXCEPT !.is = power]
    /\ UNCHANGED <<inst, net, open, said, runtime>>
Resolve ==
    /\ list.is \in Powers
    /\ open' = IF (list.is = "on" \/ Mut("listedOff")) /\ (Cardinality(open) = 1 \/ Mut("listedAll"))
               THEN open \ (IF Mut("givenLate") THEN open ELSE list.given) ELSE open
    /\ list' = [is |-> "no", given |-> {}]
    /\ UNCHANGED <<inst, net, said, runtime>>

Next ==
    \/ \E p \in Powers : Change(p)
    \/ \E c \in net : Late(c)
    \/ On \/ Off \/ ReportStopped \/ Stopped \/ GuestEnds \/ Ask \/ Answer \/ Resolve
Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
\* What the journal has no more starts no guest that is to be off: a call of an earlier
\* generation, resolved or answered, is no danger.
ResolvedIsHarmless ==
    \A g \in Gens \ open :
        <<g, "on">> \in net /\ want[gen] = "off" /\ power = "off" => ~Accepts(<<g, "on">>)
\* A machine that was reported stopped is started by no earlier call.
StoppedStays == power = "on" => by > said
\* What the list resolved was applied, or something later was.
ResolvedWasApplied == \A g \in Gens \ open : <<g, "on">> \in net => high >= g
=============================================================================
