# Browser accounts and per-game membership

An account identifies a person across games. A membership authorizes that account to act as one existing governor in a particular initialized world. An approved account with zero memberships can sign in immediately. A request awaiting approval earns neither credential.

## Available in this slice

Both the private HTTPS listener and numeric-loopback browser adapter advertise sign-in and optional request capabilities at `GET /api/local/account-options`. The browser offers **Browser account** alongside **Race and governor** when enabled. A missing capability on older servers leaves race sign-in available. The pre-login response contains no account directory or membership data.

Only the private browser login accepts `POST /auth/account` with exactly `username` and `password`. It requires the browser origin, uses bcrypt and a dummy verifier for unknown names, caps request bodies at 4 KiB and bounds concurrent account verifications across both browser listeners. Existing listener and actor limits still apply. The account session expires in 15 minutes. Its bearer can read the stable account ID at `GET /api/local/account` and manage the account’s registration on the same listener instance. A fresh login is required for a gameplay grant.

On that same sign-in, the actor can resolve an optional membership for the current world. It checks the numerical player and governor, active governor slot, race and governor names, and current legacy credential revision. Dissolved, God, guest and reserved player-one identities are ineligible. Stale, missing or unavailable gameplay authority leaves the account signed in without gameplay. Successful resolution uses the existing browser gameplay read key, token lifetime and command admission. Only a fresh same-origin login opting into the console can receive the existing one-use, 30-second, listener-local ticket. Commands still execute as that governor under normal game permissions and maintenance rules. The public player and admin listeners do not accept account passwords or account tokens.

On success the UI enters the existing game when authorized. Otherwise it shows the account home. Leaving the page or signing out clears the UI session and closes the console. Like the existing browser login, client sign-out does not revoke an already copied bearer at the server. The existing Racegen editor uses a browser-local draft shared by users of that browser profile. Opening it leaves the signed-in page. The durable account home has a separate server-saved editor for an approved new-race request.

## Operator provisioning outside Git

Leave both `GB_BROWSER_ACCOUNTS_FILE` and `GB_BROWSER_ACCOUNTS_DB` unset to disable browser accounts. The existing static file provider remains available without migration. To enable it in a separately authorized environment, supply an operator-controlled regular JSON file readable by the engine, mode 0600, in a protected directory. Symlinks and group/other access are refused. Write the replacement privately and rename it atomically. An unreadable or invalid configured file stops startup. The static provider has no file watcher or request API.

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

## Durable requests and decisions

Set `GB_BROWSER_ACCOUNTS_DB` to an absolute path for a **separate** bbolt file in a private directory accessible only to the server identity (0700). The server creates the file with mode 0600. Existing files must have the recognized schema. Supply the normal protected admin token and private admin listener. Both account providers cannot operate simultaneously. Changing provider requires a separately planned restart. The browser and terminal race/governor credential paths remain available. No per-player Kubernetes Secret or new public listener is required.

At **Game → Player sign-in → Request an account**, choose account only, an existing race/governor, or new race through Racegen. Use a new independent password (12–72 UTF-8 bytes). Save the receipt from the **first** request privately. Duplicate submissions receive an indistinguishable receipt and cannot change the existing request, password or target. Lost or non-matching receipts require private operator reconciliation. A pending or rejected user cannot sign in. Approval for a new race creates an account without gameplay privileges. Open the account home to design a race during registration.

Requests are origin-checked, size-limited and share the login bcrypt concurrency budget. Both listeners share a 12-attempt/minute request allowance. The store bounds lifetime requests at 65,536 including rejections. This is intended for the private browser or loopback deployment. Plan abuse controls and retention before opening a public intake.

### Private operator procedure

1. Set a private admin address and use the established `GBCTL_TOKEN_FILE` mechanism. Work in a private directory with `umask 077`. Run `gbctl accounts list`. Results are ordered by opaque ID, up to 50 rows. Use `gbctl accounts list LAST_ID` for the next page. Decisions through this CLI are recorded against the shared private-admin authority. Named browser decisions record the approving account ID.
2. Verify the applicant independently over your trusted channel and have **them supply** the original receipt. Match it to the row ID, requested username and exact target. When linking an existing race, separately adjudicate entitlement to that exact governor. Neither a matching name nor knowledge of a receipt proves entitlement. If the receipt differs, do not approve a similarly named request. Never request a game password.
3. In a protected regular 0600 file `claim.json`, copy the exact row's `id`, `username`, and `target`, and its exact `external` object when present. Add `"action":"approve"` or `"action":"reject"`. Run `gbctl accounts preview -f claim.json > reviewed.json`. For an existing governor, verify the returned world ID, player, race, governor number and name, and the actor-resolved credential revision. The actor must be serving and the governor active. Preview performs no grant.
4. Run `gbctl accounts decide -f reviewed.json` only after reviewing the entire decision. A confirmed reply includes the request ID, status, decision time and operator. If a reply is lost, list the request before retrying. The same decision is idempotent; a changed decision or stale reviewed authority fails. An occupied membership leaves the other request pending for an explicit rejection. The operator CLI never transports its credential through the browser.
5. The approved player signs in with **Browser account**. Approval and the membership become visible together after the account transaction commits. An actor-side authority change between the operator check and use cannot grant the replacement identity. Sign-in and each authorized command still validate the stored binding against the current world. Rejection releases the username for a new independent application and retains the original decision.

### Storage and recovery boundary

The account DB holds versioned requests, username reservations, pending bcrypt verifiers and approved accounts with optional world memberships. A decision, verifier transfer, membership and audit outcome share one bbolt transaction. The directory of approved principals is rebuilt from durable records at restart. Keep this file on separately managed persistent storage if users must survive deletion or restoration of a game's volume. Putting both files on one PVC couples their physical backup and restore even though transactions are separate.

Take a consistent protected backup of the account DB (for example a closed-file copy after an orderly stop) and record which world backup it accompanies. Never copy an open bbolt file as an ordinary live file. A standalone world restore can roll back governor authority while retaining a newer grant; the exact original world and governor revision can become valid again. Restoring accounts can resurrect an earlier approval or credential. Reconcile decisions and bindings before reopening access after either rollback. A new world initialization changes the world ID and requires new membership adjudication. Restart rotates the process epoch and invalidates existing account-derived sessions. Individual suspension, password reset, membership reassignment and account backup automation still require implementation; restrict use to operator-supervised review until these are available. No DB editing is part of this procedure.

## Subsequent implementation sequence

Add authenticated membership requests for already approved accounts and narrowly authorized revocation/recovery. Keep a stable account ID across worlds, one binding per account/world and one claimant per world/player/governor. Include concurrent claim and rollback tests.
### Optional private HTTPS identity provider

Set `GB_BROWSER_OIDC_FILE` only with `GB_BROWSER_ACCOUNTS_DB` and the private `-dev-browser` listener. In a protected directory, provide a regular private 0600 JSON file with exactly `issuer`, `client_id`, `client_secret` and `redirect_uri`. Register the exact callback `https://<GB_DEV_BROWSER_HOST>/auth/oidc/callback` with the provider. The provider must support HTTPS discovery, confidential-client HTTP Basic token authentication, the authorization-code flow, S256 PKCE and RS256 or ES256 ID tokens. Use a separate provider hostname. Keep provider configuration outside Git. The browser must be able to reach the authorization endpoint and the server must reach discovery, token and JWKS endpoints using trusted TLS. Before enabling it, ensure ingress and request tracing omit callback queries, cookies and token exchanges. A failed configured discovery prevents startup. With the setting absent existing sign-in choices continue to operate.

At **Request an account**, choose **Request with identity provider**. The provider proof reserves an exact issuer and subject; the account decision still determines account approval and any world membership. Include the row's exact `external` object when previewing and deciding provider requests. No email, display name or provider role contributes authority. Each account can hold one external identity. An existing approved player may choose **Link identity provider to my approved account**, enter the current independent account password and complete the provider login. The resulting link is durable and cannot overwrite another user's link. A user who signs up solely through the provider has no usable local password. Provider reassignment, unlinking and lost-provider recovery require future operator tooling.

The private HTTPS listener checks the origin and JSON media type on every POST. OIDC start and finish also require exactly one matching browser Origin and one JSON Content-Type at the handler. The provider callback remains a browser GET.

Login, link and account-request starts share a rolling one-minute budget of 10 attempts per validated client IP and 48 across the process. Clients behind the same address share its budget. The private listener supplies the address after validating the trusted proxy headers. Calls without that context share one fallback budget. A wrong link password counts. Excess starts receive HTTP 429 with `Retry-After: 60` before checking a password or allocating a flow. Refusals do not extend the window. Finishing an existing flow does not consume this budget. The existing account-request intake limit also applies to request mode.

The HTTPS listener keeps single-use authorization state for five minutes and one-time results for one minute. A host-only Secure, HttpOnly, SameSite=Lax cookie binds the callback to its initiating browser. The UI redeems a result on a same-origin POST and uses the normal listener-local account, gameplay and console-ticket issuance. Provider access and ID tokens stay off the browser and out of persistent storage. After an engine restart, start a new login. GB sign-out clears the GB session from the page; provider sign-out remains under the provider's control.

Library contracts: [go-oidc verification](https://pkg.go.dev/github.com/coreos/go-oidc/v3@v3.22.0/oidc) and [Go OAuth2 authorization code and PKCE](https://pkg.go.dev/golang.org/x/oauth2@v0.36.0).

The existing enrollment authority, retry and lookup contract is documented in [CR-07E](../testing/cr07e-enrollment-interfaces.md).


## Operator-controlled Racegen registration

The private admin listener accepts a bearer-authenticated POST to `/admin/v1/registration/window` with the current universe's exact `game` and boolean `open`. Windows start closed. The approved applicant signs in, saves a design on the account home and submits it for review. Drafts use revision checks. Submission freezes the design and validates it using the normal Racegen rules. Read `GET /admin/v1/registration/queue` privately. Pages contain up to 50 designs; use `?after=LAST_ACCOUNT_ID` to continue. Review the exact design, account, game, ID and revision. POST those four identifiers and `action` (approve or reject) to `/admin/v1/registration/decision`. Operators use the same protected bearer and private transport as other enrollment operations. The first approval requires an open window and a serving initialized world with a God already placed and an eligible homeworld. The applicant receives no placement authority. Rejection is final for that submission. If placement was refused (for example, a name was taken), the operator can reject the placing intent after the actor confirms that no placement exists and the world has no uncertainty guard. A confirmed world placement cannot be rejected.

Approval saves a placement intent and independent random terminal credential verifiers before invoking the engine's normal enrollment transaction. A confirmed placement is matched to the same request, world, ordinary player and credential revisions before the account gains its governor-zero membership. Sign in again to play. No terminal password is issued. Following interruption, re-read the queue and replay exactly the same placing decision; a recorded placement is reused. A conflict after independently restoring either database requires operator reconciliation. Never submit a replacement ID to recover a missing response.

## Named OIDC review of account and Racegen requests

A private operator can delegate these two decisions to an approved account-only
principal on the private HTTPS listener. The grant is stored in the independent
account database. Account names, email, provider groups and IdP administrator
rights confer no GB privileges. Local password sessions remain ordinary even on
a linked account with a grant.

1. Have the reviewer request **Account only** using **Request with identity
   provider**. Independently verify the receipt, actual provider principal and
   exact issuer/subject from the verified callback. Use the private operator
   preview and decision above. A pending, rejected, game-linked or Racegen
   applicant is ineligible for a grant.
2. In the existing protected operator environment, write a regular 0600
   principal file with exactly the following structure. Use the opaque approved
   account ID from the receipt and the verified external identity. The file
   contains identifiers only.

   ```json
   {"account":"APPROVED_ACCOUNT_ID","external":{"issuer":"https://issuer.example.invalid/application/o/example/","subject":"VERIFIED_STABLE_SUBJECT"}}
   ```

   ```sh
   gbctl accounts grant-approver -f principal.json
   gbctl accounts approver-status -f principal.json
   ```

3. Sign in anew with the provider. The account home offers **Review account
   requests** for account-only and new-race applicants, and **Review submitted
   race designs**. The design queue shows the applicant's account username,
   ID, world, revision and submitted profile. Match the applicant and receipt
   over a trusted channel before deciding. Only the private operator can view,
   approve or decline an existing-race assignment. Its preview and decision
   revalidate the binding for the exact game, race and governor. Registering
   a new race still takes two decisions, one to admit the account and one to
   place its design during an operator-opened registration window. Reviewers
   have no membership, personal draft, engine controls or window controls.
4. Withdraw delegation with `gbctl accounts revoke-approver -f principal.json`.
   Revocation invalidates review authority on existing sessions immediately.
   A placement intent already durably admitted can finish with its original
   attribution. If its reply was lost, inspect the private placement receipt
   and recover that intent through the existing operator replay. Regranting
   creates a new generation and requires a fresh provider sign-in for review.

**Decision and grant receipts.** Account decisions record `decided_by`. Named
decisions also record `grant_generation`. The private registration receipt
(`GET /admin/v1/registration/receipt?game=WORLD&account=ACCOUNT_ID`) preserves
the original approval and decline actors and their respective grant references.
Use `gbctl accounts approver-event -f event.json` with `{"account":"ACCOUNT_ID"}`
to inspect the latest grant, revoke or rebind. Add `"generation":"REFERENCE"`
to inspect a referenced transition or follow its predecessor. These events
identify private operator operations as `private-admin`; the shared private
bootstrap bearer cannot identify an individual operator.

**Replacing a verified identity.** The private operator independently checks
both the original account and the intended replacement. Revoke the current
grant first and retain its exact generation. Have the replacement principal
make a fresh **Account only** request through the provider with a distinct
unused request name and deliver its receipt privately. Leave this request
pending. Within 15 minutes of its callback, use
`gbctl accounts rebind-approver -f recovery.json` with this protected file:

```json
{"account":"ORIGINAL_ACCOUNT_ID","revocation":"EXACT_REVOCATION_GENERATION","previous":{"issuer":"OLD_ISSUER","subject":"VERIFIED_OLD_SUBJECT"},"replacement":{"issuer":"VERIFIED_ISSUER","subject":"VERIFIED_NEW_SUBJECT"},"receipt":"PENDING_RECEIPT_ID"}
```

This consumes the pending proof as a rejected request and records its receipt
in the rebind event. The original account keeps its identity, local password
if any, and zero memberships. All earlier account sessions lose access after
replacement. The replacement signs in to that same account as an ordinary
user. A separate operator grant and fresh sign-in are required for review.
Repeating a consumed proof cannot replace the identity again.

**Format and rollback gate.** Empty and populated production format-1 stores
stay at version 1 on open and ordinary use. The first successful grant creates
the history and current-grant buckets and records format 2 in the same bbolt
transaction. An aborted grant leaves the original format intact. A version-2
store requires both buckets. The shipped #188 binary rejects the marker on
open before serving. Its startup diagnostic is generic. An unshipped reviewer
preview that wrote reviewer metadata under format 1 is also refused by this
version and needs separate operator inspection.

For deployment record a writer-fenced, compatible world/account recovery pair
before granting. Operational recovery after a grant uses the same compatible
binary with OIDC disabled; local password and private operator access remain
available. Keep browsers fenced while reconciling restored grant history and
placement receipts. A data rollback to an earlier pair loses later writes and
can revive revoked grants. It requires explicit authorization and isolated
restore verification. Never edit a format marker to make a downgrade start.
