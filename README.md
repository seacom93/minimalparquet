# minimal-parquet

A minimal, dependency-free Parquet **writer** in Go (stdlib only). It produces
small Parquet files — event batches, parquet-style messages — that DuckDB and
any conforming reader can query and re-ingest into a data warehouse's own
storage format.

It works fast by excluding everything the Parquet spec marks optional:
statistics (min/max/null counts), compression, bloom filters, column/offset
page indexes, dictionary encoding, page CRCs, column orders, key-value
metadata, and data page v2 — leaving PLAIN encoding and one uncompressed data
page per column chunk. No stats to compute, no dictionaries to build, no
codec CPU: writing is a straight encode-and-copy, and the file is your data
plus a ~200-byte footer (a 3-row, 5-column event batch is ~540 bytes).
Optional AES-GCM modular encryption (Parquet Modular Encryption,
encrypted-footer mode) is supported and readable by DuckDB.

The Parquet format — file layout, Thrift compact-protocol metadata, page
encodings — is implemented from scratch; this is not a wrapper around DuckDB,
Arrow, or parquet-go.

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

### Encryption

```go
w, err := minparquet.NewWriter(f, schema,
    minparquet.WithEncryption([]byte("0123456789abcdef0123456789abcdef"))) // 16/24/32-byte AES key
```

```sql
PRAGMA add_parquet_key('k1', '0123456789abcdef0123456789abcdef');
SELECT * FROM read_parquet('events.parquet', encryption_config={footer_key: 'k1'});
```

Pages and footer are AES-256-GCM encrypted per the Parquet Modular Encryption
spec (AES_GCM_V1, encrypted-footer mode, uniform footer key); reading without
the key, or with the wrong key, fails authentication.

## Column types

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
are flat (no LIST/MAP nesting). Rows can also be written from maps with
`WriteRowMap`; call `Flush` between batches to start a new row group.

## Testing

`go test ./...` runs the unit suite (Thrift golden bytes, encoding round
trips, an internal test-only reader). If the `duckdb` CLI is on PATH — or
`MINPARQUET_DUCKDB` points at it — the integration suite also verifies that
DuckDB reads every supported type, empty files, multi-row-group files, and
encrypted files (correct key works; missing or wrong key fails), and can
ingest and re-emit our output with its own Parquet writer.
