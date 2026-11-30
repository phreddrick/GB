# CR-17c atomic Shuttle launch from a planet surface

This slice of [#43](https://github.com/phreddrick/GB/issues/43) and
[#45](https://github.com/phreddrick/GB/issues/45) covers an explicit single
numeric Shuttle selection from a planet surface. The Shuttle must be alive,
race-owned, ordinarily landed, and have an empty hold. The typed planner checks
the same bound. Valid historical list or hold discrepancies can defer. Type
selectors, extra arguments, other hulls, God races, occupied or containing holds,
and peer undock retain their existing routes.

## Baseline and compatibility

On base 77e5b29e31ca05db6ae9d11038468f459890de9a, the real dispatcher marked the
planet explored before saving the launched ship. At the success notice a saved
Shuttle still appeared landed and the AP charge existed only in memory. A cold
open before a turn or orderly flush found the launched ship and the old AP
balance. Insufficient fuel also consumed one actor AP while the saved AP was
unchanged.

Numeric Go selection uses race ownership, including a caller from the same race
whose governor assignment differs from the Shuttle's. That behavior stays in
place. The original [C launch](../../source/launch.c) checks governor assignment,
charges AP before checking fuel, and saves the launched ship before success. This
slice preserves the existing Go authorization (tracked separately under #53),
gravity and fuel calculations, mass change, and two continuous position offsets.
It also preserves the settled-world refusal order: overload before AP, AP before
the gravity and fuel messages. Insufficient AP goes to the issuing governor.

A launch clears docking, changes the destination kind and clears the notified
flag, leaving the planet-orbit list and its order intact. Success charges one
star AP and marks exploration only when necessary. A valid fuel shortage also
charges one star AP, without changing the Shuttle or planet. This is a durable
refusal outcome. A subsequent fuel-short attempt is a new command and can spend
another AP.

## Transaction and recovery

The actor and store independently check the complete applicable planet chain
and the selected Shuttle's physical memberships. An advisory destination is
insufficient evidence for a hold. Actual competing roots into the selection,
including through a predecessor, and children declaring the Shuttle as their
hold are checked again inside the write transaction. A child saved by legacy
landing before its parent makes an apparently empty hold unsettled. This
requires a structural reference scan. It reads the ship
links and root fields without decoding all unrelated planet sectors into
memory. The bounded writer checks the full race, star, planet and ship-chain
preimages through the existing maintenance, write-fence and late-conflict
checks. It writes two or three records on success and just the star on fuel
shortage. It never allocates or rewrites an ID.

Independently valid pending records or proven historical held or detached
membership defer without spending AP or repairing topology. Missing or cyclic
links and competing roots HALT. Once the command is admitted, no fallback to
the legacy writer occurs. Late conflicts, uncertain results and failed actor
installation halt without a stale shutdown flush.

An out-of-scope same-star surface landing through legacy `land` (such as a
bare numeric selector) spends one star AP
in actor memory. It saves the landed ship and planet while the stored star
still has its prior AP balance. An immediate `launch #N` of the otherwise
eligible Shuttle defers with no additional AP debit or writes. After the next
persisted turn settles the landing debit, the Shuttle can launch and spend
exactly one more AP. The [checked explicit landing](cr17c-shuttle-surface-landing.md)
commits its AP immediately and supports an immediate checked launch.

Every confirmed change installs at its existing actor address before either
the caller or observers see launch output. Gravity, observer and caller
notices retain their relative order. Observer delivery remains best effort.
There is no durable command-ID or notice-replay guarantee.

## Regression coverage

The dispatcher tests cover explored and unexplored planets, exact fuel at an
interior list member, insufficient fuel, overload and zero AP, numeric
governor compatibility, unchanged legacy routing, notice order, positive
historical witnesses, and genuine actor or persisted topology corruption.
They inject late changes to primary preimages and a late competing hold
outside those preimages, verify uncertain and confirmed-but-failed outcomes,
and require HALTED shutdown to leave the store alone.

The same-star regression starts with a settled Shuttle in planet orbit and
uses the real dispatcher to land, defer an immediate launch, and retry after
one persisted movement segment. It checks the landing debit in actor memory,
an unchanged database and actor on deferral, and a single durable launch
debit on retry.

The existing real-engine test process harness runs the dispatcher and stops at
database or actor boundaries for an actual SIGKILL. The first cold open
compares the complete old or new logical record set before any turn or engine
repair. A separate uninhabited star with a crewless Shuttle earns no AP in the
fixture's subsequent full update. Scheduled segment, update and restart
therefore verify exactly one durable charge without a cap or random income
concealing an error. A second launch of a successfully launched ship spends
no AP. A new insufficient-fuel attempt deliberately spends one additional AP.
These tests cover application process death around bbolt, without simulating
power loss or physical storage failure.

## Review follow-ups

The structural reference scan runs at admission and again inside the write
transaction. Its cost grows with the number and serialized size of stored
records. Independent review flagged this as a performance follow-up, and
large-world launch latency remains unbenchmarked.

Independent review also exercised single-AP and additional selector
boundaries in disposable tests. Dedicated permanent cases for those
lower-priority boundaries remain follow-up coverage.
