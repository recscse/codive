# Large-repository scale benchmark

Codive's large-repository benchmark generates deterministic Python source fixtures and runs the real scanner, streaming index rebuild, incremental sync, and SQLite FTS query path. It is separate from the output-size comparison in [BENCHMARK_REPORT.md](BENCHMARK_REPORT.md).

## Run

From the repository root:

\`\`\`sh
go run ./scripts/scale_bench -sizes 10000,50000,100000 -file-bytes 1024 -search-runs 25 -output scale-benchmark.json
\`\`\`

For a quick smoke run:

\`\`\`sh
go run ./scripts/scale_bench -sizes 1000 -file-bytes 512 -search-runs 5
\`\`\`

The default run generates 10k, 50k, and 100k files at approximately 1 KiB each. It writes fixtures to temporary directories and removes them after each size. The index is kept inside each fixture's \`.codive\` directory and is also removed at the end.

## Metrics

Each JSON result includes:

- \`full_rebuild_ms\`: elapsed time for scanner traversal, parsing, and the atomic streaming SQLite rebuild.
- \`peak_heap_alloc_bytes\` and \`peak_heap_sys_bytes\`: highest Go heap values sampled every 5 ms during the full rebuild. These are Go runtime heap measurements, **not process RSS**.
- \`incremental_sync_ms\`: elapsed time to scan the complete fixture and apply modifications to 1% of files.
- \`incremental_changed_files\`: the number of changed file records reported by the scanner.
- \`search_median_ms\` and \`search_p95_ms\`: warm FTS query latency over the requested sample count. Each query returns at most 20 paths matching \`codivebenchmark\`.
- \`database_bytes\`: main SQLite database size after a WAL truncate checkpoint; excludes transient WAL/SHM files.
- \`indexed_files\`, \`indexed_symbols\`, and \`source_bytes\`: correctness and fixture-size counters.

The harness fails if the full rebuild does not index the exact requested file count. It does not silently convert failed indexing into a performance result.

## Interpretation and limits

- Run on an otherwise idle machine and record the OS, architecture, Go version, and storage type when comparing results.
- Compare runs on the same machine and Go toolchain. Cold filesystem cache and warm filesystem cache results are not interchangeable.
- The generated fixture is intentionally regular and is not a substitute for measuring representative customer repositories with mixed languages, large files, deep trees, and real ignore rules.
- The heap sampler can miss short-lived allocation peaks and does not measure native memory, kernel page cache, or total process RSS.
- This harness does not benchmark graph construction or real coding-agent task completion. Those remain separate validation work.
- No scale results are claimed by the presence of this harness. Publish measured output only after the run completes and the environment is recorded.

