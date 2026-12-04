# CR-26 planetary gun parity

[Issue #52](https://github.com/phreddrick/GB/issues/52) covers the planetary gun calculation. The original [`planet_guns` in C](../../source/shootblast.c#L634-L638) returns zero for negative input and otherwise takes the integer quotient by 1,000 capped at 20. Go's mobilization points are unsigned. The shared calculation caps the quotient before narrowing to the stored gun count.

The old Go helper divided by five and capped at 255. Before the fix, the existing Go golden suite reported 16 CR-26 divergences against 19 fixtures reproduced by compiling the unmodified C source. For example, 999 points gave 199 guns in Go and zero in C. At 1,000 the values were 200 and one. The new full-update and `bombard` tests also reproduced 180 guns at 900 points and 200 at 1,000 before correction.

## Reference and regression coverage

- The [C fixture generator](../../test/ctool/main.c) links the original function and retains the existing boundary rows at 999/1,000 and 19,999/20,000. It adds C's `INT_MAX`. [The fixture](../../test/golden/testdata/planet_guns.csv) records 20 guns there. A separate Go test covers the unsigned range through `MaxUint64`. Its 256,000-point case distinguishes capping before conversion to `uint8`.
- The actor's normal full-update path commits the recalculated count. The first cold reopen, before starting an actor, verifies zero and one gun at 900 and 1,000 points. The restarted actor dispatches `defend` with a request exceeding both the gun count and stockpile. It refuses at zero guns and debits exactly one ammunition at one gun.
- A seeded `bombard` command destroys one 100-point sector. Defensive ammunition is zero, and the fixture sets the damage rate so a single shot destroys only its targeted sector. The resulting 900/1,000 points and zero/one gun results are checked in the command's saved planet and at cold reopen, before a full update or shutdown flush can recalculate them.
- The two existing factory regressions straddle the same threshold on opposite sides of the production boundary. A new colony contributes to the final 1,000-point balance while guns still use the 900-point production sample. Late toxic sector loss leaves a 900-point final balance while guns still use the earlier 1,000 points. The last-sector-loss case is retained.
- The mutation gate uses the unresolved ground-attack morale divergence (GD-02) to verify changed XFAIL values, XPASS and invalid inventory cases in disposable overlays. This PR removes only the CR-26 expected failures. CEW strength and the other golden divergences remain in the inventory.

The calculator has the same callers as before. The full update still takes its gun input at the production boundary, and bombardment still uses the sum after damage. Existing saved gun counts refresh through those paths. Command authority, AP and ammunition rules, the store format and turn scheduling are outside this correction.

## Local verification

The C fixture comparison is `make -C test/ctool check` in a disposable export. In `go/`, use `go test -count=1 -run '^(TestGolden|TestCEWCallSite|TestPlanetGuns.*|TestPlanetFactoryBuildAfterRecolonization|TestPlanetFactoryBuildUpdateLostMobilization)$' ./internal/game`. Run the full inventory, race and golden mutation gates from the repository root using their scripts in `test/scripts/`.

The C fixture generator, golden mutation script and acknowledgment self-test are protected gate tooling. The acknowledgment self-test uses a synthetic expected-value fixture so retiring a real defect no longer breaks its checks. Publication needs the maintainer's `gate-change-reviewed` acknowledgment. Removing the resolved CR-26 allowances is a reduction.
