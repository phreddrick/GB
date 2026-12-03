# CR-15 deterministic turns and RNG checkpoints

[#59](https://github.com/phreddrick/GB/issues/59) restores C's order for the
fleet passes and makes a committed Go turn replayable. Equal starting
worlds, rules, time inputs and turn RNG checkpoints produce equal game
records on the same implementation. The portable comparison is
`Store.WorldDigest`; bbolt's page layout and live delivery timing are
outside that contract.

## Fleet order

Original C uses ascending ship IDs for mines and the mass/ownership
prepass. Movement visits speed bands 0 through 9 and ascending IDs
within each band, including non-planet missiles in that ship's visit.
Full-update ship maintenance then samples current survivors. Orbit
rebuild prepends in descending ID order, producing ascending chains.
The ABM pass and then the planet-missile pass each scan ascending IDs
before planet work. Full updates and segments retain their existing
guards and their position relative to #49, #56, #57 and #58.

The actor sorts the IDs from the authoritative turn load once. Each
pass reads the current ship and checks its live state and speed as
appropriate. Mine targets still use the saved spatial chains. The
rebuild publishes the new chains for late weapons and planet consumers.
Planet work can create ships after the fleet passes. They remain in the
world and applicable end-of-turn accounting and become eligible for
fleet passes on the next turn. Clearing independent fields and summing
integer victory inputs remain order-insensitive. Effect order inside a
pass follows its traversal; player, governor, star and planet visits
retain their existing numeric order and sector shuffles retain their
existing draw sites.

The C harness in the review evidence executes the original fleet loop
excerpts with tracing callbacks and the original `rand.c` helper. It
does not execute C combat formulas. Kaladron's pinned port corroborates
the ascending live-ID visits and separate late-weapon phases. Its
thread-local MT19937-64 and SQLite entity lifetime model were not
adopted. Exact C or Kaladron draw sequences are outside Go replay parity.

## Storage and upgrade behavior

- The Go actor owns a continuous ChaCha8 stream for full updates and
  movement segments. The transaction that writes the world, schedule,
  allocations and durable effects also stores the post-turn stream in
  `meta/commit` schema 2. The state format and SHA-256 checksum are
  validated on read. The commit outcome comparison and logical digest
  include the checkpoint. The checksum detects damage and provides no
  authentication against an actor able to rewrite the database.
- A new universe seeds this independent stream deterministically from
  its universe seed and writes the initial checkpoint in the universe
  transaction. A legacy v1 or pre-commit world derives the same starting
  state on each open from its saved universe seed, or from zero for a
  pre-universe-record store. The old random position is unrecoverable.
  Legacy startup leaves the format unchanged until a successful world
  commit. An orderly shutdown flush can write v2 while the engine is
  `SERVING` or durably `QUIESCED`, even if no full update or movement segment
  has run. Opening the legacy store while quiesced leaves its format unchanged
  until that flush.
- The format marker is written in the same transaction as the first v2
  checkpoint. After adoption, a missing, invalid, ambiguous or legacy
  replacement record fails closed. The same applies to a v2 schedule
  with counters ahead of its checkpoint. The existing overdue policy
  can reset the segment counter without drawing randomness.
- A known rollback restores the world, schedule and RNG from durable
  state. An uncertain commit keeps the existing HALT posture. It does
  not guess a seed, deliver staged effects or write a shutdown flush.
  Time inputs to new reports come from the engine clock. Comparisons
  using wall time must allow legitimate report and schedule differences.
- Keep a verified pre-upgrade recovery point compatible with the old image.
  In a disposable two-version test, a new engine started `QUIESCED` on a v1
  store and stopped without advancing either counter. The old engine then
  halted with `CORRUPT_STORE` on the v2 shutdown record. After v2 is written,
  reverting the digest requires a compatible restore under separate
  authorization. See [the deployment rollback safeguards](../operations/deploy.md#7-rollback-and-deletion-safeguards).
  No live migration was performed.

## Commands and boundaries

Between-turn gameplay draws use a separate actor-owned stream. This
preserves each command's draw sites while preventing command attempts
and failed commits from advancing the simulation stream. Its position
is process-local. A successful checked landing consumes its one
legacy crash draw before commit, and the checked store does not
resample it. Enrollment placement and staged-assault draws keep their
existing scoped contracts. Universe generation and session identifiers
also retain separate sources.

The continuous checkpoint implements this issue's restart guarantee.
Per-command durable RNG replay, per-turn derived streams from the
broader roadmap, cross-version outcome identity, and RetryTurn remain
outside this patch. It adds no ship recycling (#60) or command
ownership migration. Existing market settings are neither read from
nor changed in a live environment.

## Regression coverage

- `TestCR15TurnOrderAndColdContinuation` pins sparse mixed-speed IDs,
  changed map insertion order, multiple subprocesses, and an
  uninterrupted versus cold-restarted update–segment–update sequence.
- `TestCR15WeaponPassOrder` pins mine and missile report order and the
  first eligible ABM's ammunition debit. The #49 tests separately pin
  rebuild, arrival, weapons and production order.
- `TestCR15CrashCheckpoint` checks body, transaction-entry, open
  transaction and post-commit SIGKILL boundaries and an injected
  rollback. The first cold open sees a complete old or new state
  including the RNG digest, before another engine can restore the
  schedule. It retries or continues afterward. These tests do not
  simulate physical disk or fsync failure.
- `TestCR15CheckedCommandUsesIndependentStream` runs real checked land
  commands with successful and failed commits. The v2 decode/digest
  and legacy-startup controls separately exercise corrupt checkpoints,
  format marker loss, the seed transition and continuation.

- The legacy controls compare the restored stream with the saved universe
  seed and the zero-seed fallback. A v1 replacement in a v2 store is refused,
  and a valid checkpoint-only change during commit read-back is classified
  as unexpected. A ship-targeted missile can enter its trigger radius and
  detonate in the same movement visit, including during a segment.
