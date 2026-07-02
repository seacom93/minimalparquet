<p align="center">
  <img src="logo.png" alt="Minimal Parquet" width="300">
</p>

A dependency-free Parquet **writer** for Go that produces the smallest legal
Parquet files — small event batches and parquet-style messages that DuckDB (or
any conforming reader) can query directly and ingest into a warehouse's own
storage format.

The format is implemented from scratch — file layout, Thrift compact-protocol
metadata, page encodings, modular encryption. No Arrow, no parquet-go, no
codegen, no CGo. Just the standard library.

```
┌──────────┬───────┬────────────────────────┬───────┬──────────────────────────────────────┐
│ event_id │ kind  │           at           │ value │               trace_id               │
├──────────┼───────┼────────────────────────┼───────┼──────────────────────────────────────┤
│ 1        │ click │ 2026-07-02 09:00:00+00 │ 0.42  │ 0195b7a4-83fe-7cc3-8000-3f2a51b9c001 │
│ 2        │ view  │ 2026-07-02 09:00:01+00 │ NULL  │ 0195b7a4-83fe-7cc3-8000-3f2a51b9c002 │
│ 3        │ NULL  │ 2026-07-02 09:00:02+00 │ 2.75  │ NULL                                 │
└──────────┴───────┴────────────────────────┴───────┴──────────────────────────────────────┘
```

That's DuckDB reading a **537-byte** file written by this library (931 bytes
with AES-256 encryption).

## Fast by Exclusion

It works fast by excluding everything the Parquet spec marks optional:
statistics (min/max/null counts), compression, bloom filters, column/offset
page indexes, dictionary encoding, page CRCs, column orders, key-value
metadata, and data page v2 — leaving PLAIN encoding and one uncompressed data
page per column chunk. No stats to compute, no dictionaries to build, no codec
CPU: writing is a straight encode-and-copy, and the file is your data plus a
~200-byte footer.

This is deliberately **not** a datalake writer. Write small messages with it,
let your warehouse read them and re-encode into its own optimized Parquet.

## Install

```
go get github.com/seacom93/minimalparquet
```

## Usage

```go
import minparquet "github.com/seacom93/minimalparquet"

schema, err := minparquet.NewSchema(
    minparquet.Int64("event_id").Required(),
    minparquet.String("kind"),
    minparquet.TimestampMicros("at", true),
    minparquet.Float64("value"),
)
if err != nil { ... }

f, _ := os.Create("events.parquet")
w, err := minparquet.NewWriter(f, schema)
if err != nil { ... }

w.WriteRow(int64(1), "click", time.Now(), 0.42)
w.WriteRow(int64(2), nil, time.Now(), nil) // nil => null
if err := w.Close(); err != nil { ... }
f.Close()
```

Query it:

```sql
SELECT * FROM read_parquet('events.parquet');
```

A runnable version lives in [`examples/events`](examples/events/main.go).
Rows can also be written from maps with `WriteRowMap`; call `Flush` between
batches to bound memory with multiple row groups. Any `io.Writer` works — no
seeking required.

## Encryption

Parquet Modular Encryption (AES-GCM, encrypted-footer mode): pages **and**
footer metadata are encrypted and authenticated — column names included.
Reading without the key, or with the wrong key, fails authentication.

```go
w, err := minparquet.NewWriter(f, schema,
    minparquet.WithEncryption(key)) // 16/24/32-byte AES key
```

```sql
PRAGMA add_parquet_key('k1', '0123456789abcdef0123456789abcdef');
SELECT * FROM read_parquet('events.parquet', encryption_config={footer_key: 'k1'});
```

## Column Types

Every Parquet physical type is supported, with the logical annotations DuckDB
needs to surface real SQL types:

| Constructor | Parquet | DuckDB |
|---|---|---|
| `Bool` | BOOLEAN | BOOLEAN |
| `Int8/16/32/64`, `Uint8/16/32/64` | INT32/INT64 + INTEGER(w) | TINYINT … UBIGINT |
| `Float32`, `Float64` | FLOAT, DOUBLE | FLOAT, DOUBLE |
| `String` | BYTE_ARRAY (STRING) | VARCHAR |
| `Binary` | BYTE_ARRAY | BLOB |
| `JSON` | BYTE_ARRAY (JSON) | JSON |
| `Date` | INT32 (DATE) | DATE |
| `TimestampMillis/Micros/Nanos(name, utc)` | INT64 (TIMESTAMP) | TIMESTAMP / TIMESTAMPTZ / TIMESTAMP_NS |
| `TimeMillis`, `TimeMicros` | INT32/INT64 (TIME) | TIME |
| `Decimal(name, p, s)` | INT32 / INT64 / FLBA (DECIMAL) | DECIMAL(p,s) |
| `UUID` | FLBA(16) (UUID) | UUID |
| `Fixed(name, n)` | FLBA(n) | BLOB |
| `Int96` | INT96 (legacy) | TIMESTAMP |
| `Float16` | FLBA(2) (FLOAT16) | FLOAT |

Columns are nullable by default; chain `.Required()` to forbid nulls. Schemas
are flat — no LIST/MAP nesting (by design: these are messages, not lakes).

## Testing

`go test ./...` runs the unit suite: Thrift golden bytes, encoding round
trips, and full-file round trips through an internal test-only reader.

The acceptance suite is DuckDB itself. With the `duckdb` CLI on PATH (or
`MINPARQUET_DUCKDB` pointing at it), the integration tests verify that DuckDB
reads every supported type, empty files, multi-row-group files, and encrypted
files — and can `CREATE TABLE ... AS` from our output and re-emit it with its
own Parquet writer. Verified against DuckDB v1.5.4.
