# Browser accounts and per-game membership

An account identifies a person across games. A membership authorizes that account to act as one existing governor in a particular initialized world. An approved account with zero memberships can sign in immediately. A request awaiting approval earns neither credential.

## Available in this slice

Both the private HTTPS listener and numeric-loopback browser adapter advertise one boolean at `GET /api/local/account-options`. The browser offers **Browser account** alongside **Race and governor** when enabled. A missing capability on older servers leaves race sign-in available. The pre-login response contains no account directory or membership data.

Only the private browser login accepts `POST /auth/account` with exactly `username` and `password`. It requires the browser origin, uses bcrypt and a dummy verifier for unknown names, caps request bodies at 4 KiB and bounds concurrent account verifications across both browser listeners. Existing listener and actor limits still apply. The account session expires in 15 minutes. Its bearer can read only `GET /api/local/account` on the same listener instance, which returns the stable account ID. A fresh password sign-in is necessary to obtain any gameplay grant.

On that same sign-in, the actor can resolve an optional membership for the current world. It checks the numerical player and governor, active governor slot, race and governor names, and current legacy credential revision. Dissolved, God, guest and reserved player-one identities are ineligible. Stale, missing or unavailable gameplay authority leaves the account signed in without gameplay. Successful resolution uses the existing browser gameplay read key, token lifetime and command admission. Only a fresh same-origin login opting into the console can receive the existing one-use, 30-second, listener-local ticket. Commands still execute as that governor under normal game permissions and maintenance rules. The public player and admin listeners do not accept account passwords or account tokens.

On success the UI enters the existing game when authorized. Otherwise it shows the account home. Leaving the page or signing out clears the UI session and closes the console. Like the existing browser login, client sign-out does not revoke an already copied bearer at the server. The existing Racegen editor uses a browser-local draft shared by users of that browser profile. Opening it leaves the signed-in page. There is no account-linked draft or registration submission in this release.

## Operator provisioning outside Git

Leave `GB_BROWSER_ACCOUNTS_FILE` unset to disable the feature. To enable it in a separately authorized environment, supply an operator-controlled regular JSON file readable by the engine, mode 0600, in a protected directory. Symlinks and group/other access are refused. Write the replacement privately and rename it atomically. An unreadable or invalid configured file stops startup. No file watcher or mutable account API is provided.

Use a stable, unique account ID and a unique case-sensitive username (1–64 ASCII letters, digits, underscores or hyphens). Create a **new** browser password, independent of race/governor credentials, up to 72 UTF-8 bytes. Generate its bcrypt verifier at cost 10 using a trusted interactive tool. For example, in a protected temporary directory, `umask 077` followed by `htpasswd -nBC 10 placeholder | cut -d: -f2- > account.hash` prompts for the password. Use only the verifier from this private file. Keep provisioning files and backups outside Git. Never supply passwords on a command line, paste tokens into online decoders, or copy the engine's credential hashes.

The minimum directory for one approved account has this shape. Replace the illustrative verifier before use.

```json
{"version":1,"accounts":[{"id":"pilot-17","username":"pilot","verifier":"<new bcrypt verifier>","memberships":[]}]}
```

For an existing membership, obtain the world identity from the established private `gbctl enroll-game-id` procedure. Confirm the intended ordinary player and active governor through a trusted operator channel. For `credential_revision`, use the `revision` claim of a freshly authenticated **race/governor** browser login to this trusted instance for those exact slots. Inspect it locally in memory and retain only the revision. The operator still verifies the proposed association separately. A revision supplied by a requester is not evidence of entitlement. The governor name must equal the stored name, including an empty name where applicable. A membership entry has these fields:

```json
{"game_id":"universe-<64 lowercase hex>","player":2,"race":"Example","governor":1,"governor_name":"Deputy","credential_revision":"<64 lowercase hex>"}
```

There can be at most one membership per account per world and one account per world/player/governor. A recreated world has a different initialization identity even with the same seed. A restored exact copy of a world retains its identity. Keep separate account directories for deployments that must not share authority.

Removing an account, removing a membership or rotating a verifier takes effect on the next engine start with that file. Editing the file alone has no immediate effect. Restart disconnects active consoles and invalidates all account self tokens, outstanding tickets and account-derived game grants, even if the previous file is restored later. Changes in live game authority, including credential revision, activity, names or privilege, also invalidate the affected account gameplay grant at the existing session checks. Reconfirm a changed membership before pinning a new revision. Ordinary race/governor credentials and their session policy remain independent.

## Later registration flow — design only

1. A future unauthenticated account-request endpoint can accept a request and return a uniform acknowledgement without revealing existing usernames. Store pending requests separately from approved principals. Define abuse controls, recovery, notification and who can approve before exposing it. A request or matching race name cannot authorize access to an existing race.
2. After approval, a person signs in to their independent account. Show games and registration windows by explicit world ID. The registration owner still needs to define who opens or closes a window, eligibility and whether a submitted design needs further approval. Recheck window and account eligibility on the server at submission.
3. Store a Racegen draft against the authenticated account ID and world ID. Reuse the existing server-side cost/validation rules. Never silently import a shared browser draft or infer a membership from a design. Drafts and pending submissions confer no command or player-read authority.
4. Pass an approved submission through a trusted operator service using the existing private enrollment contract, durable request ID and placement lookup. Keep the admin bearer off the browser and keep game credential preparation separate from account credentials. Record the confirmed placement before creating membership. Reconcile an ambiguous result by its stable request and world IDs. Never allocate a second race on a timeout. Existing players need a separately verified link; a similar name or a pending request is insufficient.
5. Durable account storage, audit, password recovery, window administration, linked draft/submission APIs and the membership activation workflow remain future work. The protected file is an interim provider for approved identities. No public account creation, automatic enrollment or privileged bootstrap is introduced.

The existing enrollment authority, retry and lookup contract is documented in [CR-07E](../testing/cr07e-enrollment-interfaces.md).
