# CR-16 turn accounting and notices

This patch addresses three of [issue #60's](https://github.com/phreddrick/GB/issues/60)
four findings. **Dead-ship recycling remains open.** The existing CR-18
world transaction, schedule, and CR-15 RNG checkpoint format are unchanged.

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

## Separate recycling work

C collects dead IDs in number order before rebuilding orbit chains and reads
its free file in reverse insertion order (`source/doturn.c:233–237`,
`source/files_shl.c:289–313,444–480`). The experimental Go implementation was
able to retire eligible rows and publish reclaimed IDs at the world commit,
but a reference to an empty reclaimed number could then pin the LIFO tail.
Adding command admission checks for protect, transport and aim addressed
ordinary creation of such a reference. An imported durable reference or an
actor-only reference can still exist and requires allocator handling.

The follow-up must leave a pinned ID unavailable while continuing to issue
safe IDs through ordinary construction, staged turn spawns, checked
construction and enrollment. It also needs checks for an intervening
reference when the transaction revalidates the allocation. This patch
contains no dead-row deletion, new free-list entries, or allocation-policy
changes. Existing dead-ship rows and command routing remain as on master.
