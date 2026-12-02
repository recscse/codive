# Codive benchmarks

This directory contains separate benchmark tracks:

- `scale.py`: end-to-end indexing, SQLite footprint, search latency, and incremental update measurements on generated repositories.
- `accuracy.py`: compares Codive Go caller data with `gopls` references.
- `agent/tasks.json`: repeatable coding-agent tasks for evaluating repository understanding and change quality.
- `codive bench`: measures intent-search ranking against a repository's own Git history; it is not a large-repository indexing benchmark.

## Scale benchmark

Build Codive from the checkout you want to measure:

```sh
go build -o ./codive .
python3 benchmarks/scale.py --codive ./codive --sizes 1000
```

Run the full scale matrix after the smoke test succeeds:

```sh
python3 benchmarks/scale.py --codive ./codive --sizes 10000,50000,100000 --keep
```

The script creates isolated synthetic repositories and invokes the public CLI. It reports:

- Full `codive init` wall time, including the graph-build phase
- Sampled peak resident memory on Linux (10 ms polling; brief spikes may be missed)
- Indexed file and symbol counts, graph node/edge counts, and SQLite database/WAL size
- Median and p95 end-to-end CLI search latency
- Incremental add and delete update times, plus the final indexed-file count

By default, generated repositories are temporary and removed after the run. Use `--keep` to retain them, or `--workdir PATH` to choose a persistent output directory. The default matrix generates 10k, 50k, and 100k files; use `--sizes 1000` first to validate the environment.

The generated workload uses one Go file per 50 files and Markdown for the remainder. Change this mix with `--go-every`; change average file size with `--file-bytes`; and adjust search repetitions with `--search-runs`.

### Interpreting results

Do not publish a maximum supported repository size from one synthetic run. Repeat on the same machine, record CPU/RAM/storage and Go version, and compare with at least one representative real repository. The synthetic mix does not model every language parser, monorepo layout, generated-code tree, or graph density. In particular, graph construction is included in total init time and has its own memory profile.

A benchmark result is valid only when the indexed file count matches the expected eligible corpus and the incremental checks return the expected final count. Keep the JSON output with the environment details so future changes can be compared against the same baseline.
