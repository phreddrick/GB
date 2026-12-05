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

## Browser check

From `typescript/`, run `npm ci`, then `npx playwright install chromium` and `npm test`. To use an installed Chrome, run `CHROME_BIN=/usr/bin/google-chrome npm test` instead of installing Chromium. The test builds the Go executables, starts both components on loopback, checks valid and invalid designs and draft persistence, and verifies empty, serving and disconnected game states. It also checks Retry after malformed responses and recovery of stale draft selections. Home System cases cover independent player assets, rejected sign-in, read failures, empty views, retry, and session loss. Ports are selected dynamically. It removes its temporary database and binaries on exit.
