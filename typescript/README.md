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

Select an explored planet from Home or its Solar system. The map colors and symbols show each sector’s underlying terrain. An outline marks your race’s control, and number badges count visible landed ships. Click a sector or focus the map and use arrow keys to inspect its coordinates, control and ships. Expand the sector list to filter the accessible table by control or landings.

### Visibility

The game actor checks the browser credential, serving state and exploration before copying the map, race holdings and landings in one read. Exploration applies to the whole planet. Neutral and foreign cells both report `controlled: false`. Underlying terrain uses sector `Type`; temporary surface conditions do not change the fill. Landings require a living own ship, governor authorization, a matching planetary dock and in-bounds coordinates. The home-relative route also checks the governor’s home assignment. The original owned-sector `/survey` endpoint remains available to earlier clients.

## Universe and race profile

After signing in, open **Universe** to see the stars at their game coordinates. Dim dots mark unexplored stars. Click, tap, or activate a named dot with Enter or Space to inspect its name and coordinates. Left and right arrows move between named dots when one has focus. Every available star name appears on the chart. Labels keep their text size and try nearby positions again as you zoom. Blue diamonds mark explored systems without a settlement of your race. Gold ringed circles mark explored systems with at least one visible sector your race owns and populates with civilians. Ship crews and troops alone do not count. Both markers open the system by click or keyboard. The chart requests this distinction with `X-GB-Star-Settlements: 1`. Older servers show explored stars as hollow squares with settlement unknown; unexplored points without a supplied name remain anonymous. The selector also offers named unexplored stars for crowded maps. Inspecting one neither opens a system nor chooses a ship destination. The chart fits both groups, even before your race explores its first system. X increases to the right and Y increases upward. Zoom in around the selected system, then drag, swipe or focus the chart and use the arrow keys to pan. Select a system from the list to bring it into view. Fit map restores the full chart.

The chart also plots authorized ships in interstellar space at their current universe coordinates. Triangle markers and the accompanying list identify each ship. On the System diagram, a triangle and count beside an explored planet mark ships in its orbit. The list below identifies the ships and their planets. Survey groups landed and orbiting ships in one list and keeps landed markers on their sectors.

The browser opts into these ship projections with `X-GB-Map-Ships: 1` on chart, system and surface reads. Earlier clients keep their existing response shapes, and the browser accepts responses without the optional ship fields. The actor uses current location and governor authority. Foreign, dead, cloaked and carried ships are excluded. A destination order alone does not put a ship in interstellar space. When a submitted console command completes, the open map reads the actor again. Navigation and Refresh also load a current snapshot.

Select a ship from a triangle or fleet list to open **Ship navigation**. Choose an explored star or any planet in an explored system from the selector, or use **Pick destination on map** before activating its marker. Outside destination picking, explored markers open their system or Survey and unexplored planet markers show their name and type. Ship selection carries between Universe and System. **Review destination** and **Confirm destination** submit one order and preserve speed. For a stopped ship, review and confirm **Start at speed 1** separately with the same destination. Movement follows the engine’s normal movement segments and fuel rules.

System lists authorized ships currently in star orbit under **Ships in star orbit**. Select a scout there after arrival to review Survey or Stop. The system read requests `X-GB-Star-Orbit-Ships: 1` alongside `X-GB-Map-Ships: 1`.

For a selectable Space Probe, **Probe automation** shows its last confirmed mode from the map read. On the map where the probe was selected, review and confirm **Scout nearest star**, **Survey this system**, or **Stop automation**. Scout visits unexplored stars, starting with the nearest. Survey requires a probe already in the system and visits unexplored planets in compatibility order. The engine selects targets and discovers them during normal movement. Enabling a mode starts a stopped probe at speed 1 and preserves a moving probe’s speed. Use the ordinary launch or undock command first if needed. Setting a manual map destination turns off automation.

Probe controls require both the server and bundle to support them. The bundle requests the optional mode and availability fields with `X-GB-Probe-Orders: 1`; maps and manual orders work with the older projection. Newer bundles also request `X-GB-Probe-Fuel: 1` to see a return or fuel pause on authorized probes. Explore orders budget a return to an explored owned colony and reserve fuel for manual landing. A probe may wait for stellar AP or owned stock to recover. Normal landing defenses still apply. Loading planet fuel costs 1 stellar AP. After a deferred load, retry after the next persisted turn. Launch manually and reissue an exploration order after refueling. If a turn refreshes the selected ship’s instance or the ship leaves its selected location, refresh the map and select it again before placing another order.

The chart and System request `X-GB-Map-Orders: 1` alongside the ship projection. Only eligible ships include their current speed and a short-lived selection reference. If a turn reloads the ship or its number is reused, refresh and select it again. Without this field a ship is viewable only. Confirmed orders use the ordinary browser console, its single pending slot and server replies. The actor matches the exterior ship at its selected origin and resolves explored star IDs and one-based planet orbits at submission. Read tokens cannot submit orders.

The Solar system view requests `X-GB-System-Hazards: 1` with the authenticated system read. The actor reports the current stage for an explored star. The star advances at the start of each full update. At displayed stage 13, the next full update clears civilians, troops and control from occupied sectors. At displayed stage 14, that clearing has already happened. The next update advances to stage 15 and can halve surface civilian populations with random rounding. Ships can still take nova damage during stage 15. The following full update ends the nova before planet processing. On explored planets the panel also flags current toxicity above the configured damage threshold and, outside a nova, civilians in the caller’s own sectors above current support. These are snapshots, not casualty forecasts. A missing stage on an older server displays unknown status. A zero stage makes no claim about previous updates or other dangers.

Tab through the numbered orbit markers to inspect a planet. Click, tap, or press Enter or Space on an explored marker to open its Survey directly. Each marker’s tooltip and keyboard label identify the planet by name. Activating an unexplored marker shows its name and type within the system. Ring spacing is schematic. Explored planets follow their bearings. When numbered markers crowd together, a dot and line mark the original bearing. Each marker has a type icon. As on the Go terminal star map, a race can see planet names and types once it has explored the star. Dashed unexplored markers use schematic positions. Their actual positions, holdings, ships and surfaces stay hidden. The browser requests types with `X-GB-Orbit-Types: 1` on both the Home and system reads. The system read also requests names with `X-GB-Orbit-Names: 1`. Home shows the same icon beside each planet in **Explored planets**. Older clients receive the original orbit shape. Against older servers, an unexplored slot without name metadata remains inspectable by orbit number and unavailable in the destination picker. Its icon uses the type when available.

On the Universe chart, arrows show the assigned course of each visible interstellar ship. Select a ship to highlight its course with a thicker solid line, or read the destination in the ship list. Deep-space travel to a planet aims at its enclosing star; the label includes the planet name when explored. Scout and fuel-return lines follow the engine's assigned leg. Stopped ships, bearing-only travel and automation awaiting a target have no line. A followed ship must itself be visible to this governor. The optional `X-GB-Ship-Routes: 1` header adds waypoints to the map-ships read; older clients keep the existing response shape.

**Race profile** shows the signed-in race’s current standing and species attributes. Its emblem is generated from the player number and stays the same as statistics change.

The loopback browser adapter and private browser listener serve the numbered chart at `GET /api/v1/me/systems`, system and surface reads beneath it, and `GET /api/v1/me/race-profile` with a browser read token. The actor rechecks the session and serving state before each read. Exploration is race-wide, including for delegated governors. The numbered chart accepts `X-GB-Unexplored-Positions: 1` for coordinate pairs sorted by position. The browser also sends `X-GB-Unexplored-Names: 1` to inspect the names visible to the same race through `explore`. Omitting the positions header returns the original explored-only chart. Older servers can return anonymous points, which stay dim and inert. System detail and map-order destinations require star exploration. Surface reads and planet scope additionally require planet exploration. The profile endpoint always selects the authenticated player.

## Command console

Build the adapter, engine and client from the same checkout. Start a disposable local game and the adapter as above, then sign in at `/game/home/` with an enrolled ordinary race and governor. In **Command console**, type `who` and press Enter or **Send**. The reply starts with the player and governor columns. Try `cs /`, open an explored planet in Survey and enter `survey` to read that planet’s surface from the console. Gameplay commands can change the disposable world.

Press **Up** or **Ctrl+P** in the command input to recall an older command and **Down** to move forward. Going past the newest entry restores your draft. Editing a recalled command starts a new draft. When suggestions are open, the arrow keys select suggestions. Recalling a command fills the input for review before submission. The last 50 commands submitted from this input stay in memory for the signed-in session and go away on sign-out, reload or account change.

The console shows the current command scope and the AP available in its pool. **Saved AP** appears when the stored balance differs or is unavailable. Older servers can still serve replies without the scope display.

Opening an explored Solar system or Planet Survey sets the signed-in console’s scope to the displayed star or planet after the map loads. Planet entry uses the exact system ID and one-based orbit, including from Home. Send becomes available when the server finishes the scope change. A manual `cs #N` stays in effect across map refreshes. Back to solar system sets star scope again. Home, Universe, Race profile and destination picking preserve the current scope. The connection, draft and transcript stay with the session. An older server can refuse the exact scope command; check the readout and use manual `cs` if needed.

Use **Help** to browse the available command index and select a topic. Usage, aliases, examples and local notes come from the game’s help catalog. Opening Help reads the catalog independently of the command socket. Esc or Close returns focus to Help. Use **Sign out** to leave the web session.

The console accepts one command at a time. Server replies keep their spacing and line order. Game notices appear separately, including while a command is pending. A screen reader announces new notices and each completed reply without moving focus. The transcript keeps the latest 65,536 UTF-16 code units of replies. The notice list keeps the eight most recent notices, each limited to the latest 8,192 units.

If the console is busy at sign-in, Home stays available. Wait 30 seconds and sign in again for a fresh ticket. If the connection drops while a command is outstanding, check game state before reissuing it. Leaving, reloading or signing out clears both replies and notices. God accounts retain their Home and Survey access.

For a self-contained check, run `CHROME_BIN=/usr/bin/google-chrome npm test` from `typescript/` after `npm ci`. The suite creates its own ordinary player, world and ephemeral loopback/HTTPS listeners.

## Browser check

From `typescript/`, run `npm ci`, then `npx playwright install chromium` and `npm test`. To use an installed Chrome, run `CHROME_BIN=/usr/bin/google-chrome npm test` instead of installing Chromium. The test builds the Go executables, starts both components on loopback, checks valid and invalid designs and draft persistence, and verifies empty, serving and disconnected game states. It also checks Retry after malformed responses and recovery of stale draft selections. Home System cases cover independent player assets, rejected sign-in, read failures, empty views, retry, and session loss. Ports are selected dynamically. It removes its temporary database and binaries on exit.

## Private dev hosting

The optional Kubernetes variant serves the same three pages on a dedicated HTTPS origin. Hosted sign-in supports typed entry and optional operator-configured labels. Its bearer token reads Home, Survey, Universe and Race profile. A fresh ordinary-player sign-in can also open the separate command console. The release archive, private ingress inputs and offline checks are documented in the [dev browser hosting guide](../docs/operations/dev-browser.md).
