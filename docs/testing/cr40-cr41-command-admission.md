# Player command resolution, authority and audiences

The [command matrix](../../go/internal/game/testdata/command-matrix.tsv) covers the 115 top-level spellings in the original C server and all 62 current Go handlers. Rows follow C source order. The first columns identify exact pre-dispatch matches or first-prefix matches, their lines in `source/GB_server.c`, and their C dispatcher conditions. The last column names the C handler. A dash in the Go columns means no executable player command. A race with God privilege cannot invoke an unported verb or a `gbctl` operation. Go-only names and shortcuts follow the C chain. Scope describes the Go operation. Individual hull, AP, ownership, location, confirmation and game-mode prerequisites still apply.

## Abbreviations

C compares the input with the start of the candidate, in source order, using `match` in `source/shlmisc.c`. The C columns assume a connected client. The shipped C configuration enables market, defense and voting and disables debug. C dispatch gates apply before trying the next verb. For example, C `sh` reaches `shout` for God and `ship` for an ordinary player. For historical `scrap` precedence assume a ship argument. In C, `who`, `help`, `quit` and God-only `emulate` receive separate exact checks.

Go resolves the case-folded **verb** once, before applying the caller's role. Arguments retain their case, including ship codes, paths and message text. Each canonical matrix row lists every accepted spelling. The last row lists every ambiguous input; other prefixes of the listed vocabulary are unknown. `TestCommandMatrix` checks 566 distinct inputs, the actual handler, and the role gates. Help and browser completion read the same dispatch catalog. The terminal CLI sends the original line.

| Input | Ordinary C handler selected | Go policy |
| --- | --- | --- |
| `c`, `m`, `o` | cs, map, orbit | Same explicit shortcuts |
| `s`, `b`, `u` | sell (market enabled), build, unload | Refuse as ambiguous under #125 |
| `sh`, `bl` | ship, block (God gets shout, bless) | Refuse for every role |
| `dis`, `diss` | disarm, dissolve | Refuse `dis`; `diss` still requires all dissolution gates and confirmation |
| `tech`, `tec`, `technology` | technology | Exact Go verb, ambiguous, exact classic spelling respectively |
| `dismount`, `unmount` | mount in dismount mode, no match | Both exact words select the existing unmount handler |

The two restored classic spellings are exact-only. They do not release additional prefixes. Other C modes with similar names can have different costs or effects (e.g. `undock` versus `launch`, and `report` versus Go `rst`). They have no implicit alias. C's apostrophe for broadcast and its role-emulation command have no Go player handler.

## Admission

| Boundary | Rule and witness |
| --- | --- |
| Session | The actor compares the authenticated player/governor, current role, expiry and credential revision. Dissolved races and inactive or out-of-count governors are refused, including for `who`. Normal HTTP login, WebSocket, private-browser deputy and revocation paths have disposable integration tests. |
| Mode | `who`, `help` and terminal `quit` are the paused-mode exceptions. Browser users sign out. Browser read tokens confer no player-console authority. |
| God | Only God may `shout`. Planet naming and the monitor toggle have target/option-specific God checks. God status alone does not grant another governor's identity or the operator interface. Invalid naming modes do not fall through to planet rename. |
| Guest | Refuse bombard, detonate, dissolve, dump, fire and transfer, including abbreviations. Market sell is refused. Bid permits listing or filtering but refuses an offer. C dispatches CEW and planetary defense independently of the Guest gate on fire; their own prerequisites apply. |
| Leader | Capital, declare and dump require governor 0. Dissolve additionally requires a non-Guest race, the feature enabled and an explicit confirmation argument. Permission does not depend on whether an object name resolves. |
| Ships and territory | Upgrade, factory design and ship rename require an owned living, active ship assigned to the issuing deputy. The leader may act for the race. Capture also requires authority in the target star (`source/capture.c`). The Go capture and enslave commands choose landed forces implicitly; only forces the issuer commands may contribute. |
| Compatibility exceptions | Specific numeric friendly dock, surface landing/launch, star-probe scrap and legacy exterior construction paths deliberately retain same-race eligibility. Construction writers retain their own admission and refusal order. Read access to a race ship's scope is separate from authority to issue orders to it. Do not globally change the ship selector. See [friendly docking](cr17c-friendly-star-dock.md), [surface landing](cr17c-shuttle-surface-landing.md), [surface launch](cr17c-shuttle-surface-launch.md) and [probe scrap](cr17c-star-probe-scrap.md). |

For unimplemented verbs the C gate column records the *dispatcher* condition. C handlers can impose further restrictions, for example leader-only invite/pledge, pay, give and motto. No Go role can execute those handlers. The [migration plan](../architecture/microservices-migration-plan.md) tracks gameplay ports separately.

## Message audiences

| Operation | Recipients |
| --- | --- |
| Announce | Other current, ungagged governors in the same inhabited star. A local God is exempt from the inhabitant check. Use a real star, planet or directly orbiting ship; missing or mismatched records supply no audience. Universe scope never becomes a global announcement. |
| Broadcast / shout | Broadcast reaches other current, ungagged governors. God shout also reaches gagged governors. Both echo to the sender. Player chat revalidates each production connection and excludes the sender's player/governor pair. |
| Who | Hide an invisible governor from other ordinary races; that governor's own race and God may see them. Inactive rows are omitted. Existing Go behavior still lists a visible God with its role. C omitted God connections even from God's own roster. |
| Send / telegram | An explicit number addresses one active governor. An invalid numeric addressee refuses before translation, notices or mail. An omitted governor addresses current governors of the target race. `*` addresses other races; `star` addresses other inhabitants of the named system. One bbolt transaction stores the body in every addressed inbox. Only after commit do current addressed sessions receive a best-effort notice to use `read`. Another governor being online cannot consume the copy. The engine's warning and turn-notice delivery rules remain separate. C's explicit governor mailbox is implemented in `source/name.c` and `source/teleg_send.c`. |

### Player telegram durability (#180)

A plain `send` or `telegram` uses the existing world telegram bucket, governor key, timestamp format, and read-and-clear command. Online and offline recipients each get one inbox copy per submission. `send *` is telegram mail; the separate `broadcast` chat command remains live. A disconnect, rejected live hint, or server restart before reading leaves the inbox copy available. The existing read operation clears the inbox before displaying its contents; this change covers sends, not acknowledgment of reads.

A confirmed write failure rolls back the entire audience and sequence allocation. No hint or sender success is sent, and a manual retry can safely submit the batch. If the commit outcome is uncertain, the existing durable-command fence blocks further durable commands on that store handle. The engine halts and skips the shutdown flush. There is no telegram hint or sender success. The sender must contact an operator and must not resend. The operator log event `telegram.commit` records the sender and the intended player/governor pairs without message text. Preserve the store and logs for reconciliation before restarting. Reopening clears the in-memory fence but does not establish whether the send committed. The text protocol cannot distinguish an intentional second message from a retry after a lost reply. The server never retries automatically. An empty inbox after someone has read it does not prove a previous send failed. Durable command IDs, replay receipts and exactly-once retry after uncertainty remain [#47](https://github.com/phreddrick/GB/issues/47). The pre-existing translation adjustment for a successful direct send remains separate from the inbox transaction.

## Review and closure

The historical unsafe single-letter dispatch, the six Guest refusals, authenticated actor admission and local/global chat split already have regressions from [#125](https://github.com/phreddrick/GB/pull/125). [#132](https://github.com/phreddrick/GB/pull/132) added catalog-driven help and [#138](https://github.com/phreddrick/GB/pull/138) added private browser help. The matrix tests resolution and top-level authority without executing all possible destructive operations. Disposable actor tests compare records, AP, messages and mode on representative refusals. The authenticated transport test uses an offline addressed deputy, an online leader, independent governor credentials and a recipient-side ordering barrier. The CLI test verifies the same ambiguous/Guest refusals and mixed-case text through the actual binary.

For [#69](https://github.com/phreddrick/GB/issues/69), acceptance of #125's refusal of ambiguous historical shortcuts is the policy decision. For [#53](https://github.com/phreddrick/GB/issues/53), review the specific same-race exceptions and the visible-God roster difference before claiming C-equivalent role behavior. Gameplay economics, offline turn notification policy and authorization of future command implementations have separate owners. Both items still need an independently reviewed implementation PR and passing required CI linked to the [tracker](https://github.com/phreddrick/GB/issues/72).
