# CR-25 local turn persistence baseline

This measurement covers the existing bbolt transaction on a disposable local disk. It leaves [#62](https://github.com/phreddrick/GB/issues/62) open for the remaining work, including the dev PVC measurement. The runtime and store format are unchanged. The benchmark runs on base `8b7ea949922e90c450f8e05d04e44430a41c94f1` plus the benchmark and rollback tests. [Base CI](https://github.com/phreddrick/GB/actions/runs/47274512793)

## Reproduce

Run from the repository root with Go 1.27.4. The private directory below should be on a local persistent filesystem with space for Go's temporary build output, a 46 MiB seed store and a 79 MiB sample store. Check the `findmnt` result before running. In particular, tmpfs and network-backed volumes represent different measurements.

```bash
set -o pipefail
e=$(mktemp -d "$HOME/gb-cr25.XXXXXXXX")
mkdir "$e/scratch" "$e/go-tmp"
findmnt -T "$e/scratch" -o TARGET,SOURCE,FSTYPE,OPTIONS
export TMPDIR="$e/scratch" GOTMPDIR="$e/go-tmp" GOTOOLCHAIN=go1.27.4
export GOMAXPROCS=4 GOGC=100 GOMEMLIMIT=off GOFLAGS='' GB_CR25_BENCH_DIR="$e/scratch"
(
  cd go
  go test -run '^TestCR25PersistenceRollback$' -bench '^BenchmarkCR25Persistence$' \
    -benchtime=25x -count=1 -v ./internal/game
) | tee "$e/measurements.log"
```

Each sample emits a `CR25_SAMPLE` JSON line with its run size and index. Use the 25 `n=25` lines for each turn kind and omit Go benchmark pilot lines with `n=1`. Read the test and benchmark exit status before using the numbers. The reported percentiles use nearest rank, so p95 is the 24th observation after sorting 25 samples. One disposable store is created per sample and removed after checks. The benchmark and rollback test require an explicitly supplied scratch directory.

## Fixture and timing boundaries

| Starting load | Fixture |
| --- | --- |
| Universe | Seed 4242 with 100 stars, 627 planets and 37,328 sectors |
| Population | 4 races, 195 colonies, 2,340 occupied sectors and 56,160 civilians |
| Ships | 600 crewed ships with 300 active navigation orders and 4 government ships |
| Effects | One preexisting telegram and news row. A nova finishes in the first full update and generates 4 offline notices. There are no active auctions or connected players. |

Every sample starts from a synced copy of the same seed store and executes one segment or one full update. World state, schedule, and the universe seed used by the turn RNG are fixed within the run. Bookkeeping timestamps reflect wall time. This measures the first transition of an identical populated fixture, not the progression of one universe over 25 turns. The copy naturally warms the filesystem cache. An explicit Go GC runs before each timed actor request.

- **Actor pause** starts inside the actor when the real turn begins and ends when it returns. It includes simulation, persistence, state publication and effects. It excludes queue wait, the outer admin request wrapper, store open and close, and the verification performed afterward.
- **Durable commit** uses the single observation of the existing `gb_commit_duration_seconds` metric. It covers world commit preparation, JSON encoding and synchronous bbolt writes through transaction completion. Fixture preparation, initial checkpoint reads, actor state publication, and cold readback are outside that interval. It is the persistence interval used for the local roadmap comparison, not an isolated fsync measurement.
- **Logical payload** sums bbolt record key lengths and serialized value lengths for the unconditional world and metadata writes and any appended telegrams and news. Cold readback checks the unconditional row count against the transaction progress counter and rejects unexpected record mutations. Byte-identical rewritten rows count toward the payload. Bucket/page/freelist overhead and hardware I/O are outside this count.
- **File growth** is the before/after apparent file size from `stat`, taken around the turn before closing the store. The bbolt page-write counter is a count of write calls, independent of the apparent file size. Neither measure establishes physical bytes written.
- **Go memory** is process-wide over the actor turn, using deltas of `TotalAlloc` and `Mallocs` and snapshots of `HeapAlloc` and `NumGC`. The heap snapshots are endpoints before and after the turn. They do not measure peak heap, RSS, the memory-mapped database or kernel page cache.

## Local results

Measured on igor at 2026-12-04 06:20 UTC with Go 1.27.4 on Linux 7.0.0-43 amd64, a Ryzen 9 5900HX (8 cores, 16 threads), about 62.2 GiB RAM, and a local Intel SSDPEKNU512GZ NVMe. Scratch was on ext4 `/dev/nvme0n1p2` mounted `rw,relatime`. The benchmark used `GOMAXPROCS=4`, `GOGC=100` and `GOMEMLIMIT=off`. The host's one-minute load average was 6.19 before and 4.85 after the run. Host contention and cache state were uncontrolled.

| Scope (25 samples each) | Min ms | p50 ms | p95 ms | Max ms |
| --- | ---: | ---: | ---: | ---: |
| Segment actor pause | 141.907 | 159.416 | 413.391 | 588.832 |
| Segment durable commit | 136.393 | 153.491 | 406.900 | 583.088 |
| Full update actor pause | 147.098 | 183.560 | 616.220 | 737.951 |
| Full update durable commit | 138.872 | 172.193 | 607.176 | 729.530 |

| Record and file measure | Segment | Full update |
| --- | ---: | ---: |
| Rows put, including effects | 1,337 | 1,351 |
| Rows with new or changed bytes | 809 | 1,350 |
| Logical keys plus serialized values, bytes | 31,419,046–31,419,048 | 31,421,893–31,421,895 |
| Apparent file size before turn, bytes | 48,263,168 | 48,263,168 |
| Apparent file size after turn, bytes | 82,321,408 | 82,325,504 |
| Apparent file growth, bytes | 34,058,240 | 34,062,336 |
| bbolt page write calls | 657 | 658 |
| New durable telegrams / news | 0 / 0 | 14 / 0 |

| Go memory measure | Segment | Full update |
| --- | ---: | ---: |
| Allocated MiB median (min–max) | 68.010 (68.002–68.010) | 69.869 (69.861–70.236) |
| Allocations median (min–max) | 26,107 (26,084–26,109) | 86,771 (86,745–86,799) |
| Heap MiB before / after, medians | 9.091 / 74.512 | 9.102 / 74.404 |
| GC cycles median (min–max) | 3 (3–4) | 3 (3–4) |

## Integrity and interpretation

Each sample checks the initial and published state, closes without a second world commit, then reopens before any actor startup or turn repair. The first readback checks the world digest, schedule, full commit record including RNG checkpoint, movement of a designated ship, expected counters and durable notices. A separate test injects an error after the proposed writes inside the transaction for each kind. Both cases halted with zero reported bbolt page writes, preserved the previous world, schedule and RNG record on reopen, and leaked no new durable effects. The existing CR-18 crash tests cover process interruption separately.

All durable commits in the primary 25-sample series for each path were below 2 s. That observation is limited to these runs and does not establish the [Phase 3a local acceptance criterion](../architecture/microservices-migration-plan.md#phase-3a-state-ownership-and-transactional-recovery) across workloads and load conditions. The first-write file growth and latency tails also do not establish steady-state behavior. The separate 5 s dev PVC target remains unmeasured.

An independent review smoke run on the same home ext4 volume used eight samples per path. While another game test was running, segment commits ranged from 1,086 to 1,733 ms, and two update commits took about 1,974 and 2,181 ms. The reviewer observed elevated host I/O pressure around that run. A lighter repeat with eight samples per path gave commits between 146 and 173 ms across both paths. These observations are separate from the primary series. They illustrate why the latency tail needs measurement under concurrent disk load, without isolating what caused the difference.

Keep the current persistence path for now. Collect a larger series with successive turns and varied ship, colony and effect loads before drawing conclusions about tails or growth. Measure on separately authorized disposable dev storage as a distinct experiment. The segment rewrote 528 byte-identical rows in this fixture. If repeated measurements warrant optimization, test a bounded way to skip proven identical rows within the existing transaction and remeasure. The logical row count alone does not establish disk savings.
