# CR-28 · ShipSpecial at construction

A new Spore Pod starts with both heat and decay at zero. It warms in star orbit, decays in planet orbit and tests the threshold **before** incrementing on each ship pass. Crossing the threshold therefore takes effect on the following pass. Infection still uses the existing spore survival and sector rules.

A new Terraformer or Space Plow starts **off**, with move program `5` (stay on this sector) and cursor zero. With an eligible landed, crewed and fueled Terraformer, `order #N on` is sufficient. A full update runs its planet action. A movement segment alone cannot terraform. A move program such as `order #N move 6s` instead moves east before attempting work, then switches off on the following update. Crew and damage govern success. Gas and already-preferred terrain are excluded. Success changes the sector's **condition** to the race's preferred terrain and clears efficiency, mobilization, occupants and ownership. The permanent geological type stays the same. Browser Survey reads the condition. A Plow raises fertility on liked, non-saturated terrain; its effect need not change the map glyph. These rules come from `source/build.c` (create_ship_by_planet/create_ship_by_ship), `source/order.c` (move/on) and `source/doplanet.c` (moveship_onplanet/terraform/plow).

## Constructor audit

C's Getship and Getfactship in `source/build.c` clear the entire hull, including the inline union in `source/ships.h`. In Go the corresponding pointer must exist before the first consumer. InitZeroBuildSpecial is called on **each hull**, including each product of a batch.

| Type | Initial special state |
|---|---|
| Spore Pod; Terraformer and Plow | Zero pod counters; zero movement cursor |
| Dust canister and greenhouse gas | Timer zero, including before launch |
| Space Mirror, space/ground telescope, tractor beam | Zero aim fields (universe level, zero intensity, no ship target). The C can_aim type range includes all four. Go's broader aim command eligibility is unchanged. |
| Missile | Fixed impact at (0,0), scatter off |
| Mine; AVPM | Mine starts disarmed, trigger radius 100. Transport target zero, receive off. |
| VN; Berserker | VN starts busy, generation 1, progenitor = issuing player. Direct Berserker retains Getship's racial progenitor. A factory design has zero progenitor as in Getfactship. No batch shares a mutable mind. |
| Toxic waste container | Retains the planet-specific toxin pickup at construction; a build away from the surface starts empty. |
| Other hulls | Empty special object. The ordinary Space Probe is distinct from the Spore Pod. |

Legacy planet, factory, exterior and hangar construction all finalize individual hulls through initializeNewShip. The closed star-Cargo transaction also constructs Mirrors, so its proposal and transaction replay use the same initializer. Other closed construction products (factory, shuttle, Carrier, Space Probe, Station, Habitat, OAP) need no special member. Enrollment's government ship has none. Turn-created VN/Berserker descendants inherit their own lineage in spawnVN, and the planet's generated waste container already records its toxin load. Those paths retain their own semantics. The allocator, persistence schema and transaction boundaries are unchanged. Legacy per-record construction retains its existing durability limits.

This change has no save migration. It never resets an existing cursor, timer, programmed aim or lineage during load. Older stored ships missing a member retain their prior behavior: a Terraformer/Plow can initialize its cursor through the existing move order; a previously built pod with absent pod data does not acquire counters merely by reopening the world. Repair of existing saves would need a separate decision about when those devices should begin acting.

## Regressions

Run `go test -count=1 -run '^TestCR28' ./internal/game` from `go/`. The dispatcher fixtures cover all 47 direct build types (God authority for unrestricted audit), an ordinary metamorphic pod batch, eligible ordinary surface devices, a designed factory product, independent atomic Cargo Mirrors on reused and fresh IDs, counters/sector effects, and bbolt close/reopen. Fixture-only short thresholds and full staffing make the pod and surface outcomes observable without changing production settings. Existing CR-17 star Cargo fault/crash tests independently check allocator and graph records, atomic debits and after-commit recovery.
