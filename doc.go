// Package minparquet writes Parquet files using only the Go standard
// library.
//
// The files it produces are deliberately minimal: PLAIN encoding, no
// compression, no statistics, no bloom filters, no dictionaries, and one
// data page per column chunk. This keeps the writer small and the files
// close to the size of the raw data. The output is standard Parquet and can
// be read by DuckDB, Arrow, Spark, and other conforming readers.
//
// The intended use is small event batches and message-sized payloads that a
// downstream warehouse reads and re-encodes, not long-lived datalake
// storage.
//
// # Schemas
//
// A schema is a flat, ordered list of columns. Columns are declared with the
// typed constructors and are nullable unless marked Required:
//
//	schema, err := minparquet.NewSchema(
//	    minparquet.Int64("id").Required(),
//	    minparquet.String("name"),
//	    minparquet.TimestampMicros("created", true),
//	)
//
// Nested types (LIST, MAP, groups) are not supported.
//
// # Writing
//
// NewWriter writes to any io.Writer; no seeking is needed. Rows are appended
// with WriteRow (values in schema order, nil for null) or WriteRowMap. Close
// writes the file footer and must be called for the file to be valid. Flush
// may be called between batches to start a new row group and bound memory.
//
//	w, err := minparquet.NewWriter(f, schema)
//	err = w.WriteRow(int64(1), "alice", time.Now())
//	err = w.Close()
//
// A Writer is not safe for concurrent use.
//
// # Value types
//
// WriteRow accepts natural Go values and converts them to the column's
// physical type, returning an error on mismatch or overflow:
//
//   - Bool: bool
//   - Int*/Uint*: any Go integer type, range-checked against the column width
//   - Float32/Float64: float32 or float64
//   - String, JSON: string or []byte
//   - Binary: []byte or string
//   - Date: time.Time or an integer count of days since the Unix epoch
//   - Timestamp*: time.Time or int64 in the column's unit
//   - Time*: integer milliseconds or microseconds since midnight
//   - Decimal: integer unscaled value; *big.Int or big-endian []byte for
//     precision above 18
//   - UUID: [16]byte, 16-byte []byte, or canonical string form
//   - Fixed: []byte or string of exactly the declared length
//   - Int96: time.Time or a raw [12]byte value
//   - Float16: uint16 holding IEEE 754 half-precision bits
//
// # Encryption
//
// WithEncryption enables Parquet Modular Encryption (AES-GCM,
// encrypted-footer mode). Data pages and footer metadata, including column
// names, are encrypted and authenticated with a single footer key. DuckDB
// reads these files after registering the key with PRAGMA add_parquet_key.
package minparquet
