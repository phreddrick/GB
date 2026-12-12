# CR-17C #44: one durable planet-built factory

The autoload-OFF construction transaction merged in [PR #86](https://github.com/phreddrick/GB/pull/86).
The local autoload-ON extension is pending independent review against
`e5215611ba2dc7f35e031b789b0a4ec209132eca` (PR #91 merge).
Tracking: #44, #50, parent #38 remain open. No live operation or schema change.

## Exact scope and compatibility

One ordinary non-God planet-scope `build F x,y`, with either autoload setting and one
effective build. Existing Go first-character type selection, `fmt.Sscanf`
coordinate behavior, ignored trailing arguments, and effective-count parsing
are preserved. Omitted count, explicit 1, nonpositive or invalid counts yielding
the legacy default 1 enter staging. C rejects nonpositive counts; this unit
does not silently change the existing Go behavior. Factory design, resource
cost truncation, mass/size, location, damage 75, inactive factory repair rules,
class and all initialization notices match the legacy path.
There is **zero AP cost**: C build ignores its AP argument; Go also has no
AP check/debit. The complete star (including AP) is an immutable witness.

A positive count greater than one repeats the single-factory transaction, including admission and allocation, for each factory. A refusal stops construction and any completed prefix remains durable.

God builds, every other type (including
special types), ship-scope factory production, upgrades, make/mod and commodities
are outside this planet-factory handler. A separate transaction covers
[one Carrier built by a cargo ship](cr17c-cargo-carrier-construction.md).
Another bounded transaction covers [one probe built inside a Carrier](cr17c-carrier-probe-construction.md).
Other cargo-ship and Carrier builds remain on legacy handlers. They retain existing CR-17
risks; this PR does not make all factory construction or all build transactional.
No prefix of an eligible one-build command passes through the old writer.

## Planet autoload

The factory costs 23 resources and has room for 20 civilians and zero fuel.
Autoload OFF leaves the factory empty. With the acting governor's toggle ON,
the factory takes the lesser of 20 and the civilians in the build sector. Its
mass increases by that number times the authenticated race's mass. The final
notice reports the actual crew. No troops or fuel move.

The loading amount, factory design and notice follow `source/build.c`
(`autoload_at_planet` and `initialize_new_ship`). The extension uses the
checked civilian accounting from #41A: the sector, owning player's planet
total and global planet total all lose the crew placed aboard. If civilians
and troops are both exhausted, the sector becomes neutral and the player
loses one owned sector and its mobilization points. Troops remaining in the
sector preserve ownership and mobilization.

Before autoload spends civilians, the planner compares the planet civilian total
and the builder’s civilian, owned-sector and mobilization totals with the sectors.
A settled mismatch refuses the command and leaves the engine SERVING, including
when the recorded balances would allow the debit. The factory consumes no ship
ID or resources and produces no build notices. Autoload OFF does not spend
population and keeps the existing balances. Other players’ summaries and troop
totals are outside this civilian check.

Two ordinary sources are homeworld placement (the capital starts populated
before the player’s civilian total is recounted) and scrapping a crewed ship
on an owned sector (sector and global population increase without the player
total). A movement segment can persist the discrepancy. A player can retry
after a full update if the balances then agree. Actor/store differences at
admission retain the separate pending-state refusal. Malformed structure,
invalid mass and late persisted changes still follow the HALT safeguards.

A full update now records each owner’s mobilization balance in the final sector
recount, alongside population and ownership. Previously the stored balance came
from sectors visited by production. Migration into an already-visited sector can
add land with retained mobilization; environmental damage can remove land after
production. The two passes legitimately see different sectors. Combat readiness
and guns still use the original report calculation from `source/doplanet.c`.
The intentional change is to the persisted `MobPoints` used by ownership debits.
Movement segments do not recount planet interiors. Existing discrepancies still
take the documented refusal path until the relevant balances agree.

On the PR #91 baseline, real `toggle autoload` then `build F 0,0` produced
a durable seven-person factory from a seven-civilian sector. Its stored planet
still had all seven civilians, the original ship-list head and 10,000 resources.
The actor had 9,977 resources and a neutral sector, but still counted the
seven civilians in both totals. Append and freed-ID reuse exhibited the split.

## Original defect and evidence

The read-only audit is preserved at
`/tmp/gb-construction-audit-20261118T043000Z/ASSESSMENT.md` and its SHA256SUMS.
Real actor dispatch showed child persistence before planet resource/link saves,
and a consumed free ID after child-save refusal. Scheduled segments could
discard the unsaved child while persisting its resource cost. Ship-builder
resource/complement and hangar loss are separately confirmed, excluded defects.
The audit's six SIGKILL cases establish split-record crash windows, not torn
bbolt transactions. Its evidence is not overwritten or treated as acceptance.

This implementation's atomic dispatch test is also run with read-only Go
overlays: restoring only baseline `build.go` or omitting only the transaction's
planet write must fail for premature success/incomplete persistent records.
Intentional defects remain external negative-control files, never source edits.

## Closed transaction and ownership

`commandrules.PlanPlanetFactory` is pure and reconstructs the entire permitted
factory and planet proposal. It validates authority, non-God planet scope,
star/planet identity, slaving, governor assignment, owned populated nonwasted
sector, checked size/mass/cost/coordinate widths and the complete planet-root
chain. Dead ships awaiting cleanup are permitted immutable witnesses. Stale
destination-order fields are not used to establish actual orbital location.
The result owns its sector slice; no actor mutation occurs during planning.

`db.PlanetFactoryBuild` / `CommitPlanetFactory` can write only:

1. The absent/new factory record, with its exact validated ID and fields.
2. The complete planet, including the caller’s resource debit and ship-list head.
   Autoload also writes the build sector and the related population and ownership totals.
3. The exact consumed free-list entry, if allocation reuses a free ID.

Race, star/AP and every existing planet-root ship are full immutable persisted
preimages. Actor directory and authenticated player/governor context remain
actor-owned; storage independently checks the supplied exact scope and race
authority. Config coefficients are trusted immutable server inputs, as in the
existing cargo contracts. Race, AP, other sectors, schedule, CR-18 records, news,
telegrams, enrollment records and allocator sequence are preserved. Autoload
checks the relevant stored totals against a sector recount and writes only the
approved deltas. It never repairs a discrepancy.

The read-only allocator ticket uses construction-specific validation in
`db/factory_build_alloc.go`: free-list sequence/content digest, widths/duplicates,
candidate absence, append-overflow and contradictory structural references.
Construction does not reuse CR-07's more restrictive reference policy. Inside the **same** bbolt Update,
all world preimages are compared and the allocator ticket is recalculated and
compared before any writes. Append IDs are not separately reserved; free IDs
are not popped until this transaction. Sequence metadata is preserved. The
transaction cannot overwrite an existing record or lose a free ID on abort.
Enrollment's closed contract and CR-18 commit-kind set are unchanged.

Structural references reserving an absent ID are ship `NextShip`/`Ships`,
universe/star/planet chain heads, race government-ship identities, existing
enrollment placement government-ship identities, and `DestShipNo` when
`WhatOrbits == LevelShip` (the actual containing parent). Dead records awaiting
cleanup still participate. Record keys, identities and decoding are checked.
`Protect.Ship` (on or off), `Target`, `Special.AimedAt.ShipNo`,
`Special.Transport.Target`, and other `DestShipNo` values are advisory orders,
not allocations or identity reservations. Those fields remain part of complete
preimages for any participating ship; this distinction does not weaken CAS.
No enrollment validator or general allocator implementation is changed.

The bounded path deliberately refuses dissolved races and inactive governors
before proposal installation or persistence. This is explicit authorization for
this slice, including direct actor-dispatch callers; it is not a claim that all
legacy build handlers enforce the same rule. Permanent tests cover both refusals.

The actor uses the existing private commandWorkspace for immutable preimages,
planet proposals and bounded effect buffering. The new factory is a private
new object, not a borrowed actor ship. After confirmed commit it installs the
planet into its existing address and adds the new ship identity with no callback
between those installations. Existing ship addresses are preserved. Only then
are the original registry notices released; absent listeners retain the legacy
best-effort behavior. There are no durable external messages in this operation.

## Pending legacy state versus failures

Read-only admission validates both actor and stored topology. Otherwise valid
race/AP/planet/ship differences, compatible partial ship-list saves and supported
actor-only record evidence defer with a manual retry-after-next-persisted-turn
hint, no writes, no success and no HALT. An actor-occupied allocation candidate
also defers rather than overwriting it. This is not repair or proof of the old
writer's intention, and an unsaved legacy construction is not promised retention
through a later turn. Missing/decoding failures, malformed links, cycles and
contradictory freed records retain conservative safety handling. Late changes
after admission are still strict transactional CAS failures, not deferrals.

The operation shares the command mutex, CR-18 write fence, durable-maintenance
refusal, outcome/error types and store-handle uncertainty guard. Confirmed abort
installs nothing and follows existing conservative HALT/no-shutdown-flush policy.
Confirmed commit with reporting failure remains committed and installed where
installation completed; a failed install HALTs without stale flushing. An
uncertain commit installs no unverified proposal and HALTs. Readback is only
diagnostic visibility, not proof of fsync. No retry, deduplication, exactly-once
delivery, new command ID, outbox or automatic recovery is introduced.

## Tests and validation record

Permanent tests exercise actual dispatch, append and free reuse, complete
snapshot comparisons (including allocator sequence and unrelated records),
legacy parameter/message parity, zero AP, effective-count/coordinate grammar,
authority/refusals, unsupported classification, pure bounds/ownership, stale
preimages and late allocator/world writers, same-ticket concurrency, abort/error/
panic boundaries, uncertainty/readback failure, installation/delivery failure,
real legacy fuel-load deferral, maintenance/fencing, scheduled segment/update,
shutdown/restart, and stable actor object addresses.

The autoload-ON regressions cover partial and capped crews, last civilians with
and without troops, governor-specific toggles, stored toggle and sector changes
after admission, and rollback or HALT without stale flushing. Dispatch tests
cover both toggles at a newly enrolled capital, scrap followed by a scheduled
segment, manual retry after the full update, and agreed overcounts and
undercounts across all four balances. A direct storage test attempts a build
with matching preimages and a forged, arithmetically affordable debit.
A deterministic full update visits a colony source last, allowing real migration
in any direction into an already-visited 60-point sector. Only the source
produces. The update persists 120 owned points; an autoload build on the new
colony leaves 60. The crewed factory and complete planet survive restart.
Environmental-loss tests cover losing one of two sectors and losing the last
sector after production. Scheduled segment, full update and restart checks verify a reachable crewed factory and sector totals.

There are **40 real SIGKILL scenarios**: each toggle setting, append and free allocation across
before admission, preimage checking, validated proposal, ship write, planet write,
allocator pop, precommit, confirmed postcommit, preinstallation and installed
before effect release. Full logical database snapshots require complete old or
new records, including auxiliary metadata/free-list sequence. Child stderr is
bounded/drained and race reports fail tests. Reopened worlds are checked through
segment/update. These are disposable process crashes, not physical disk-failure
or live Longhorn acceptance. Earlier crash tests remain unchanged.

Local toolchain: Go 1.27.4, GOTOOLCHAIN=local; default 600-second package timeout
unchanged. Validation is recorded under
`/tmp/gb-planet-factory-build-validation-20261118T045600Z/` with final-source
hashes, commands, outputs, initial failures, reruns, complete patch and SHA256SUMS.
The initial sandbox run could not download tools/bind localhost; the initial
permitted lint run found six new findings, corrected with explicit bounds and
safe test I/O/close handling without suppressions or baseline changes. Earlier
runs were stopped only within this task's owned runner trees before final-source
validation. Final results are recorded separately; no earlier pass is substituted.

The original completed local results are preserved below. Claude subsequently
reviewed atomicity and reported blocking finding F-1; the correction and new
evidence are recorded separately below. Final independent re-review is pending;
this document does not claim approval of the corrected source. No acknowledgments are currently indicated:
protected tooling, defect allowances and lint baseline are unchanged. Hosted
container/security/kind acceptance is not executed in this local-only task.


## Completed local results (independent review pending)

- focused-race: 177 pass nodes, 0 skips; game 41.369s; all 20 new SIGKILL cases passed.
- normal: 5480 pass nodes, 2 skips; game 46.181s; all 20 new SIGKILL cases passed.
- race: 5480 pass nodes, 2 skips; game 488.647s; all 20 new SIGKILL cases passed.
- long-rerun: 5482 pass nodes, 0 skips; game 419.653s; all 20 new SIGKILL cases passed.
- All 18 scripted gates and separate full inventory reconciliation passed. Lint 1000 matched/0 new/0 stale. All 15 golden mutations passed; strict govulncheck reports zero affected vulnerabilities (unreachable module advisories remain reported). No timeout, baseline or gate changes.
- The first complete long run failed the unchanged opt-in `TestGB104RealEngineLongTurnKeepsHealthyClient` assertion about collected logs (game package passed). That test uses a one-second delay and an immediate asynchronously collected log check. The original failure lacks diagnostic logs to distinguish admission delay from log-collection timing; no exact root cause or test fix is claimed. Three isolated repetitions with a logging-only overlay retaining the assertion passed; the fresh unchanged full long run passed. All failed/interrupted output is preserved.
- Standalone ShellCheck was unavailable; actionlint/workflow policy/helper tests passed. Hosted Docker/Trivy/Syft/kind/CI were not run or dispatched.
- Local results do not establish hosted timing reliability. Original race game 488.647s left 111.353s below the unchanged 600s limit while other gates also ran.
- Independent review is pending. No staging, commit, push or live operation occurred. Complete source/output hashes and initial failures are retained in the validation ledger and external evidence.

## Claude F-1: advisory orders caused global construction deferral

The owner supplied Claude's independent real-dispatch reproduction: cruiser #79
protects absent #80, then `protect 0` clears only the On flag; `Protect.Ship=80`
persists. The original implementation reused `enrollmentShipTx` and rejected
the next append ID indefinitely, including after segment boundaries, whereas
the legacy build produces #80. Claude approved atomicity but required this
correction. That review is not final acceptance of the revised implementation.

Verified semantics: `commands_order.go`'s protect branch and C `source/order.c`
leave the old target when protection is disabled. Navigation to an existing
ship records `DestShipNo`; changing destination scope does not clear it.
`turn.go`'s orbital-chain reconstruction uses that field as a parent only for
`LevelShip`. Thus simply ignoring all `DestShipNo` references would be unsafe.

New real-dispatch regressions exercise both owners, append and free-ID reuse,
active/cleared protection, active/cleared navigation, immediately and after
three segment invocations (the final invocation may be skipped by the existing
segments-per-update limit). Navigation requires a real live target; creation
and retirement of that target are explicitly fixture setup, not a claimed
real-command destruction reproduction. Orders and final `build F 0,0` all use
actual actor dispatch. All 32 cases failed for construction deferral against
the pre-fix implementation and passed after correction. Full actor/store
agreement and preservation of the advisory ship are asserted.

Direct storage tests additionally cover Target/aim/transporter advisory fields,
retained landed destination fields, unchanged enrollment rejection, structural
conflicts before admission and during transaction admission, malformed records,
and late advisory mutations of a participating immutable witness. They exercise
both append and reuse. No existing failure assertion, baseline or gate is weakened.

Historical evidence remains unchanged at the original path above. New source,
commands, failures, outputs and the complete review patch are under
`/tmp/gb-planet-factory-build-f1-20261119T005000Z/`. The initial new storage-test
compile failure used an incorrect private placement-prefix constant; it was
corrected to the existing constant and the failed output is retained. Final
revision results and source hashes are in
`evidence/cr17c-planet-factory-build-f1-validation.json` and that directory's
validation ledger. Final Claude re-review remains required.

## F-1 corrected-source local results (Claude re-review pending)

- focused-race: 271 pass nodes, 0 skips; game 60.460s; all 20 construction SIGKILL cases passed.
- normal: 5574 pass nodes, 2 skips; game 46.904s; all 20 construction SIGKILL cases passed.
- race: 5574 pass nodes, 2 skips; game 519.367s; all 20 construction SIGKILL cases passed.
- New advisory matrix: 32 real-dispatch cases covering both players, append/reuse, protection and navigation, before/after segment invocations. Navigation targets are created/retired by explicitly labeled fixture setup; the orders and construction use real dispatch. All 32 failed before the correction.
- Direct storage tests cover eight advisory families for append/reuse, eight structural reference families both at admission and as late writers, malformed records, unchanged enrollment rejection, and complete witness CAS even when only an advisory field changes. Existing allocation concurrency, free-list ABA, rollback and uncertainty tests remain.
- Causal negative control: restoring only the original factory allocation helper with a read-only Go overlay compiles and fails all 32 advisory cases for the intended deferral assertion. No intentional defect remains in the worktree.
- All 18 unchanged gates plus inventory reconciliation passed on the corrected source (final build/format/vet/lint rechecks recorded after the fixture-only lint fix). Lint: 1000 matched, 0 new, 0 stale; all 15 golden mutations passed; strict govulncheck passed. Initial compile/lint failures and the superseded interrupted runner are retained. No baseline, policy, timeout or assertion changes.
- Full race game runtime 519.367s, leaving 80.633s below the unchanged 600-second limit. This local measurement does not prove hosted timing reliability.
- Full opt-in long suite was not repeated for this allocation-only revision; its prior pass and unresolved historical WebSocket timing failure remain historical evidence, not fresh validation. Standalone ShellCheck and hosted container/CI checks remain unexecuted locally.
- New evidence: `/tmp/gb-planet-factory-build-f1-20261119T005000Z/`, including complete updated patch, F-1-only delta, source/output hashes, commands, statuses, retained failures and SHA256SUMS. Repository ledger: `docs/testing/evidence/cr17c-planet-factory-build-f1-validation.json`.
- No staging, commit, push or live operation. Claude final re-review is pending; no acknowledgment label is indicated because protected tooling, lint baseline and defect allowances are unchanged.
