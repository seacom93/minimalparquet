<p align="center">
  <img src="logo.png" alt="Minimal Parquet" width="300">
</p>

<p align="center">
  <a href="https://pkg.go.dev/github.com/seacom93/minimalparquet"><img src="https://pkg.go.dev/badge/github.com/seacom93/minimalparquet.svg" alt="Go Reference"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="MIT License"></a>
</p>

minimalparquet writes the fastest, most minimal Parquet possible while still
complying with the Parquet specification and its Modular Encryption extension
(AES-GCM, encrypted-footer mode), using nothing outside the Go standard
library.

The idea is to run minimal Parquet at your ingestion layer. Services emit
small event batches as Parquet messages, encrypted at the point of creation
in plain Go, and your warehouse decrypts, reads and re-encodes them into its
own optimized Parquet downstream. Getting encrypted Parquet out of a Go
service normally means pulling in a heavyweight writer, CGo bindings, or
shelling out to an engine like DuckDB to do the writing for you; this library
instead implements the file format and the encryption itself, so a single
pure-Go dependency covers the whole write path.

Speed and size come from leaving out everything the spec marks optional:
PLAIN encoding, no compression, no statistics, no bloom filters, no
dictionaries, one data page per column chunk. There are no stats to compute,
no dictionaries to build and no codec overhead, so writing is a straight
encode-and-copy, and the file is your data plus a footer of roughly 200
bytes. Those extras exist to speed up queries over big long-lived files;
message-sized Parquet that gets read once and re-encoded doesn't need them.

The output is standard Parquet. DuckDB, Arrow, Spark and other conforming
readers can query it directly. The intended use is small event batches and
message-sized payloads that a downstream warehouse reads and re-encodes into
its own optimized Parquet, not datalake storage. A three-row, five-column
event batch comes out at 537 bytes:

```
┌──────────┬───────┬────────────────────────┬───────┬──────────────────────────────────────┐
│ event_id │ kind  │           at           │ value │               trace_id               │
├──────────┼───────┼────────────────────────┼───────┼──────────────────────────────────────┤
│ 1        │ click │ 2026-07-02 09:00:00+00 │ 0.42  │ 0195b7a4-83fe-7cc3-8000-3f2a51b9c001 │
│ 2        │ view  │ 2026-07-02 09:00:01+00 │ NULL  │ 0195b7a4-83fe-7cc3-8000-3f2a51b9c002 │
│ 3        │ NULL  │ 2026-07-02 09:00:02+00 │ 2.75  │ NULL                                 │
└──────────┴───────┴────────────────────────┴───────┴──────────────────────────────────────┘
```

## Installation

```
go get github.com/seacom93/minimalparquet
```

Requires Go 1.23 or later.

## Usage

```go
import minparquet "github.com/seacom93/minimalparquet"

schema, err := minparquet.NewSchema(
    minparquet.Int64("event_id").Required(),
    minparquet.String("kind"),
    minparquet.TimestampMicros("at", true),
    minparquet.Float64("value"),
)
if err != nil {
    return err
}

f, err := os.Create("events.parquet")
if err != nil {
    return err
}
defer f.Close()

w, err := minparquet.NewWriter(f, schema)
if err != nil {
    return err
}
if err := w.WriteRow(int64(1), "click", time.Now(), 0.42); err != nil {
    return err
}
if err := w.WriteRow(int64(2), nil, time.Now(), nil); err != nil { // nil writes null
    return err
}
if err := w.Close(); err != nil {
    return err
}
```

Then in DuckDB:

```sql
SELECT * FROM read_parquet('events.parquet');
```

Rows can also be written from maps with `WriteRowMap`. Call `Flush` between
batches to start a new row group and bound memory. Any `io.Writer` works; no
seeking is required. A runnable example is in
[`examples/events`](examples/events/main.go), and the full API is documented
at [pkg.go.dev](https://pkg.go.dev/github.com/seacom93/minimalparquet).

## Encryption

The writer supports Parquet Modular Encryption (AES-GCM, encrypted-footer
mode). Data pages and footer metadata, including column names, are encrypted
and authenticated with a single footer key. Reading without the key, or with
the wrong key, fails.

```go
w, err := minparquet.NewWriter(f, schema,
    minparquet.WithEncryption(key)) // 16, 24 or 32-byte AES key
```

```sql
PRAGMA add_parquet_key('k1', '0123456789abcdef0123456789abcdef');
SELECT * FROM read_parquet('events.parquet', encryption_config={footer_key: 'k1'});
```

## Supported types

All Parquet physical types are supported, with the logical type annotations
readers need to map them to SQL types:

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

Columns are nullable by default; chain `.Required()` to forbid nulls.

## Limitations

- Write only. There is no reader.
- Flat schemas only; LIST, MAP and nested groups are not supported.
- No compression or statistics, by design. If you need them, write with this
  library and re-encode in your warehouse, or use a full writer such as
  parquet-go or Arrow.

## Testing

`go test ./...` runs the unit tests: Thrift golden bytes, encoding round
trips, and full-file round trips through an internal test reader.

The integration tests use DuckDB as the reference reader. With the `duckdb`
CLI on PATH (or `MINPARQUET_DUCKDB` pointing at the binary), they verify that
DuckDB reads every supported type, empty files, multi-row-group files and
encrypted files, and can ingest our output and re-emit it with its own
Parquet writer. Last verified against DuckDB v1.5.4.

## License

MIT, see [LICENSE](LICENSE).
