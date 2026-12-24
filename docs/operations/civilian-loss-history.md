# Finding civilian losses in a committed update (#183)

A full update now retains a private civilian-loss report in the world database. The existing CR-18 transaction commits it with the sector rows, schedule, RNG checkpoint and commit sequence. This also covers operator-triggered updates. Movement segments do not run these planet rules. Segments, shutdown commits and startup do not write or replay the report.

## Look up a planet

Search private engine JSON logs for the following fields. The turn number is the **completed update**; `commit_seq` also distinguishes it from later segment and shutdown commits. Use the existing turn-complete log at that sequence to distinguish scheduled and operator triggers. For example, with an operator-authorized log export:

```sh
jq -c 'select(.op == "civilian_loss" and .system_name == "Kornophoros" and .planet_name == "Bohr") | {turn, segment, commit_seq, loss}' engine.jsonl
```

The logs show the first 16 groups per update. A `civilian_loss.summary` line identifies the journal slot when there is more detail. Logs are best effort after confirmed commit. A process exit immediately after commit can leave the database report as the only evidence.

On a **private, consistent offline backup of the same world**, use the bbolt read-only CLI (`get`, tested with v1.3.10) and jq. For a known turn and zero-based system and planet numbers:

```sh
set -o pipefail
turn=123
star=5
planet=1
key=$(printf 'civilian-loss/v1/%03d' "$((turn % 336))")
bbolt get world-backup.db meta "$key" |
  jq -e --argjson t "$turn" --argjson s "$star" --argjson p "$planet" '
    if .turn != $t then error("requested turn is outside retained coverage")
    else {turn, segment, commit_seq, wall_time, omitted,
          groups: [.groups[]? | select(.star == $s and .planet == $p)]} end'
```

The numbers also appear as `loss.star` and `loss.planet` in the logs. If only the names are known, the backup's `stars` bucket holds the star's `number`, `name` and ordered `planet_names`. Player numbers are one-based; zero means that the observed sector had no owner to attribute. The journal has no HTTP route, player command, telegram or metric label. Handle its records and engine logs as private operator data.

## Interpreting a group

One group counts actual rule applications on a planet for a player and cause. Any civilian decrease counts, even one civilian, as does losing control without civilian deaths. Up to four examples per group preserve sector coordinates, population before/after the rule, whether the old owner lost control, and the rule value.

| Cause | What happened | Meaning of `rule_value` |
|---|---|---|
| `nova` | The nova rule reduced the sector's population or cleared it at stage 14. | Stage applied this update |
| `toxicity` | The environmental damage roll selected and wasted this sector. The configured toxicity threshold was exceeded. | Planet toxicity when selected |
| `insufficient_support` | Population exceeded local support and the starvation draw removed civilians. A surviving garrison can retain control. | Computed civilian support at that sector |
| `unknown` | A decrease or ownership clear was observed in production or sector cleanup without one of the above rules establishing its cause. | Unused |

These are gross changes at the rule, before later migration, recolonization or another hazard. Two rules can affect the same sector. A sector with civilians lost to starvation and surviving troops subsequently killed by toxicity has a civilian loss in the first group and a control loss in the second. Movement of colonists alone is not counted as deaths. This slice does not instrument bombardment, revolt, terraforming, ship/passenger losses or commands between turns. A quiet group or missing log line cannot rule those out. The history is prospective; it cannot establish the cause of a loss before deployment.

## Retention and completeness

Each of the latest 336 consecutive full updates occupies a single versioned slot in `meta`, about seven days at a 30-minute cadence. A quiet update writes an empty report so an old, busy update cannot masquerade as recent activity. Older releases have no coverage. Always verify the full turn number in the slot. Empty groups with zero omitted events mean no **instrumented** rule recorded a loss in that update.

The journal retains totals for the first 1,024 distinct groups, in the simulation's existing visit order. `events`, `civilians_lost` and `control_losses` are exact within each retained group, even after its sample list fills. Further groups contribute to the `omitted` totals without attribution. A nonzero omitted event count limits what can be concluded about a specific missing location. Disk usage depends on activity and bbolt page reuse; slot rollover bounds the history without shrinking the database file. Restoring or replacing a world restores or replaces its history with it.
