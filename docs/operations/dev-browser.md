# Private HTTPS browser for the existing gb-dev world

The optional entry points in `deploy/kustomize/optional/dev-browser/{platform,server}` extend the existing development Applications. They keep one engine, one world volume and one actor. A dedicated listener on 8082 serves the TypeScript pages and an explicit table of browser endpoints. The installed Application paths still point to `apps/dev`. Activation is a later owner decision for both existing Applications.

| Browser request | Source and authority |
| --- | --- |
| Species editor, options and cost | Static assets and pure Go enrollment handlers. The browser saves its draft on this origin. |
| Server status and readiness | Existing status and readiness snapshots. |
| Sign-in | Existing credential checks. The read-only signing key is derived from the game secret using a distinct HMAC domain and the dedicated browser host. Gameplay verification rejects these tokens, including after rollback. |
| Home, systems and surfaces | The actor checks current credentials and race exploration. The Universe chart can request positions of unexplored stars and separately opt into their names for inspection. System IDs, system reads and map destinations require star exploration. Home-relative reads also require home authority. Explored surfaces expose underlying terrain, own control, own holdings, and authorized landed ships. With the map-ship opt-in the actor also returns authorized ships orbiting explored planets and interstellar ships at their current positions. Cloaked and contained ships are excluded. In an explored star, the browser can request planet names and types and use any valid orbit as a ship destination. Planet coordinates, holdings, ships and surface reads still require planet exploration. |
| Command help | The read token selects the caller’s permitted command catalog. A topic read supplies usage, aliases, examples and bounded local notes. |
| Ship types help | The authenticated Help popup reads the general buildable catalog through `GET /api/v1/me/help/ship-types`. Letters, names and build classification come from the Go ship tables. Each entry describes its current Go behavior. Construction eligibility still depends on the race, design and site. |
| Command console | A fresh password sign-in with `X-GB-Console: 1` may receive an ordinary-player ticket. It opens one same-origin `/api/v1/me/console` WebSocket. Commands use the regular game dispatcher and can mutate the world. |
| Sign-in choices | Optional operator-supplied display labels. The default empty list enables typed sign-in. |

The dedicated router listens on Traefik's TLS `websecure` entry point. Its namespaced IPAllowList matches the TCP peer. Its ClusterIP Service targets only the named browser port. The extra NetworkPolicy admits only the existing Traefik pod and namespace selectors on that port. The original policies for player and admin traffic remain in effect. On the internal HTTP hop the application requires the exact Host, HTTPS scheme from Traefik and one edge-supplied client IP within the configured private prefix. POST also requires a matching HTTPS Origin and JSON. Private and error responses carry `Cache-Control: no-store`. The frontend keeps read tokens only in page memory.

The network fence is part of the security boundary. Forwarded headers alone do not authenticate the proxy. Before activation the operator must confirm the CNI enforces the selector, that entry points sanitize incoming forwarded headers, and that the approved source retains its address to Traefik. Verify which node and host-network workloads can reach the pod directly, and who holds port-forward permissions. These paths can bypass the ingress and belong inside the operator trust boundary. A shared NAT, an exposed Service, an alternate ingress to 8082 or trusted headers from an untrusted proxy invalidate the client policy. Use an end-client prefix whose observed peer cannot also represent unapproved clients. [Traefik IPAllowList](https://doc.traefik.io/traefik/reference/routing-configuration/http/middlewares/ipallowlist/)

## Command transport

The browser sends its opaque ticket in the first text frame. Each listener keeps up to 128 unredeemed tickets for 30 seconds and admits up to eight console sockets. Admission consumes the ticket once and checks the stored identity against the game actor. A ticket cannot authenticate player `/ws` or read Home. The read bearer cannot open a console. When tickets are temporarily exhausted, sign-in still returns the read credential and the optional response header `X-GB-Console-Status: busy`. God accounts receive `ineligible` and keep their read access. Clients can accept the original login body without interpreting either header value. The original player listener and administrative authority retain their existing authentication.

After admission, each text frame carries one player command or one unmodified server output frame. An empty binary frame follows the welcome and each completed command. On browser sockets the registry sends asynchronous notices as binary frames with a leading byte of 1 and UTF-8 text. The player WebSocket continues delivering notices as text. The actor owns scope and checks the player, governor and current credential revision. The game socket’s frame size, queue, expiry and shutdown behavior apply. The loopback adapter tunnels only this upgrade to its fixed numeric loopback backend, which has its own read-signing domain and ticket pool.

The console requires an engine built with this transport and the matching browser ZIP. The existing ingress, peer policy and image guard apply. A previous hosted engine can serve the existing read views but cannot issue a console ticket.

Ship types uses an additional topic on the existing authenticated Help route. Existing Help index and command replies keep their original shape. A newer bundle connected to a server without the topic shows an unavailable message and can return to command help. The catalog read uses the read token and leaves the command socket and draft alone.

## Optional sign-in choices

With `-dev-browser`, `gb-server` reads `GB_DEV_BROWSER_SIGN_IN_SPECIES` once at startup. For example, `GB_DEV_BROWSER_SIGN_IN_SPECIES='Ember Scouts,Vesper'` shows those two labels in order and **Other race…** for manual entry. An unset or empty value keeps the ordinary text field. Sign-in uses the same credentials in either mode.

List only regular test race display names approved for disclosure to every admitted browser visitor before login. Keep privileged identities, account IDs and credentials out of this setting. The listener serves the literal labels without consulting enrollment or game state. Use up to 16 distinct labels (case-insensitive), each 1–32 ASCII characters, beginning and ending with a letter or digit. Interior spaces, apostrophes and hyphens are also allowed. Separate labels with a comma and no padding. An invalid setting fails browser startup before any listener opens.

The existing browser bundle already supports the picker. An earlier server image still returns an empty list. To enable choices in a future release, first verify a compatible published server digest. In the separately reviewed private template append one literal `GB_DEV_BROWSER_SIGN_IN_SPECIES` entry to the `gb-server` container's `env` list. For the public pre-sync command below, pass the independently approved literal, for example `--sign-in-species 'Ember Scouts,Vesper'`. Without that option the checker requires the original template. The private bootstrap and image guard still require their normal review.

## Release and offline review

Use a private checkout with the locked Node dependencies, Node 22.12+ and Python 3. From `typescript/`, the following builds the pages, generates their Go-owned contract bindings and packages only the three HTML entries and their CSS and JavaScript. The destination directory must already exist.

```sh
npm ci
npm run bundle -- "$SCRATCH/browser.zip"
sha256sum "$SCRATCH/browser.zip"
```

The ZIP has sorted entries, fixed timestamps and permissions, and stored bytes. Its maximum size is 900 KiB. The server checks the SHA-256 and takes an in-memory copy at startup. Kustomize mounts it read-only from an immutable, content-named ConfigMap. The official Go-only image still uses the existing scan, publish and digest-pin process.

For offline rendering, copy `deploy/kustomize` beneath the private scratch directory. Set `BROWSER_HOST` to the dedicated hostname approved for this client and `CLIENT_CIDR` to its approved private IPv4 or IPv6 peer prefix. Both the generator and Go startup reject any client prefix overlapping the RKE2 pod network `10.42.0.0/16` or service network `10.43.0.0/16`, including the enclosing `10.0.0.0/8`. These allocations are recorded in `k8s-helpers/rke2/nodes.yaml` and the server configs under `rke2/config/` at revision `f2acfc2b7b40175bd82a8e30e5ee97581bffdab4`. Confirm the deployed allocations and actual peer address before activation. The build helper rejects a wildcard, the current player hostname, a public range and missing inputs. The operator must also verify the chosen hostname has no other router. Set `SERVER_DIGEST` from the owner-verified compatible publication record. From `typescript/`:

```sh
cp -R ../deploy/kustomize "$SCRATCH/kustomize"
variant="$SCRATCH/kustomize/optional/dev-browser"
python3 scripts/package-browser.py "$variant/server/browser.zip" --host "$BROWSER_HOST" --client-cidr "$CLIENT_CIDR" --server-digest "$SERVER_DIGEST"
kubectl kustomize "$variant/platform" > "$SCRATCH/platform.yaml"
kubectl kustomize "$variant/server" > "$SCRATCH/server.yaml"
```

The isolated `server/` variant above is a packaging and comparison fixture. The GitOps release entry point is its parent, `optional/dev-browser/`. A reviewed release places only the reproducible ZIP and image guard under `release/` and records the ZIP SHA-256 in its Kustomization. The operator-managed server Application supplies the dedicated host and Go client prefix to the policy ConfigMap and adds the complete browser Middleware source list after the public patch removes the fixture placeholder. Kustomize checks that the host, Go prefix and first edge element are present. An empty string can satisfy a replacement source. The Middleware annotations record the Go prefix and first edge range for inspection. The edge list can exclude source addresses that are indistinguishable from cluster egress. Keep private selections and the node inventory in the operations repository. Verify the final rendered list and its Ingress attachment against a fresh inventory before sync.

The release entry point uses resource-level server-side apply for the immutable bundle ConfigMap to avoid the client-side annotation size limit. The digest test requires a compatible published listener image already pinned in the inherited dev template. Enabling the listener changes the engine pod template and requires a controlled restart even when that image is already running. The original dev entry points remain available for comparison and rollback.

Before switching the two Application paths, separately review the selected hostname, client prefix, bundle SHA-256, server digest and DNS/TLS plan. The proposed router uses the existing issuer and a separate `gb-browser-tls` secret. The platform fence must be effective before the server change. Certificates, DNS, Argo path changes, sync and runtime verification belong to activation. The original entry points remain the default. There is no production Kustomize entry point in this revision.

Before each manual sync, run the public semantic check from the reviewed GB checkout against the **final desired manifests** for both Applications at that revision:

```sh
python3 typescript/scripts/validate-browser-render.py --platform "$SCRATCH/platform.yaml" --server "$SCRATCH/server.yaml"
```

The command runs offline with Python, PyYAML and kubectl Kustomize. It checks hostname, canonical private Go prefix and every edge subnet. Supply a sorted minimal CIDR cover contained within the Go prefix. It verifies the mounted ZIP against the reviewed release and compares the actual resources, including TLS, middleware wiring and the independent platform fence, with the public templates. It permits the matching Argo tracking annotation. A nonzero exit stops the operator sequence. The private inventory check separately verifies the exact selected deployment values and node exclusions. This is a manual pre-sync gate.

After building, run `python3 tests/dev-manifests.py` from `typescript/` to check both optional renders, including rejected inputs and an inherited digest mismatch.

The local browser suite uses a disposable TLS edge with Go's httptest certificate, a key-pinned Chrome instance and two real players. It exercises the application behind TLS. CNI enforcement, Traefik peer handling, certificate issuance and DNS require separate infrastructure verification. The open command authorization, broader read audit and prefix dispatch work continues in issues #53, #54 and #69.
