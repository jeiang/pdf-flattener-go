# Benchmarks

All numbers are from 29 December 2026 and commit @@COMMIT@@ unless a table says otherwise.

* **Machine**: AMD Ryzen 7 7800X3D (Zen 4, 8 cores, no SMT, 32 KB L1 and 1 MB L2 for each core, 96 MB L3), 93 GB of memory, Linux 7.4.0,
  Go 1.27.5. Nothing else ran, apart from an idle game server that uses about 5% of one core.
* **Corpora**: *govdocs*, 1681 documents of US agencies, 1121 MB, 47,150 pages, many of them scans. *Common Crawl*, 7961
  documents of the web, 12,181 MB, 113,333 pages. See [research.md](research.md#5-corpora).
* **Method**: `bench/speed` holds the documents in memory and flattens all of them in each round. The best round counts for the elapsed time, the
  average for CPU time. `scripts/benchmark.sh CORPORA OUT` measures everything in sections 1, 2, 5, and 6, and `scripts/compare-tools.sh CORPORA` section 3. Raw output
  is in [data](data).

## 1. In short

| in memory, all 8 cores | govdocs | Common Crawl |
|---|---|---|
| elapsed | **0.550 s** | **4.68 s** |
| input | 2.04 GB/s | 2.60 GB/s |
| documents | 3057/s | 1701/s |
| pages | 85,700/s | 24,200/s |
| CPU time, user mode | 4.37 s | 36.92 s |
| CPU time, kernel | 0.04 s | 0.47 s |
| the first working version, elapsed (user mode) | 2.94 s (19.5 s) | 17.1 s (113.8 s) |
| without assembly (`-tags purego`), elapsed | 2.03 s | 15.2 s |

| govdocs, other ways to use it | elapsed |
|---|---|
| one core | 4.05 s |
| one document at a time, 8 cores | 0.97 s |
| from file to file on tmpfs, 8 documents at a time | 0.62 s |
| from file to file on btrfs, 8 documents at a time | 0.70 s |

Documents that need no conversion only cost their structure: 657 of them (48 MB, 6045 pages) take 21.2 ms on one core and 3.0 ms on eight, which is 2.2 and 16
GB/s, or 33 us for each on one core.
