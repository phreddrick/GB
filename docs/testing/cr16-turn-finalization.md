# CR-16 turn accounting and notices

The accounting and notification changes from
[PR #112](https://github.com/phreddrick/GB/pull/112) cover three of
[issue #60's](https://github.com/phreddrick/GB/issues/60) findings. The
separate recycling change covers the remaining finding. Both use the
existing CR-18 world transaction. They preserve the schedule and CR-15
RNG checkpoint format.

| Finding | Behavior | Verification |
| --- | --- | --- |
| Block systems and VPs | Reset every block once at full-update entry. Count uniquely controlled systems at the established Phase 3b occupation boundary and score 10 VPs per system. Movement segments leave both fields alone. | `TestCR16BlockSystemsAreRecounted` covers repeated updates, loss of control, movement segments and cold reopen. |
| Government AP | A live capital docked at a planet, or docked inside a live Habitat at a star or planet, qualifies for the established star and universe AP formulas. A capital directly docked at a star takes the ungoverned path. | `TestCR16GovernmentScopeAndAP` verifies both persisted AP balances with positive planet points in the controls. |
| Offline turn notices | Queue timestamped nova, discovery and victory telegrams for active offline governors inside the turn transaction. Keep the existing best-effort race broadcast for online sessions after commit. If an inbox recipient connects before release, omit the live copy for that governor. | `TestCR16TurnMailboxCommitAndAbort` covers reconnect, inactive governors and rollback. `TestCR16CensusAndMailboxCrashBoundaries` uses actual SIGKILL before writes, after writes in the open transaction, and after commit before release, then checks the first cold reopen and a subsequent update. |

## Original C and Kaladron

- The old C block reset appears after the planet census
  (`source/doturn.c:332–349`). CR-16 needs the freshly counted systems to
  reach scoring. The pre-census reset and later count and score in
  [Kaladron e603f958](https://github.com/kaladron/galactic-bloodshed/blob/e603f958e9e39c5a3257005ff1d7fa890e8192e9/gb/turn/doturncmd.cc#L155-L164)
  corroborate this placement. The existing #49 occupation observation point
  remains in place.
- C's `governed` predicate (`source/doturn.c:494–504`) accepts the planet
  destination and Habitat containment. Go additionally checks planet orbit
  and a live host. This prevents stale destinations and wrecked Habitats
  from conferring government. The established AP arithmetic and caps stay
  in place.
- C queues nova, discovery and victory through `push_telegram_race`
  (`source/doturn.c` and `source/tele.c`). Go persists copies for governors
  identified as offline when each event is buffered. A session identified as
  online can disconnect before release and miss the live copy. There is no
  postcommit inbox write for that window. Completion notices remain
  transient. The existing rules can announce victory again on later turns.

## Dead hulls and ship-number reuse

C collects dead IDs in number order after movement and maintenance, before
rebuilding orbit chains, on both updates and segments
(`source/doturn.c:233–237`). It retains physical file slots and pops the last
number written (`source/files_shl.c:289–313,444–480`). Go samples dead hulls
at the same point. It removes an eligible ship row, appends its free-list
entry, and marks the ID in the same transaction as the rebuilt world.
Newly retired IDs cannot be allocated within that turn. Late casualties
are eligible at the next movement pass.

The retirement transaction checks the store revision and each candidate's
original row bytes. It checks the proposed graph after the rebuild,
including orbit and nested/docked links, navigation, dormant orders,
transporter and aim fields, capitals, and historic enrollment placements.
Actor-only directories and references discarded by the initial reload
also pin numbers. A wreck can remain indefinitely if a reference remains.
The recycler does not clear references to make space.

A reference can appear after a wreck has been retired. The checked and
turn allocators take the most recent eligible free slot and leave pinned
reclaimed entries untouched, even when another slot is found below them.
When no eligible slot is available, they append above the durable ship
numbers, free-list numbers and reclamation markers. Turn allocation also
includes the current actor's highest row. Markers are retained if a
free-list entry is missing, so a former ship identity cannot become a
fresh append. Late durable references are checked again before any writes,
and a committed command or turn consumes exactly the slots it used.
Enrollment and checked construction retain their distinct validation of
slots predating CR-16.

Ordinary legacy builds can allocate a number before they save their ship.
That path uses eligible older free slots or the safe append path. It
leaves reclaimed slots for the allocators that commit the new row with
the deletion of its free-list entry. This boundary avoids introducing a
new lost-slot window into split-save construction. Legacy protect,
transporter and aim commands retain their existing behavior. A stored
advisory number can keep one reclaimed slot unavailable without blocking
construction or enrollment elsewhere. Clearing the reference restores
LIFO eligibility on the next checked allocation. External historical
text and a player retyping an old bare number have no generation identity.

`ship_recycling_test.go` exercises dispatcher orders, ordinary and
checked construction, resumed enrollment, the VN and toxic-waste spawners and
real process death. `ship_retirement_test.go` verifies individual graph
references, late writers, wrong candidate fingerprints and allocator
fallback. These tests use disposable databases.
The VN fixture also exposed a preexisting nil race passed into the player
design-cost helper. Replication now leaves the replica's build-cost field
zero, as initialized by `source/VN.c`, and still charges the parent the
original ability-table cost per replica.

For a future approved rollout, a segment or update can write reclamation
metadata. A pre-CR-16 process does not honor the allocator markers.
Rollback after reclamation requires a compatible pre-upgrade recovery
point and a separately authorized restore. The independent CR-15
checkpoint and CR-14 Market rollout caveats also apply.
