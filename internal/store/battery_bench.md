# Battery history benchmark

Battery reads paired charge level and range at each trip start, plus the full
priced charge history in the same snapshot. On five years of synthetic history
the handler allocated about 10.3 MB per request, down from 52.8 MB.

## Reproduce

From the repository root, use a dedicated test PostgreSQL server. The benchmark
creates, migrates, analyzes and drops its own database. Without the environment
variable Go skips it. Use a free port if 55432 is taken.

```sh
task db-up
export RUNSTEN_TEST_DATABASE_URL='postgres://postgres:runsten@127.0.0.1:55432/postgres?sslmode=disable'
go test ./internal/store -run '^$' -bench '^BenchmarkBattery$' -benchmem -benchtime=500ms -count=3
go test ./internal/store -run '^$' -bench '^BenchmarkBattery$' -benchtime=1x -v
go test ./internal/store -run '^$' -bench 'BenchmarkBattery/1825d/PeriodEvents' -benchtime=50x \
  -memprofile=/tmp/battery.mem -o /tmp/battery.test
go tool pprof -alloc_space -list 'scanTrips.func1' /tmp/battery.test /tmp/battery.mem
```

The three measured vehicles share a database with five more five-year histories,
each vehicle in a separate account. Each day has four trips, with a charge every
two days. The older half is imported, with measured energy and rated range.
The newer half has derived charges with power spans. Both halves contribute
trip ranges. All reads use the application role and account isolation.

HTTP runs the in-process GET handler through JSON encoding with a fixed session,
a manual clock and the real store and deriver. It excludes network and login.
There are no raw snapshots, receipts, places or separate charging sessions.
The current and monthly state queries run against empty snapshot tables.
PeriodEvents includes pricing lookups. CapacityTrend reuses loaded events and
empty billed energy in UTC. These are independent timings and cannot be added
or subtracted to isolate the remaining work.

## Handler comparison

For the baseline, run the HTTP benchmark at `969804db`. On the current code,
`HTTP` uses `BatteryHistory`, while `PeriodEvents` and `FullTrips` remain available
as controls. `RangeTrips` now scans directly into compact samples. Compare the
two builds against the same local server on each PostgreSQL version. For 17,
use the pinned `POSTGRES_OLDEST` image and a separate port.

```sh
go test ./internal/store -run '^$' -bench 'BenchmarkBattery/.*/HTTP$' -benchmem -benchtime=500ms -count=3
```

Median of three run means for the entire handler, before → after. Each pair
uses the same fixture sizes and hardware described below. MB are decimal.

| PostgreSQL | Days | ms/op | MB/op | Allocations/op |
|---|---:|---:|---:|---:|
| 17.11 | 30 | 9.63 → 3.16 | 0.513 → 0.172 | 2,463 → 1,405 |
| 17.11 | 365 | 18.81 → 9.18 | 7.799 → 1.924 | 21,603 → 9,827 |
| 17.11 | 1,825 | 60.33 → 23.89 | 52.823 → 10.327 | 105,445 → 46,929 |
| 18.6 | 30 | 3.30 → 4.68 | 0.512 → 0.172 | 2,463 → 1,405 |
| 18.6 | 365 | 10.26 → 9.32 | 7.798 → 1.921 | 21,603 → 9,826 |
| 18.6 | 1,825 | 50.01 → 24.24 | 52.777 → 10.298 | 105,442 → 46,929 |

The initial 30-day slowdown on 18 did not repeat. With six samples per build
(`-bench 'BenchmarkBattery/30d/HTTP$' -benchtime=750ms -count=2`, running
old/new, new/old, old/new), medians went from 9.19 to 5.70 ms on 18 and
5.96 to 4.78 ms on 17. Short timings vary enough to preclude a precise speedup.

At five years both versions used bitmap heap scans on both trip tables, with
225 shared buffer hits for either trip query. The full read sorted 7,300 rows
in 1,276 kB. The projection used Append without a sort and execution time fell
from 7.78 to 3.14 ms on 17 and from 8.20 to 2.82 ms on 18 in one verbose run.
The handler skips the period-start and orphan lookups. It keeps charge order
and pricing inputs. No new index or stored estimates are needed.

## Original measurements

Benchmark at `969804db` on base `8e5daa1b`, Go 1.27.5, Linux arm64, Apple M4 Max, 16 logical CPUs,
PostgreSQL 18.6 in local Docker, sequential requests, warm cache, no race detector.
Each cell gives the median of three benchmark means in **ms / decimal MB allocated /
allocations per operation**. Allocated bytes include discarded slice backing arrays.
HTTP means ranged from 53.6 to 61.4 ms at five years. Machine load affects these
numbers, especially the database round trips.

| Operation | 30 days (120 trips, 15 charges) | 365 days (1,460 trips, 182 charges) | 1,825 days (7,300 trips, 912 charges) |
|---|---:|---:|---:|
| HTTP | 4.32 / 0.512 / 2,462 | 20.50 / 7.803 / 21,603 | 55.54 / 52.686 / 105,442 |
| PeriodEvents | 2.65 / 0.446 / 2,060 | 15.27 / 7.271 / 20,200 | 52.50 / 50.140 / 99,738 |
| CapacityTrend | 0.032 / 0.017 / 29 | 0.364 / 0.197 / 149 | 1.61 / 0.937 / 657 |
| FullTrips | 1.00 / 0.347 / 1,187 | 8.05 / 6.093 / 13,252 | 27.67 / 43.721 / 65,818 |
| RangeTrips | 0.56 / 0.173 / 288 | 2.83 / 2.018 / 2,972 | 6.21 / 10.672 / 14,658 |

The separate allocation profile attributed 85% of sampled bytes to appending
`core.Trip` values in `scanTrips` and 9% to the charge scanner. The profile includes
setup. FullTrips isolates the existing trip query. RangeTrips reads three columns
without ordering or predecessor lookup, collects compact samples and builds a
single exactly sized trip slice for the original Go interface. This cut allocated
bytes by 76% at five years. This comparison covers only the trip read.

## PostgreSQL plans

Verbose mode runs `EXPLAIN (ANALYZE, BUFFERS)` outside the timers. One five-year
run gave the following execution times, excluding planning and client transfer.

| Query | ms | Shared buffer hits | Plan |
|---|---:|---:|---|
| Period start | 2.10 | 126 | Minimum over both event kinds, including a top-N sort of imported trips |
| Trips | 6.49 | 220 | Bitmap heap scans, append, 1,276 kB quicksort |
| Charges | 1.12 | 35 | Bitmap heap scans, lateral aggregate per derived charge, 210 kB quicksort |
| Manual charge places | 0.49 | 0 | Empty mapping table |
| Range trips | 1.12 | 220 | Bitmap heap scans and append |

Neither sort spilled. The planner estimated 1,174 trips and 146 charges for
7,300 and 912 actual rows. Existing indexes selected the vehicle on both sides
of each union. The range projection touched the same buffers while avoiding
the sort and reducing estimated output width from 368 to 24 bytes. The empty
session table was scanned 456 times. Recheck that lateral join with populated
sessions before extrapolating to vehicles with those records.

## Correctness

The benchmark compares the entire trend and pricing inputs against PeriodEvents.
TestBatteryHistory compares complete JSON responses, including a receipt and
a range-only month across a local time boundary, before and after a corrected
import. The application still applies the level threshold and monthly buckets in
Go. Reading the history on demand keeps historical edits and changes in rated
efficiency visible without invalidating stored estimates.
