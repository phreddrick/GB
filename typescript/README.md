# Local Galactic Bloodshed clients

The species editor lives in `racegen/` and the game status screen in `game/`. Both are React + TypeScript entry points built by Vite. The build generates the enrollment TypeScript definitions and runtime response validators from the Go-owned [OpenAPI contract](../api/openapi/gb-v1.yaml). The adapter serves `GET /api/enroll/options` and `POST /api/enroll/cost` directly through the Go handlers. These routes exist only on the adapter. Drafts are saved per browser origin.

## Run locally

Use Node 22.12+ and the toolchain in `go/go.mod`. From the repository root, build the screens and start the loopback adapter.

```sh
(cd typescript && npm ci && npm run build)
cd go
go run ./cmd/gb-local-client -game-port 18080
```

Open [Species editor](http://127.0.0.1:4173/racegen/) or [Game status](http://127.0.0.1:4173/game/). The adapter accepts the printed numeric loopback address. Use `-port` to change the browser port. The species editor works independently of the game server.

In a second terminal, from the repository root, start a game with a fresh disposable database. The Go process owns the turn schedule. The browser reads `GET /status` and `GET /readyz` from the adapter, which requests those same paths on the configured loopback player port. A readiness 503 carries the game’s probe state. A 502 indicates a connection, timeout, or response error.

```sh
cd go
world=$(mktemp -d)
go run ./cmd/makeuniv -db "$world/gb.db" -seed 4242 -s 3 -l 2 -m 2
GB_DB_PATH="$world/gb.db" GB_ADDR=127.0.0.1:18080 GB_ADMIN_ADDR='' \
  GB_JWT_SECRET="$(openssl rand -hex 48)" go run ./cmd/gb-server
```

Use **Refresh status** for a new snapshot. Stop the game with Ctrl-C and refresh to see the connection error. Stop the adapter with Ctrl-C. The disposable database is in `$world`.

## Browser check

From `typescript/`, run `npm ci`, then `npx playwright install chromium` and `npm test`. To use an installed Chrome, run `CHROME_BIN=/usr/bin/google-chrome npm test` instead of installing Chromium. The test builds the Go executables, starts both components on loopback, checks valid and invalid designs and draft persistence, and verifies empty, serving and disconnected game states. It also checks Retry after malformed responses and recovery of stale draft selections. It removes its temporary database and binaries on exit.
