# Web console completion

Press Tab or Ctrl+Space in the command input, or choose Complete. A single match
fills the token at the caret. For a list, use Up/Down and Enter, or click or tap
a choice. Escape closes the list. When a list, hint or loading state is
displayed, Tab moves to the next control. Shift+Tab always moves backward.
Completion never submits commands. The existing Send button and Enter outside
the completion list retain their console behavior.

[The coverage table](../../go/internal/game/completion-grammar.json) lists
every canonical Go verb. Each string gives one positional form. An empty array
means there are no suggested arguments. A trailing asterisk on a slot makes it
repeatable. Literal words and punctuation match verified handler forms. Slots
provide known enums, actor-authorized candidates or a hint for manual input.
The actor's catalog supplies verb names, exact aliases, unambiguous abbreviated
spellings for argument lookup, and role and feature restrictions. The Go
catalog test requires an explicit table entry for every verb, including the
excluded browser verbs quit, shout and zoom. The browser imports that same
file, which is also present in the Go-only source copy used by the golden
mutation gate.

The table includes multi-token forms such as build queries and counts,
diplomatic stances and recipients, ship order subcommands and arguments,
factory design characteristics, route orders, and telegram addressing.
Coordinates, amounts, market lot identifiers, enemy target numbers and
governor numbers are manual fields. This keeps other players' private ships and
governors out of the response. Use the normal game reports for identifiers the
command exposes. Free-form names and messages have hints only. The dissolution
confirmation is typed deliberately. No whole-fleet wildcard is suggested for
ship commands. Players can still enter supported manual forms and abbreviations.

The same authenticated browser read route is used on numeric loopback and the
private HTTPS listener. The request has no draft text, user-selected identity,
query or body. The actor checks the current credential revision, role and
serving mode. It returns bounded candidate groups with known stars and
explored planet paths checked against actual location parsing. Ship suggestions
come from the issuing governor's authorized ships on the current scope's
chain, with extra filters for recognizable ship roles. Race candidates mirror
identities exposed by profile, without governor rosters or presence
information. Object, AP, resources, range and other execution-time
prerequisites are still checked by the original player handlers.

Each entity group is capped at 64 entries and the input list displays at most
20 matches. For large scopes, the client indicates omissions and the player
can enter a known value manually. The client rejects stale responses after
editing, changing scope, or leaving the session. Neither the request nor its
result adds WebSocket frames or changes AP, transcript, or persisted state.
Older servers without the completion endpoint still accept manual console
commands.
