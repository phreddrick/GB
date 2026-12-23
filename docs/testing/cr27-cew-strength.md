# CR-27 · Confined energy weapon strength

The player command `cew #attacker #target` uses half the installed rating (integer division), after equipment, fuel, targeting, AP and governor checks and subject to crystal overload. In `source/fire.c` the rating is an unsigned byte promoted to an int. The largest rating, 255, gives strength 127 and costs 254 fuel if fired. The command still requires 255 fuel to attempt that shot.

In `source/shootblast.c`, `shoot_ship_to_ship` rejects nonpositive strength and targets beyond gun range, then multiplies strength by **one** CEW hit roll. Both the radiation and ordinary hull damage routines consume that raw hit count; armour can still stop penetration and the radiation dose still caps at 100. There is no independent shield check in this C or Go path. Multiplication by zero or one fits the existing int for every supported rating. Go now uses the same calculation at the same call site. Ordinary guns, retaliation, the CEW odds curve and the turn RNG are unchanged.

## Regression evidence

- `TestCEWCallSite` checks C-derived hit counts and doses, including strength 1, strengths above 1, maximum command strength, zero and maximum stored tuning, optimal distance, an in-range miss, and exact outer range versus one unit beyond it. At distance 330 and tuning 300 the truncated odds are 60%; rolls 60 and 61 give all 20 hits and no hits, respectively.
- `TestCEWHullAndArmor` checks hull damage with zero armour and a high random draw against armour in both damage modes. These are controlled C reference outcomes, not a claim of identical random streams. The existing golden CSVs independently check the C odds and hit indicator.
- `TestCEWDispatch` exercises ownership and governor checks, the mounted crystal, fuel and landed-target gates, the maximum odd rating, fuel spent, radiation and the AP charge.
- `TestCEWReportAfterSegmentAndReopen` exercises the real player command followed by a CR-18 segment, an orderly shutdown and a fresh actor opening the same bbolt store. It checks the commit sequence, AP balance and defender's durable combat report.

**Persistence boundary.** The existing fire command mutates ship records on the actor. The next segment and shutdown reload ship rows from storage. In the disposable strength-20 fixture, the actor had fuel 460 and target radiation 20 immediately after firing. After the segment and reopen the stored ship rows had fuel 500 and radiation 0, even though the AP debit and defender's 20-hit report persisted. Atomic fire command persistence is separate CR-11/CR-17 work. CR-27 corrects the hit calculation without claiming durable ship combat outcomes.
