# Deploying `gb-dev`: synchronisation order, universe initialisation, restarts, rollback, acceptance

> **DRAFT. NOT YET APPROVED FOR DEPLOYMENT AS A WHOLE.** Written in Phase 2B (2026-10-30). Every `argocd app sync`, `kubectl` mutation and `helm` operation below is a separately approved operator action under the `k8s-helpers` rules. Executed so far, each under its own owner approval and recorded in `docs/testing/phase2-validation.md`: section 2 steps 1 to 3 (the `gb-dev-platform` sync on 2026-11-05 UTC, the network fence validation closed out on 2026-11-07 UTC, and the first `gb-dev-server` sync on 2026-11-07 UTC, Gate C accepted PASS). Sections 3 and 4 were then executed under their own approvals (read-only admin connection check 2026-11-07T21:59Z; universe initialisation 2026-11-07T22:04:40Z, `phase2-validation.md` section 9.3): the development universe is **initialised and processing scheduled turns** on the first image (`46b7bc0`). The first image update (section 5: the CR-18 and GB1-04 image `sha256:1d8fac1a…`, pinned on `master` by pull request #17 at `323ea4a0`) was **synced on 2026-11-08 while quiesced** (`phase2-validation.md` section 9.3); the rollout stalled because a quiesced Pod was `NotReady` (CR-43) and completed only through an owner-authorised guarded Pod deletion. The server has been left `QUIESCED` on the new image; its resume needs its own approval. ADR-0010 (durable maintenance mode, `QUIESCED` is Ready) makes the next update complete through Argo CD alone; until that image is deployed, section 5's exceptional path applies. Sections 6 to 8 have not been executed. Prerequisites are in `bootstrap.md`; the storage and network tests in `storage-and-network-validation.md` must have passed first (that document is an operator planning checklist whose live execution belongs to a separately authorised operational-validation stage); recovery is the planning checklist `dev-volume-recovery.md`, which is **not approved for execution**.

> **CR-14 market activation requires separate approval.** Market defaults to
> enabled. The current deployment reportedly has no override to disable it.
> Verify the effective live setting before preparing a rollout. A deliberate
> rollout of an image containing CR-14 can settle existing lots and bill
> governors as soon as full updates run. Audit the live lot queue and its
> escrow first. Older listings could have survived without the matching
> stock debit. Obtain explicit approval before any market activation.

> **CR-15 changes store compatibility on the first world commit.** A clean
> shutdown of the new engine while `QUIESCED` can write commit schema v2
> before any full update or movement segment. Keep a verified pre-upgrade
> recovery point compatible with the old image. Reverting the image digest
> alone against a v2 store leaves the old engine `HALTED` with
> `CORRUPT_STORE`. See [Rollback and deletion safeguards](#7-rollback-and-deletion-safeguards).

## 1. Preconditions (all verifiable read-only)

- `bootstrap.md` sections 2 to 7 complete: image published by the manual `publish-images.yml` run and its digest merged into `deploy/kustomize/apps/dev/server/kustomization.yaml` through the digest-update pull request (no sentinel: `deploy/kustomize/tests/run.sh --require-published-image` passes; the publish record artifact of that run names the digest and the source commit), AppProject `gb-dev` (not the reserved production name `gb`; `bootstrap.md` section 4) and both Applications exist with project `gb-dev`, controller RBAC in `gb-dev` verified as `bootstrap.md` section 4 requires (identity-verified `kubectl auth can-i --as` against the **direct RKE2 API**, never through the Rancher proxy context `local`, which discards impersonation and answers for the admin; a check that could not be run that way stays **UNVERIFIED** and this precondition is not met), namespace `gb-dev` labelled, Secret `gb-server-secrets` present with both keys, DNS record resolving.
- `storage-and-network-validation.md` section 1 (RWOP) recorded as supported in `docs/testing/phase2-validation.md` or the RWO fallback committed. **Done 2026-11-03:** that record says PASS for sections 2 to 4 and the owner's decision is RWOP CONFIRMED (`ReadWriteOncePod` retained). Section 5 (N1 to N13) was executed and closed out for development on 2026-11-07 UTC (eleven probes run: N1, N2, N3, N5, N6, N8, N11, N12 PASS, N10 limited, N4 recorded as the expected host-network exception, N7 INCONCLUSIVE; N9 and N13 waived for development by owner decision). Gate C was accepted PASS by the owner on 2026-11-07 (America/Denver) after the first `gb-dev-server` sync (`phase2-validation.md` section 9.2).
- `argocd app diff gb-dev-platform` and `argocd app diff gb-dev-server` show only additions (nothing exists yet).
- The gates of `docs/testing/phase2-validation.md` section 0.1 recorded as PASS with evidence: A before the Helm upgrade (namespace `gb-dev` first), B before the `gb-dev-platform` sync, C before the `gb-dev-server` sync. The recovery rehearsal (section 6 there) is deferred and is not a gate; its deferral says nothing about recovery readiness.

## 2. Synchronisation order (manual, one Application per approval)

1. **`gb-dev-platform` first.** `argocd app sync gb-dev-platform` (or the UI). Expect Synced/Healthy with exactly: ServiceAccount `gb-engine`, NetworkPolicies `default-deny-all`, `allow-dns-egress`, `gb-engine-allow-player-from-traefik`, `gb-engine-allow-metrics-from-monitoring`, PodMonitor `gb-engine`. Verify `kubectl -n gb-dev get networkpolicy,podmonitor,sa`.
2. **Network fence verified** (`storage-and-network-validation.md` section 2) with the throwaway target pod. Stop here on any unexpected reachability. **Done 2026-11-07 UTC** with the qualifications recorded in `docs/testing/phase2-validation.md` section 5 (N7 INCONCLUSIVE, N4 host-network exception, N9/N13 waived for development); all disposable test objects were removed afterwards (G/H).
3. **`gb-dev-server` second.** `argocd app sync gb-dev-server`. Expect: StatefulSet `gb-engine` 1/1 on a `workload.home-apps` node (`kubectl -n gb-dev get pod -o wide`), PVC `world-gb-engine-0` Bound (`RWOP`, `longhorn`, 5Gi), Services `gb-engine` (headless) and `gb-player` with a single 8080 endpoint, Ingress `gb-player` with address 10.0.0.20, Middleware `https-redirect`, Certificate `gb-dev-tls` Ready within a few minutes (DNS-01), the pod Ready with `/readyz` returning `game_ready:false`. **Done 2026-11-07T06:35:35Z** at `3cbbb103bb3f7f51268665df7f28dbd4e09fab03` (Gate C, owner acceptance PASS): as at Gate B the sync was requested with a pinned Application operation patch (`.operation` with `initiatedBy`, `sync.revision`, `prune: false` and the four sync options) rather than the `argocd` CLI, which is unconfigured in core mode on the workstation; every expectation above was met (Pod `gb-engine-0` on `backup`, Ready in 19 s, Certificate Ready in 78 s). Lesson recorded: a wrapper script printed a false "not accepted" verdict because the request's exit status was read inside a pipeline subshell; capture the status in the same shell, and never send a second request on an ambiguous message — read the Application's `.operation`/`.status.operationState` instead.
4. `argocd app diff` empty for both; `argocd app get` shows no orphaned-resource warnings.

Argo CD provides no cross-Application ordering (plan 12.5); this runbook is the ordering.

## 3. Operator access to the admin listener

The admin API (port 8081) is on no Service and no Ingress; the NetworkPolicy admits only Prometheus. Operators use port-forward, which dials localhost inside the pod's network namespace:

```sh
kubectl -n gb-dev port-forward pod/gb-engine-0 18081:8081 &
export GBCTL_SERVER=http://127.0.0.1:18081 GBCTL_TOKEN_FILE=~/.config/gb/gb-dev-admin-token
gbctl status
```

`gbctl` exit codes: 0 ok, 1 usage or missing token, 2 cannot reach the server (port-forward down), 3 token rejected, 4 refused by engine state, 5 server error or invalid reply. The token is never passed as an argument and never printed.

## 4. Initial universe creation

**Executed once, 2026-11-07T22:04:40.8Z, under its own owner approval** (`phase2-validation.md` section 9.3; operations-log entry in the operator-held record `universe-init-2026-11-07/UNIVERSE-INIT-RECORD.md`: seed 4242, 100 stars, 627 planets, planets per star 2 to 10, generator `makeuniv-go/1`, tool `gbctl` built from `46b7bc0`, image digest `sha256:a2e433…`; the server moved from `UNINITIALIZED` to `SERVING`, `/readyz` `game_ready: true` through the Ingress). A repeated `universe init` is refused (exit 4); that rejection test was not run. The procedure that was followed: the workstation has no container runtime, so `gbctl` is built from the deployed source commit (`cd go && go build -o <workstation path> ./cmd/gbctl`; the Go code of `3cbbb103` is identical to the published image's `46b7bc0`) rather than extracted from the image. Before the initialising request, a read-only `gbctl status` through the port-forward of section 3 must have shown the token accepted (exit 0) and mode `UNINITIALIZED`; `universe init` is sent once, never retried on an ambiguous reply (`gbctl` exits 5 and says the outcome is unknown: check `gbctl status` first).

```sh
gbctl universe init -seed 4242 -stars 100 -min-planets 2 -max-planets 10
```

Record in the operations log immediately: seed, stars, planets, min/max planets, generator version, `initialized_at`, the initialising tool, the image digest. This record is the only recovery mechanism until Phase 3a. Then: `gbctl status` shows `SERVING` and the next update time; `gbctl universe init -seed 4242` again must exit 4 with `already initialised`; `/readyz` through the Ingress now reports `game_ready:true`.

## 5. Orderly restarts (data preserved)

Precondition: `gbctl quiesce` first (section 5.1), or, for a plain restart only, no turn in progress and none due within the next few minutes. The quiesce is durable (ADR-0010, `local-server.md` section 7a): the replacement starts `QUIESCED`, so there is no race against the schedule after the restart.

### 5.1 Normal image update while quiesced (the standard sequence, CR-43)

Requires an image whose engine includes ADR-0010 (status shows `maintenance` after a quiesce and `/readyz` answers 200 in `QUIESCED`). Each numbered step is a separately approved operator action; evidence per step as in section 9.3 of `phase2-validation.md`.

1. **Quiesce** right after a turn completes: one `gbctl quiesce` through the loopback port-forward; `gbctl status` must show `QUIESCED`, `turn_running false`, `maintenance.durable true`, and the counters to be preserved; `/readyz` through the Ingress answers 200 with `game_ready false`, `maintenance true`; the Pod stays `Ready` (no `Unhealthy` readiness events).
2. **Recovery point**: Longhorn snapshot and full backup of the quiesced volume, named with the UTC time, counters in the labels, the 13-item verification (`pre-upgrade-recovery-point-2026-11-08` is the template). Before introducing CR-15, verify that this pre-upgrade recovery point is compatible with the previous image. Keep it through acceptance.
3. **Pre-sync check** (read-only): the Application has no operation in progress, the pending diff is the StatefulSet image only, the recovery point is intact, both replicas healthy.
4. **One sync** of `gb-dev-server` pinned to the commit, `prune false`, the four sync options (the Gate C/Stage 3 operation-patch procedure; capture the request's exit status directly).
5. **Watch the controller do the rest**: because the quiesced Pod is `Ready`, the StatefulSet controller deletes it for the update itself (`SuccessfulDelete` event on the StatefulSet from `statefulset-controller`: `Delete Pod gb-engine-0 in StatefulSet gb-engine successful`), the old engine logs `shutdown: actor draining` with `mode QUIESCED`, `shutdown: committed` and `shutdown complete exit_code 0`, the Pod object disappears, the replacement is created at the update revision, binds the same PVC and logs `store holds a maintenance record: starting QUIESCED`. **No manual Pod deletion**, no scaling, no `rollout restart`.
6. **Verify**: new Pod UID and `imageID`, `controller-revision-hash` = `updateRevision`, PVC and PV UIDs unchanged, Longhorn volume attached and healthy, `gbctl status` `QUIESCED`/`maintenance.durable true` with the counters and `next_update` **unchanged** (a quiesced start reschedules nothing), no `turn starting`, no `CORRUPT_STORE`, no `engine halted`; Argo CD `Synced`/`Healthy` (the Pod is Ready).
7. **Resume** (own approval): one `gbctl resume`; status `SERVING`, `maintenance` absent, overdue turns rescheduled (no catch-up, counted in `gb_schedule_missed_turns_total`), first scheduled segment commits (`commit_seq` advances).

Stop conditions: the pending diff is not image-only; the recovery point cannot be verified; the replacement does not start `QUIESCED` or is not `Ready` within the startup budget (600 s); counters, `next_update` or the universe record changed; `maintenance.durable false` at any point (re-issue `quiesce` before the sync; never sync a server quiesced in memory only); a PVC or volume identity changed.

### 5.2 Exceptional path: the running image predates ADR-0010

On such an image a quiesced Pod is `NotReady` and the controller never replaces it (Kubernetes 1.36 `OrderedReady`: it waits for Running and Ready before any update deletion). The 2026-11-08 upgrade went this way (`phase2-validation.md` 9.3, evidence `cr18-image-upgrade-2026-11-08`): after the sync had stalled, the owner authorised **one graceful, precondition-guarded deletion of `gb-engine-0`** (`DeleteOptions.preconditions` with the Pod's UID and freshly read `resourceVersion`, propagation Background, the Pod's own 300 s grace, never `--force` or a reduced grace), with log and watch capture of the old engine's exit code, confirmation that the old UID was gone and the Longhorn attachment released or reused before the replacement attached, and then a `gbctl quiesce` within the ten-minute no-catch-up window because the replacement started `SERVING`. Manual Pod deletion is a **recovery action, not a procedure**: it needs its own authorisation each time, the recovery point first, and the record of the old process's termination. Never delete a Pod whose node is unreachable (section 6, node loss).

### 5.3 Other restarts

- Image or config change: merge the digest or ConfigMap change (the normal publish run links the `bot/gb-server-digest-*` pull request and its required checks after a verified publication. On a token-created PR, select **Approve workflows to run** if prompted, then review and merge once the checks pass. See [routine gb-dev release](bootstrap.md#routine-gb-dev-release). Merging changes desired state only), then `argocd app sync gb-dev-server`; the StatefulSet replaces `gb-engine-0` (RollingUpdate with one replica is a stop-then-start).
- Plain restart: `kubectl -n gb-dev rollout restart statefulset gb-engine` (approved).
- Secret rotation: recreate `gb-server-secrets`, update the workstation copy, then a plain restart.

Verify after each: the previous container's exit code was 0 (`kubectl -n gb-dev get pod gb-engine-0 -o jsonpath='{.status.containerStatuses[0].lastState.terminated.exitCode}'` shows 0 while the new container runs, or the logs of the previous pod show the orderly sequence), `gbctl status` shows the same universe record and schedule, a login works. Exit codes 2, 3, 4 or 6 mean the store may hold a partial turn (CR-18): treat as a recovery case.

`terminationGracePeriodSeconds` is 300 and `GB_SHUTDOWN_TIMEOUT` 240, so the server, not the kubelet, ends the shutdown.

## 6. Node drain and node loss

- **Drain (planned):** quiesce, then `kubectl drain <node> --ignore-daemonsets --delete-emptydir-data` (approved; it moves every other pod on that node too, so prefer the node that runs only `gb-engine-0`). The StatefulSet recreates the pod on the other `home-apps` node; Longhorn re-attaches the volume; verify as in section 5; `kubectl uncordon` afterwards.
- **Node loss (unplanned):** with `node-down-pod-deletion-policy: do-nothing` the pod stays `Terminating` and the volume stays attached; Kubernetes will not reschedule it, and the operator must not force anything. Loss of contact with the node is **not** evidence that the engine process has stopped (on RKE2 a `containerd-shim` and its container survive the loss of the kubelet and of `containerd`), and a forced deletion of the Pod object while the StatefulSet still asks for one replica would create a second writer on the same claim. This is Case C of `dev-volume-recovery.md`, a planning checklist that is **not approved for execution**: record the evidence it lists, change nothing, and escalate to the owner. A turn may have been interrupted (CR-18).

## 7. Rollback and deletion safeguards

**CR-07 enrollment/security boundary:** the disposable acceptance in
[CR-07F](../testing/cr07f-enrollment-acceptance.md) authorizes no rollout, player
enrollment or enabling of `GB_ENROLL_AUTHORITY_FILE` in the running deployment.
The private operator listener must stay off player Services/Ingress. Public
signup remains disabled; the retired preview flag cannot enable it.

Actual pre-CR-07 and pre-E readers accept additive placement metadata and valid
CR-18/CR-43 records. This is **data format compatibility**, not
**authentication/security rollback safety**: older binaries lack dual-login and
current-session protections and some predate durable maintenance. Before any
separately authorized rollback, close player access, disconnect sessions,
invalidate JWT signing authority, preserve a verified recovery copy and review
the target binary's maintenance/login behavior. Never restart to resolve an
uncertain enrollment; follow the CR-07E diagnosis runbook and obtain a separately
reviewed reconciliation decision. No automated repair is available.

**CR-15 rollback boundary:** A disposable test booted a v1 world in the
new engine while already `QUIESCED`, then stopped it cleanly
without a turn. The shutdown wrote schema v2 with unchanged turn and segment
counters. The previous engine rejected that store on startup. This can happen
before the first resume. See the [CR-15 test record](../testing/cr15-deterministic-turns.md#storage-and-upgrade-behavior).

**CR-16 rollback boundary.** A full update or movement segment can publish
reclaimed ship numbers. An image predating CR-16 can read the store but
does not check whether the reclaimed free slots still have references.
After reclamation, returning to such an image requires a compatible
pre-upgrade recovery point and separately approved restore and rollback.
Keep the current store for reconciliation. See the
[CR-16 test record](../testing/cr16-turn-finalization.md#dead-hulls-and-ship-number-reuse).

**CR-16 recycling rollback boundary.** A successful segment or update can
retire a ship and record its number as reclaimed. A pre-recycling engine
does not honor the marker and can reuse a number that still has a reference.
After reclamation, returning to such an image requires a verified compatible
pre-upgrade recovery point and separately authorized restore. See
[Dead hulls and ship-number reuse](../testing/cr16-turn-finalization.md#dead-hulls-and-ship-number-reuse).

**Probe automation rollback.** New and evaluated automatic probe orders store
their selected speed with the order and leave legacy ship speed zero. A
server without fuel-aware automation therefore leaves these probes stopped,
including those already flying a return leg. An older engine that writes the
ship row can discard the selected speed and fuel phase. After returning to a
compatible version, check the probe and explicitly reissue its orders.
Before resuming an older image, account for any pre-existing automatic orders
that were never evaluated or changed on the newer engine. Those rows may
still carry a legacy speed. Leave the engine quiesced until those orders
are stopped or a suitable recovery point has been selected.

- Bad image or config: verify compatibility of the store and the intended rollback image before reversing the change. To return to a pre-CR-15 image after v2 has been written, use a verified compatible pre-upgrade recovery point and a separately approved restore and image rollback. Keep the current store for reconciliation and account for progress since the recovery point. If compatibility or the recovery point is unverified, stop for owner review. A compatible image or ConfigMap revert can use the existing PVC under separate approval. For an image predating ADR-0010, account for the loss of maintenance on startup even when the store format is compatible.
- A Pod that must be replaced but cannot be (not Ready on a pre-ADR-0010 image, or stuck): section 5.2, owner authorisation each time; never `--force`, never while the node is unreachable.
- Bad platform object: revert and sync `gb-dev-platform`; if the NetworkPolicy fence is in doubt, scale the server to 0 first.
- Removing the deployment: **non-cascading** Application delete per `k8s-helpers` §6.2 (`argocd app delete <app> --cascade=false`; the Applications have no finalizer, so a plain delete also leaves the objects), then explicit `kubectl delete` of the workload objects if wanted. `persistentVolumeClaimRetentionPolicy: Retain` keeps `world-gb-engine-0` through StatefulSet deletion; only `kubectl delete pvc` destroys it, and only the owner authorises that (`dev-volume-recovery.md`).
- Never `kubectl delete namespace gb-dev` while the PVC exists.

## 8. Acceptance tests (Phase 2 exit, plan 16.4)

| # | Test | Pass criterion |
|---|---|---|
| A1 | both Applications Synced and Healthy, `argocd app diff` empty | yes |
| A2 | `https://gb-dev.home.spukhaus.com/status` over TLS with a valid production certificate; HTTP redirects to HTTPS | 200, redirect 301/308 |
| A3 | WebSocket login through Traefik with the legacy client (`gb-client`) using the public origin | session established |
| A4 | three orderly restarts (section 5) | universe record and schedule unchanged after each, exit code 0 each time |
| A5 | one node drain (section 6) | pod rescheduled on the other `home-apps` node, data intact |
| A6 | `gbctl universe init` on the initialised store | exit 4 |
| A7 | second pod refused the RWOP volume (already shown in the throwaway test; repeat with `kubectl -n gb-dev run` of a pod referencing `world-gb-engine-0` if the owner wants it on the real volume: it must stay Pending, then delete it) | Pending with RWOP conflict |
| A8 | Prometheus: `gb_engine_mode` present in the Rancher Prometheus UI, target `gb-dev/gb-engine` up | yes |
| A9 | Loki: JSON log lines from `gb-dev/gb-engine-0` | yes |
| A10 | `kubectl -n gb-dev get endpointslices` shows no 8081 anywhere; N-tests from `storage-and-network-validation.md` still hold against the real pod (N1, N2, N7, N9) | yes |
| A11 | no resource rendered twice; `deploy/kustomize/tests/run.sh --require-published-image` passes on the deployed commit | yes |
| A12 | recovery rehearsal: **deferred** to the separately authorised operational-validation stage (`dev-volume-recovery.md` section 10), against a throwaway StatefulSet, never first on `gb-dev`; not an acceptance item of the first synchronisation | n/a (deferred) |

Not claimed: survival of a crash or kill mid-turn (CR-18, Phase 3a).
