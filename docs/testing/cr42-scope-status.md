# Command scope and AP status

The Go actor snapshots the authenticated governor's current directory after
welcome and after a dispatched command has finished. An update or
segment publishes only after the world commit, actor installation and
post-commit effects. A failed or uncertain turn publishes no new scope or AP.
The status is informational. It does not spend AP, save a directory, force a
turn, acknowledge a command or change any command's existing durability.

Universe scope uses the race's universe AP pool. A star or planet scope uses
the race's AP at that star. Ship scope uses the ship's current orbit, including
verified containment within the actor's visible ships. An invalid or
inaccessible location is unavailable. Scope is per governor. AP at the same
pool is shared among that race's governors. Reconnecting to the same actor
keeps its current directory. A server restart uses the existing saved home
scope. Other sessions can see newly shared AP on their next command or
post-commit turn snapshot.

Legacy commands can debit AP in memory before any turn or shutdown saves it.
`available_ap` reports the balance the actor would check now. `durable_ap`
reports the saved balance for the same pool. Either can be null when
unavailable. Equal balances describe the current pool only and do not certify
the durability of other command effects.

## WebSocket negotiation

Offer `gb.scope.v1` in `Sec-WebSocket-Protocol` on the existing authenticated
WebSocket. The terminal `gb-client` offers it automatically and can still use
a server that does not select it. A terminal connection that negotiates it
receives a separate ordinary text prompt. For example, it can display
`( [4; saved 5] /Sol/Earth )` while the debit is pending. A connection that
offers no supported subprotocol keeps its previous frame stream.

On the same-origin browser console socket, the usual one-time ticket is still
the first client frame. Binary server frames have these meanings.

| Frame | Purpose |
| --- | --- |
| Zero bytes | Existing readiness or command completion |
| Byte `1` followed by text | Existing asynchronous notice |
| Byte `2` followed by UTF-8 JSON | Scope status, only with `gb.scope.v1` negotiated |

A JSON snapshot has `boundary` (`welcome`, `command` or `turn`), `scope`
(`universe`, `star`, `planet`, `ship` or `unavailable`), display `path`,
`ap_pool` (`universe`, `star` or `unavailable`), `available_ap` and
`durable_ap`. Welcome text precedes its snapshot, followed by the existing
readiness marker. Command replies precede their snapshot. A command that was
never dispatched can complete without a snapshot. A turn snapshot can arrive
between other frames and must never complete a pending command. Every frame
uses the existing bounded, nonblocking outbound queue. Slow consumers retain
the existing disconnect policy.

The local browser adapter forwards only this recognized subprotocol. The signed-in console offers it and displays the latest command scope and available AP. It shows saved AP when it differs. If the upgrade fails before the ticket is sent, the browser can try once without the subprotocol.

`go test ./test/e2e -run '^TestScopeStatus'` exercises the real actor over
terminal and browser sockets on disposable state. It verifies a checked AP
debit, a legacy pending debit, zero-AP refusal, per-governor scope, per-race
AP, framing, reconnect, cold restart and a genuinely scheduled segment.
