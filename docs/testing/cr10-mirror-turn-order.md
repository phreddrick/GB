# CR-10 Space Mirror turn order

This is the first bounded slice of [#49](https://github.com/phreddrick/GB/issues/49).
One stationary Space Mirror aimed at its own planet exercises the dependency
between the ship pass and the planet interior pass. It uses a 1×1 planet,
one occupied sector with one unit of extractable material, base temperature
10, an undamaged Mirror with intensity 37, and a production autoreport.
There is a no-aim control from the same starting world. The fixture checks
the first committed update, before a second turn can hide the error.

## Reference and reproduction

- [Original C turn driver](../../source/doturn.c) resets Stinfo on full updates,
  advances star and planet motion, calls the speed-ordered ship pass, rebuilds
  orbit chains, runs ABMs and surviving planet missiles, and then processes
  planet interiors (lines 67–99, 209–217, 239–305).
- [Original C Mirror](../../source/doship.c) runs through the update-only
  ship dispatch (177–181). The planet target writes the warming to
  `Stinfo.temp_add` (665–679). [Original C planet processing](../../source/doplanet.c)
  snapshots compatibility before setting weather, then applies
  `RTEMP + temp_add + int_rand(-5,5)`, produces from sectors and includes
  temperature in the autoreport (130, 259–275, 392–408).
- The disposable C harness follows the existing C fixture build convention.
  It executed the original `do_mirror`, `doplanet`, sector producer and helpers
  from unmodified translation units. It used an in-memory sector and an
  inbox capture instead of server files. Its outer sequencing is derived
  from `doturn.c`. It does not execute a full C `do_turn`. A scripted C
  `random()` value of 104 gives zero weather jitter and preserves the
  integer Mirror result. All unrelated link stubs abort if called.
- On Go base `0d6702944749d017f3a9c0a2e76e0383d4ef65fc`, the real actor
  update committed the aimed and no-aim cases at 15 and omitted the warming
  line. Replacing only the revised `turn.go` with the base version in a
  disposable Go overlay reproduced that failure. The no-aim control passed
  on both versions.

| Fixture on its first full update | Saved temperature | Resource, fuel, destruct | Warming in report |
|---|---:|---|---|
| Original C in the reference order | 47 | 1, 1, 0 | `Temp: 10 to 47` |
| Same C functions with reversed ordering | 10 | 1, 1, 0 | Absent |
| Base Go with aim, seed 27 | 15 | 1, 1, 0 | Absent |
| Revised Go with aim, seed 27 | 47 | 1, 1, 0 | `Temp: 10 to 47` |
| Go without aim, seed 27 | 15 | 1, 1, 0 | Absent |

The occupied sector finishes at population 20 and support capacity 10,100 in
these cases. The fixture verifies contemporaneous warming and production
reporting while preserving the quantity of first-update production. Both
implementations compute compatibility before the planet's new weather, so
new weather is not a reason to move the compatibility calculation. The
fixture uses a co-located target and an integral intensity result to avoid
the separate distance, rounding and population parity questions.

## Turn boundary

The change moves the Go planet-interior pass after ship actions, orbit
rebuild, ABMs and planet-directed missiles, before existing star and race
accounting. Stability and orbital motion still precede ship actions. The
planet loop retains its star/planet order and per-star progress reporting.
It runs only on full updates. Movement segments still advance ships and
use the existing schedule. At the moved boundary, planet-local work sees
arrivals, departures and surviving ships in the rebuilt lists. Planet-local
ship processing still skips dead ships. Toxic-waste container construction
still inserts through its existing list path and uses turn-staged allocation;
the newly constructed ship does not take an earlier ship turn.

There is no change to turn fencing, the single `CommitWorld` transaction,
schedule math, effect buffering, schema or ship-iteration policy. The
fixture checks the world, inbox, schedule and commit record on first cold
open before a new actor starts. An in-transaction error halts and reloads
the old planet and clears the buffered effects. Actual subprocess SIGKILL
after all the transaction writes but before commit preserves the old
state. SIGKILL just after commit, before publication or live notices,
preserves the complete new state. The cold retry from the old state
commits once. These are process-death tests around bbolt boundaries.

## RNG and continuation

The same game RNG functions are called in a different order. In this fixture,
star stability draws first. The base Go weather call comes next, yielding
+5, and the Mirror's `roundRand` draw happens after the planet has finished.
The revised pass runs the Mirror's draw before weather, which then yields 0.
The 37-degree warming survives the update. The same seed, no-aim control
continues to yield +5. Larger worlds can reassign random draws among ship
actions, planet interiors and later star processing, including a shift of
the star-stability draws past prior planets' former position. No general
cross-world determinism is claimed.

The current turn uses the process-global Go RNG. The universe seed records
generation parameters, and neither the schedule nor `WorldCommit` contains a
runtime RNG state. The fixture seeds only in isolated test processes. It
compares uninterrupted play with an engine reopen in the same process,
preserving the existing stream, and compares a fresh process restart with
an uninterrupted engine given the same explicit seed at the same durable
checkpoint. Record keys, sequences, gameplay, schedule, and report bodies
are compared. Telegram wall-clock prefixes and the power report timestamp
are normalized. No PRNG
checkpoint is saved or restored by the code in this slice.

Remaining #49 work includes independent fixtures for other interactions,
such as greenhouse and canister effects, arrivals and combat before planet
production, and phase-by-phase comparison of the other historical C
passes. Market settlement (#58), general ordering and durable RNG (#59),
and broader balance or parity changes remain separate.
