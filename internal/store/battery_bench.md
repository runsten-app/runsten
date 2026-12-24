# Battery history benchmark

The largest cost in this fixture is materializing full trips. At five years the
handler allocated 52.7 MB per request, including 43.7 MB in the equivalent trip
read alone. The monthly range needs only the start time, charge level and range.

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

## Measurements

Base revision `8e5daa1b`, Go 1.27.5, Linux arm64, Apple M4 Max, 16 logical CPUs,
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
single exactly sized trip slice for the current Go interface. This cut allocated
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

## Recommendation

Prioritize a Battery-specific trip projection within the same consistent read
as charges and costs. Keep the existing union's exclusion of completing imports,
the upper time bound and the Go level threshold. Preserve all history, including
months with only range data, and bucket in the requested time zone. The benchmark
checks equality of the entire trend on each fixture. Before shipping, also test
missing ranges, local month boundaries, corrections and reimports. Consider
passing compact samples directly and skipping the period-start lookup for an
unbounded history. Measure the resulting handler before claiming an endpoint gain.

These plans give little reason to add an index. Precomputing estimates would
save comparatively little Go time and would require invalidation on historical
changes, including receipts, model selection and recalculated rated efficiency.
No production query or schema changes are part of this benchmark.
