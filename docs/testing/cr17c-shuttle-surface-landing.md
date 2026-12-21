# CR-17C atomic Shuttle and Space Probe landing on a planet surface

This slice of [#43](https://github.com/phreddrick/GB/issues/43) and
[#45](https://github.com/phreddrick/GB/issues/45) covers
`land #N x,y` with two arguments. The selected ship is a living ordinary
race-owned Shuttle or Space Probe, flying in the caller's selected planet orbit with an
empty hold, zero damage and sufficient fuel. The numeric Go selector
permits a same-race caller assigned to a different governor than the ship.
The caller still needs the matching planet directory. An undocked navigation
order pointing at a ship is advisory. A physical hold or contradictory
membership is checked independently.

Bare numbers, type and wildcard selectors, extra arguments, other hulls,
God, carried or carrying ships, the Carrier target route, insufficient-fuel
or damage crash paths, and landings with a firing hostile battery retain
their existing handling. Refusals for overload, zero AP, mismatched scope,
distance and invalid coordinates retain their Go order and output.

## Baseline and compatibility

On master `ded80698914f2fed24134722f3f32f3dd0301c82`, an alternate same-race
governor dispatched a normal landing with five star AP. At the landed notice,
the stored Shuttle was still undocked and stored AP was five while actor AP
was four. After the command the stored Shuttle was landed and stored AP was
still five. The immediate explicit launch deferred. The new dispatcher test
failed at these three assertions on the base and passes with the transaction.

The ordinary successful path in [original C](../../source/land.c) and
[Go](../../go/internal/game/commands_nav.go) sets the sector and ship position,
uses the gravity-derived fuel and mass debit, sets docking and the planet
destination, and charges one star AP. It leaves the planet-orbit chain and
the sector unchanged. It emits gravity, distance, any wasteland/allied/alien
warning, an observer notice routed through the star's governor table, and
caller success. The staged route preserves those messages and their order.
It sends them after confirmed installation. The original C checks assigned
governor authority. The Go route keeps the existing same-race numeric rule.
Neither the C++ comparison nor an unrelated permission change overrides it.

Legacy `crashCheck` draws once in `[1,100]` even when zero damage and adequate
fuel guarantee success. The actor consumes one draw from the same Go game RNG.
The typed planner and store draw none. The checked path does not use the
legacy crash diagnostic scratch variable.

## Transaction and recovery

The actor uses the [surface-launch location checks](cr17c-shuttle-surface-launch.md)
to establish complete current planet membership and detect historical or
pending actor/store differences. The unchanged entire planet and ordered
orbit are witnesses. If Defense is on, a foreign planetary stockpile with
population, guns and destruct makes that race row relevant, including a
witness of absence if there is no race. An armed race that has declared war
uses the legacy defense path. Armed peaceful and absent races can admit.
The caller race and any foreign race that determines the sector warning
are also checked. An actor/store disagreement in these witnesses defers;
a late change before the write transaction fails its check.

A single checked bbolt transaction writes only the ship and its star AP.
It independently derives legal changes, checks the pinned preimages and
physical membership, and honors the maintenance and turn write fences.
The planet, orbit, allocator and unrelated records remain unchanged.
Confirmed records install at their existing actor addresses before notices.
There is no fallback to legacy writes after entering the checked path.
Coherent pending state defers without AP. A structural contradiction, late
conflict, uncertain commit or failed install halts with stale shutdown flush
suppressed. Delivery after commit remains best effort.

For the admitted case an immediate admitted `launch #N` needs no intervening
turn. One AP commits at each operation; launch still marks exploration when
needed. On a supported landing, a returning Probe can land, refuel, and launch
in the same turn for three total stellar AP, then restart exploration explicitly. The authentic bare-number legacy landing remains in #103 tests to
prove that launch defers while that out-of-scope writer's AP is unsettled.

## Tests

The dispatcher tests cover one and multiple available AP, exact fuel,
interior chain membership, same-race governor mismatch, unchanged records
and actor identities at every notice, and advisory destinations. Cases
exercise Defense enabled, peaceful, absent and firing batteries, warning
order, compatible legacy routing and refusal order. Other cases pin safe
deferral, structural corruption, late changes to a ship, planet,
diplomacy or root, revoked actor preimages, unconfirmed writes and
shutdown suppression.

The real test subprocess is stopped before writes, after each record write,
before transaction completion, after commit, before install, and after
install before output. On first cold open with no actor running, the test
compares the full logical byte image to the complete old or new state.
An uninhabited-star fixture avoids AP earnings concealing loss or duplication.
The post-commit case then validates a scheduled segment, full update and
restart while the ship remains landed, followed by another durable launch.
Both hulls run through every crash boundary and the restart check. On the
pre-extension master, the Probe dispatch reproduced the same split AP and
ship state as the original Shuttle, and immediate launch deferred.
This covers process death around bbolt application boundaries. Physical I/O
faults and power loss remain outside this evidence.
