# Real-repository graph benchmark

This command measures Codive's actual index and graph pipeline against an existing repository. It does not create or update `.codive` inside the target repository: the SQLite index is created in a temporary directory and removed when the command exits.

## Run against Codive

```sh
go run ./scripts/graph_bench -repo . -output graph-benchmark.json
```

## Run against another local repository

```sh
go run ./scripts/graph_bench -repo /path/to/repository \
  -output /tmp/graph-benchmark.json \
  -cpu-profile /tmp/codive-cpu.pprof \
  -heap-profile /tmp/codive-heap.pprof
```

The target repository is read-only from the benchmark's perspective. Codive scans it using the normal ignore and secret-path rules, writes the temporary index outside it, and removes that index at exit. The optional profile files are written only to the paths explicitly supplied.

## Reported measurements

- Full index rebuild time and extracted file/symbol counts.
- Graph build time and total pipeline time.
- Node counts by semantic kind and edge counts by relationship kind.
- Repository language counts and the Git commit when the target is a Git checkout.
- Temporary SQLite database size.
- Sampled peak Go heap allocation/system values and post-run heap values.
- Go version, operating system, architecture and timestamp.

Heap sampling runs every 5 ms and can miss short-lived peaks. Heap values are Go runtime measurements, not process RSS or total system memory. The CPU profile covers the index rebuild and graph build; the heap profile is captured after the run and a GC, so it describes retained allocations rather than peak allocations.

## Interpretation

Run on an otherwise idle machine. Compare the same repository commit, Go toolchain, OS and storage type. Use the CPU profile with `go tool pprof` to identify hot functions; use the heap profile to identify retained allocation sources. Do not compare synthetic scale results directly with real repository results.

The command fails if indexing and graph node counts are inconsistent. It reports measured results only; it does not assert that a particular latency or memory threshold has been met.
