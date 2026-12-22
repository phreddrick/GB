# Galactic Bloodshed

Galactic Bloodshed (GB) is a multiplayer, turn-based space strategy game originally written by Robert P. Chansky. Players design species, colonize worlds, build fleets, and compete across a procedurally generated galaxy. This repository contains the original C game, the modern Go server, and its TypeScript web client.

The browser client includes a Species editor, Game status, a signed-in Home system, maps and Planet Survey, a Race profile, and a command console. The Go server owns the game state, rules, and turn schedule. The C source is the reference for gameplay parity as the port develops.

## Try it locally

Use the Go toolchain specified in [go/go.mod](go/go.mod), Node.js 22.12 or newer, npm, and OpenSSL. The following commands use a disposable universe.

From the repository root, build the client and start the local browser adapter:

```sh
(cd typescript && npm ci && npm run build)
cd go
go run ./cmd/gb-local-client -port 14173 -game-port 18180
```

Open the [Species editor](http://127.0.0.1:14173/racegen/) to try race design and preview costs. It works independently of the game server.

From the repository root in a second terminal, create a universe and start the server:

```sh
cd go
world=$(mktemp -d)
go run ./cmd/makeuniv -db "$world/gb.db" -seed 4242 -s 3 -l 2 -m 2
GB_DB_PATH="$world/gb.db" GB_ADDR=127.0.0.1:18180 GB_ADMIN_ADDR='' \
  GB_JWT_SECRET="$(openssl rand -hex 48)" go run ./cmd/gb-server
```

Open [Game status](http://127.0.0.1:14173/game/) and select **Refresh status**. A new universe has no player accounts. To try the signed-in views, follow [private operator enrollment](docs/operations/local-server.md#6-enrollment-cr-03-cr-07) to start the server with enrollment enabled and create a race. Then sign in on the [Home system](http://127.0.0.1:14173/game/home/) page.

## Develop and test

```sh
(cd go && go test ./...)
(cd typescript && npm ci && npx playwright install chromium && npm test)
```

The browser suite builds the Go binaries and starts a disposable game on loopback. The [TypeScript client guide](typescript/README.md) covers using an installed Chrome, the command console, and the map views.

| Path | Contents |
| --- | --- |
| [go/](go/) | Game server, admin CLI, universe generator, and local browser adapter |
| [typescript/](typescript/) | React and TypeScript clients and Chromium integration tests |
| [api/openapi/](api/openapi/) | OpenAPI contract for the HTTP and browser endpoints |
| [source/](source/) | Original C game |
| [test/](test/) | Gameplay parity fixtures and C reference tooling |
| [deploy/](deploy/) | Container builds and Kubernetes manifests |

## Further reading

- [Architecture and modernization plan](docs/architecture/microservices-migration-plan.md) and [architecture decisions](docs/architecture/adr/README.md)
- [Local server, enrollment, and operator commands](docs/operations/local-server.md)
- [Kubernetes bootstrap](docs/operations/bootstrap.md), [deployment](docs/operations/deploy.md), and [private HTTPS browser hosting](docs/operations/dev-browser.md)

<!-- Temporary hosted CI docs-only acceptance fixture. -->
