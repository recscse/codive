#!/usr/bin/env python3
"""Generate reproducible synthetic repositories and measure Codive indexing.

Run from a checkout:
  go build -o ./codive .
  python3 benchmarks/scale.py --codive ./codive

The benchmark intentionally measures the public CLI, including graph building.
It records process wall time, sampled peak RSS on Linux, SQLite size and counts,
and end-to-end CLI search latency. Results are measurements, not capacity claims.
"""
from __future__ import annotations

import argparse
import json
import math
import os
from pathlib import Path
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import time


TOKEN = "codivebenchmarktoken"


def linux_rss_bytes(pid: int) -> int | None:
    """Return current RSS from procfs; None on platforms without procfs."""
    try:
        with open(f"/proc/{pid}/status", encoding="ascii") as status:
            for line in status:
                if line.startswith("VmRSS:"):
                    return int(line.split()[1]) * 1024
    except (OSError, ValueError):
        pass
    return None


def run_timed(command: list[str], *, sample_rss: bool = True) -> tuple[float, int | None]:
    started = time.perf_counter()
    process = subprocess.Popen(command, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True)
    peak_rss = 0
    while process.poll() is None:
        if sample_rss:
            current = linux_rss_bytes(process.pid)
            if current is not None:
                peak_rss = max(peak_rss, current)
        time.sleep(0.01)
    stderr = process.stderr.read() if process.stderr else ""
    elapsed = time.perf_counter() - started
    if process.returncode:
        raise RuntimeError(
            f"command failed ({process.returncode}): {' '.join(command)}\n{stderr[-8000:]}"
        )
    return elapsed, peak_rss or None


def write_corpus(root: Path, file_count: int, go_every: int, file_bytes: int) -> None:
    root.mkdir(parents=True, exist_ok=True)
    (root / "go.mod").write_text("module codive-benchmark.local/repository\n\ngo 1.27.0\n", encoding="utf-8")
    payload = (f"{TOKEN} repository indexing search latency symbol extraction benchmark " * 64)
    for i in range(file_count):
        bucket = i // 1000
        directory = root / "src" / f"pkg{bucket:04d}"
        directory.mkdir(parents=True, exist_ok=True)
        if i % go_every == 0:
            package = f"pkg{bucket:04d}"
            body = (
                f"package {package}\n\n"
                f"// {TOKEN} benchmark symbol {i}\n"
                f"func Work{i:07d}(input string) string {{\n"
                f"    return input + \" {TOKEN} {i}\"\n"
                f"}}\n"
            )
            target = directory / f"file_{i:07d}.go"
        else:
            body = f"# {TOKEN} benchmark file {i}\n\n{payload}\n"
            target = directory / f"file_{i:07d}.md"
        encoded = body.encode("utf-8")
        if len(encoded) < file_bytes:
            encoded += (b" benchmark-data" * ((file_bytes - len(encoded)) // 15 + 1))
        target.write_bytes(encoded[:file_bytes])


def db_metrics(db_path: Path) -> dict:
    with sqlite3.connect(db_path) as connection:
        files = connection.execute("SELECT COUNT(*) FROM files").fetchone()[0]
        symbols = connection.execute("SELECT COUNT(*) FROM symbols").fetchone()[0]
        graph_nodes = connection.execute("SELECT COUNT(*) FROM graph_nodes").fetchone()[0]
        graph_edges = connection.execute("SELECT COUNT(*) FROM graph_edges").fetchone()[0]
    size = sum(p.stat().st_size for p in db_path.parent.glob("index.db*") if p.is_file())
    return {
        "indexed_files": files,
        "symbols": symbols,
        "graph_nodes": graph_nodes,
        "graph_edges": graph_edges,
        "sqlite_bytes_including_wal": size,
    }


def percentile(values: list[float], pct: float) -> float:
    ordered = sorted(values)
    if not ordered:
        return 0.0
    index = max(0, math.ceil(pct * len(ordered)) - 1)
    return ordered[index]


def benchmark_size(args, file_count: int, root: Path) -> dict:
    if root.exists():
        shutil.rmtree(root)
    write_corpus(root, file_count, args.go_every, args.file_bytes)

    init_seconds, peak_rss = run_timed([args.codive, "init", str(root)])
    database = root / ".codive" / "index.db"
    if not database.is_file():
        raise RuntimeError(f"Codive did not create expected index: {database}")
    metrics = db_metrics(database)

    search_times = []
    for _ in range(args.search_runs):
        elapsed, _ = run_timed(
            [args.codive, "search", TOKEN, str(root), "--json"],
            sample_rss=False,
        )
        search_times.append(elapsed * 1000)

    added = root / "src" / "incremental" / "added.md"
    added.parent.mkdir(parents=True, exist_ok=True)
    added.write_text(f"{TOKEN} incremental addition\n", encoding="utf-8")
    add_seconds, _ = run_timed([args.codive, "update", str(root)], sample_rss=False)

    deleted = root / "src" / "pkg0000" / "file_0000001.md"
    if deleted.exists():
        deleted.unlink()
        delete_seconds, _ = run_timed([args.codive, "update", str(root)], sample_rss=False)
    else:
        delete_seconds = None

    final_metrics = db_metrics(database)
    return {
        "target_files": file_count,
        "initial_index_seconds": round(init_seconds, 3),
        "sampled_peak_rss_bytes_linux": peak_rss,
        **metrics,
        "search_runs": len(search_times),
        "search_median_ms": round(percentile(search_times, 0.50), 2),
        "search_p95_ms": round(percentile(search_times, 0.95), 2),
        "incremental_add_seconds": round(add_seconds, 3),
        "incremental_delete_seconds": round(delete_seconds, 3) if delete_seconds is not None else None,
        "final_indexed_files_after_incremental_checks": final_metrics["indexed_files"],
    }


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--codive", default="./codive", help="path to a built Codive executable")
    parser.add_argument("--sizes", default="10000,50000,100000", help="comma-separated file counts")
    parser.add_argument("--go-every", type=int, default=50, help="one Go file per N generated files")
    parser.add_argument("--file-bytes", type=int, default=1024, help="target bytes per generated source file")
    parser.add_argument("--search-runs", type=int, default=7)
    parser.add_argument("--workdir", help="directory for generated repositories (default: temporary)")
    parser.add_argument("--keep", action="store_true", help="keep generated repositories")
    args = parser.parse_args()

    binary = shutil.which(args.codive) if os.path.sep not in args.codive else args.codive
    if not binary or not Path(binary).is_file():
        parser.error(f"Codive executable not found: {args.codive}")
    try:
        sizes = [int(value) for value in args.sizes.split(",")]
    except ValueError:
        parser.error("--sizes must be comma-separated positive integers")
    if not sizes or any(value <= 0 for value in sizes):
        parser.error("--sizes must contain positive integers")
    if args.go_every < 1 or args.file_bytes < 128 or args.search_runs < 1:
        parser.error("--go-every and --search-runs must be positive; --file-bytes must be >= 128")
    args.codive = str(Path(binary).resolve())

    base = Path(args.workdir).resolve() if args.workdir else Path(tempfile.mkdtemp(prefix="codive-scale-"))
    base.mkdir(parents=True, exist_ok=True)
    results = []
    try:
        for size in sizes:
            repo = base / f"repo-{size}"
            print(f"Benchmarking {size:,} files in {repo}", file=sys.stderr, flush=True)
            results.append(benchmark_size(args, size, repo))
        report = {
            "benchmark": "codive-scale-v1",
            "platform": sys.platform,
            "codive_executable": args.codive,
            "configuration": {
                "go_file_every": args.go_every,
                "target_file_bytes": args.file_bytes,
                "search_runs": args.search_runs,
            },
            "results": results,
            "notes": [
                "Index duration includes the CLI's graph-build phase.",
                "Peak RSS is sampled from /proc and is available only on Linux; a 10ms polling interval can miss brief spikes.",
                "Search latency is end-to-end CLI latency, including process startup.",
                "Synthetic workload uses one Go file per --go-every files; it is not a substitute for measuring real repositories.",
            ],
        }
        print(json.dumps(report, indent=2))
    finally:
        if not args.keep and not args.workdir:
            shutil.rmtree(base, ignore_errors=True)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
