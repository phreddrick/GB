# Local Galactic Bloodshed clients

The species editor lives in `racegen/` and the game status and authenticated Home System screens live in `game/`. These are React + TypeScript entry points built by Vite. The build generates the browser TypeScript definitions and runtime response validators from the Go-owned [OpenAPI contract](../api/openapi/gb-v1.yaml). The adapter serves `GET /api/enroll/options` and `POST /api/enroll/cost` directly through the Go handlers. These routes exist only on the adapter. Drafts are saved per browser origin.

## Run locally

Use Node 22.12+ and the toolchain in `go/go.mod`. From the repository root, build the screens and start the loopback adapter.

```sh
(cd typescript && npm ci && npm run build)
cd go
go run ./cmd/gb-local-client -port 14173 -game-port 18180
```

Open [Species editor](http://127.0.0.1:14173/racegen/), [Game status](http://127.0.0.1:14173/game/) or [Home system](http://127.0.0.1:14173/game/home/). The adapter accepts the printed numeric loopback address. Use `-port` to change the browser port. The species editor works independently of the game server.

In a second terminal, from the repository root, start a game with a fresh disposable database. The Go process owns the turn schedule. The browser reads `GET /status` and `GET /readyz` from the adapter, which requests those same paths on the configured loopback player port. A readiness 503 carries the game’s probe state. A 502 indicates a connection, timeout, or response error.

```sh
cd go
world=$(mktemp -d)
go run ./cmd/makeuniv -db "$world/gb.db" -seed 4242 -s 3 -l 2 -m 2
GB_DB_PATH="$world/gb.db" GB_ADDR=127.0.0.1:18180 GB_ADMIN_ADDR='' \
  GB_JWT_SECRET="$(openssl rand -hex 48)" go run ./cmd/gb-server
```

Use **Refresh status** for a new snapshot. Stop the game with Ctrl-C and refresh to see the connection error. Stop the adapter with Ctrl-C. The disposable database is in `$world`.

## Home system

Sign in with an existing race name, governor number and the race and governor passwords. Select the legacy option for an existing single-password account. A newly generated universe starts without accounts. For a populated disposable game, use its existing credentials and set the adapter’s `-game-port` to its numeric loopback player port. The browser check below provisions two independent players through the existing private operator CLI for its temporary game. [Operator provisioning guide](../docs/testing/cr07e-enrollment-interfaces.md)

The adapter accepts JSON sign-in at `POST /auth/login` and bearer-authenticated reads at `GET /api/v1/me/home-system`. The game mounts the latter only when its player listener is explicitly bound to `127.0.0.1`. A read resolves the authenticated governor’s assigned, explored home star, explored planets and their own controlled sectors. The fleet contains live, owned, governor-authorized ships in stellar or explored planetary orbits. Governor zero can see all such ships of the race. A governor without a visible assignment gets an empty view. Refresh asks the actor for a new snapshot.

Passwords go only in the sign-in body. The page clears its password inputs on submit and keeps the returned bearer token in memory for this page visit. Sign out, reload, leaving the page or a rejected session clears local access. The adapter forwards only the fixed request paths, uses a fresh upstream header set and returns generic errors. Authentication uses loopback HTTP on the same trusted machine. Racegen draft storage is separate.

### Optional demo species picker

For a local demo, the operator can list already-enrolled display names when starting the adapter. From `go/`, with the same built assets and disposable game as above:

```sh
go run ./cmd/gb-local-client -port 14173 -game-port 18180 \
  -demo-species Antares -demo-species Vesper
```

The sign-in form offers those names and **Other race…** for typed entry. With no flags, sign-in uses the ordinary race name field. The adapter serves the configured labels from its same-origin, uncached `GET /api/local/sign-in-options` route. It neither discovers nor verifies accounts. Supply display names only. The existing sign-in checks the submitted credentials in both modes.

## Planet survey

In **Home system**, select an explored planet by name. The surface map shows controlled sectors with terrain colors and symbols identified in its legend. All unlisted coordinates use the same Unknown tile. X increases to the right and Y increases downward. Focus the map and use the arrow keys to scroll on narrow screens. The table lists the zero-based coordinates and terrain of each controlled sector. Planetary holdings show the signed-in race’s population, troops and resources for this planet. **Refresh** reads a new snapshot. **Back to home system** reloads the governor’s current assignment in the same in-memory session.

### Visibility and Phase 4 design

The Go text survey in `go/internal/game/commands_profile.go` requires exploration and reads holdings from the player’s planet-info slot. Its map also marks alien territory. The C text and client variants in `source/survey.c` and `source/map.c` can show other occupants, sector attributes and landed ships. The browser uses a narrower definition of a known sector: the caller’s race owns it at the instant of the read. The model records exploration per planet, with no per-sector exploration history. Foreign and unoccupied cells have the same representation. An explored planet with zero controlled sectors has an empty sector list.

`GET /api/v1/me/home-system/planets/{orbit}/survey` accepts only a one-based home orbit (1–10). The game actor revalidates the signed credential revision, serving mode, governor’s home and star authority, and race’s exploration of the star and planet together. Governor zero and delegated governors use the same home boundary. Sectors and stockpiles belong to the race, with delegated access gated by the current star assignment. Unknown and inaccessible orbits return the same 404. Revoked credentials return 401. A paused or unavailable game returns no survey. The client discards old results while loading, on failure and on sign-out.

This implements the planet-with-sectors read in the Phase 4c browser design. Go owns the projection and OpenAPI schema. The adapter uses fixed GET paths to the numeric loopback player listener. The response contains planet and star names, orbit, map dimensions, owned sector coordinates and terrain, and the caller’s three holdings. Ship data, identities of other owners and governors, and global totals stay outside the projection. The map uses local text and CSS. The command console uses the game’s separate player-command authorization. The broader mutable-read audit remains separate work. [Phase 4 migration plan](../docs/architecture/microservices-migration-plan.md)

## Universe and race profile

After signing in, open **Universe** to chart the systems explored by your race. Select a star on the map or use the **Selected system** list with the keyboard. X increases to the right and Y increases upward. The chart fits the explored coordinates and centers a lone system.

**Race profile** shows the signed-in race’s current standing and species attributes. Its emblem is generated from the player number and stays the same as statistics change. Moving between these views, Home and Survey keeps the console connection, scope and transcript.

The loopback browser adapter and private browser listener serve `GET /api/v1/me/universe` and `GET /api/v1/me/race-profile` with a browser read token. The actor rechecks the session and serving state before each read. Exploration is race-wide, including for delegated governors; the map exposes only names and coordinates of explored stars. The profile endpoint always selects the authenticated player.

## Command console

Build the adapter, engine and client from the same checkout. Start a disposable local game and the adapter as above, then sign in at `/game/home/` with an enrolled ordinary race and governor. In **Command console**, type `who` and press Enter or **Send**. The reply starts with the player and governor columns. Try `cs /`, open a planet in Survey and enter `survey`: the game reports that the current command scope must be a planet. The Home/Survey page selection and the game command scope are independent. Gameplay commands can change the disposable world.

The console shows the current command scope and the AP available in its pool. **Saved AP** appears when the stored balance differs or is unavailable. Changing the displayed page keeps the same command scope. Older servers can still serve replies without the scope display.

The console accepts one command at a time. Server replies keep their spacing and line order. Game notices appear separately, including while a command is pending. A screen reader announces new notices and each completed reply without moving focus. The transcript keeps the latest 65,536 UTF-16 code units of replies. The notice list keeps the eight most recent notices, each limited to the latest 8,192 units.

If the console is busy at sign-in, Home stays available. Wait 30 seconds and sign in again for a fresh ticket. If the connection drops while a command is outstanding, check game state before reissuing it. Leaving, reloading or signing out clears both replies and notices. God accounts retain their Home and Survey access.

For a self-contained check, run `CHROME_BIN=/usr/bin/google-chrome npm test` from `typescript/` after `npm ci`. The suite creates its own ordinary player, world and ephemeral loopback/HTTPS listeners.

## Browser check

From `typescript/`, run `npm ci`, then `npx playwright install chromium` and `npm test`. To use an installed Chrome, run `CHROME_BIN=/usr/bin/google-chrome npm test` instead of installing Chromium. The test builds the Go executables, starts both components on loopback, checks valid and invalid designs and draft persistence, and verifies empty, serving and disconnected game states. It also checks Retry after malformed responses and recovery of stale draft selections. Home System cases cover independent player assets, rejected sign-in, read failures, empty views, retry, and session loss. Ports are selected dynamically. It removes its temporary database and binaries on exit.

## Private dev hosting

The optional Kubernetes variant serves the same three pages on a dedicated HTTPS origin. Hosted sign-in supports typed entry and optional operator-configured labels. Its bearer token reads Home, Survey, Universe and Race profile. A fresh ordinary-player sign-in can also open the separate command console. The release archive, private ingress inputs and offline checks are documented in the [dev browser hosting guide](../docs/operations/dev-browser.md).
