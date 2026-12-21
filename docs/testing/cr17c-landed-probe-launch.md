# CR-17c atomic launch for a landed Space Probe

This slice of [#43](https://github.com/phreddrick/GB/issues/43) covers explicit
single numeric launches such as `launch #7` for a live, race-owned Space Probe
landed on a planet with an empty hold. The existing numeric selection rules
still allow an active governor of the same race even when the ship has another
governor assignment. God, type and multi-selection, extra arguments, peer
undock, carrier launch, and other existing routes retain their behavior.

The previous dispatcher saved the launched Probe while the stellar AP debit
remained in memory. A cold open before a persisted turn lost that debit. A
fuel-short launch lost its AP-only debit the same way. The Go dispatcher and
the [C launch reference](../../source/launch.c) both check overload, then AP,
then fuel. The checked route preserves that order and the existing Go launch
math. A settled fuel-short command commits one stellar AP and leaves ship
and planet unchanged. A new attempt can spend another AP.

The [checked Shuttle launch](cr17c-shuttle-surface-launch.md) now also handles
this Probe route. It checks race, star, selected ship, planet and full orbit
preimages. Success saves the undocked ship, exact fuel and mass debits, stellar
AP and any newly explored planet in one transaction. The Probe stays on the
same planet orbit list with the same links. Caller and observer output follows
confirmed installation.

Proven legacy construction prepends and coherent historical differences
between actor and saved orbit lists defer without entering the writer or
spending AP. This includes a detached Probe with compatible saved location
and a saved predecessor that skips a Probe linked in the actor. A scheduled
turn can rebuild these lists. A different pending build cannot explain an
unrelated orphan. Broken links and conflicting physical roots still halt.
The checked transaction retains the same late-conflict and uncertain-outcome
fences.

Real dispatcher tests cover a same-turn atomic build, fuel load and launch,
fresh/known planets, an interior member with exactly enough fuel, governor
compatibility, foreign ownership, insufficient AP and fuel, and bounded
notices. The process-death cases compare complete logical records before any
reopen-time or turn activity. They cover database writes and boundaries before
and after commit, together with subsequent scheduled turns and restart. The
fault tests exercise rollback, a late conflicting root and uncertain outcomes.
