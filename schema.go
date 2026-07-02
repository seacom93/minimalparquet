// Package minparquet writes minimal Parquet files: PLAIN encoding, no
// compression, no statistics, one data page per column chunk — small files
// that any conforming reader (DuckDB in particular) can query. Optional
// AES-GCM modular encryption is supported via WithEncryption.
package minparquet

import (
	"fmt"
	"math"

	"github.com/seacom93/minimalparquet/internal/format"
)

// kind drives Go-value coercion in the writer. It is finer-grained than the
// physical type because several logical types share a physical type.
type kind int

const (
	kindBool kind = iota
	kindInt32
	kindInt64
	kindFloat32
	kindFloat64
	kindByteArray // raw binary and strings
	kindFixed
	kindInt96
	kindDate
	kindTimestamp
	kindTime32 // TIME(MILLIS), INT32
	kindTime64 // TIME(MICROS), INT64
	kindDecimal32
	kindDecimal64
	kindDecimalFixed
	kindUUID
	kindFloat16
)

// Column describes a single leaf column. Construct with the typed helpers
// (Bool, Int64, String, ...) and chain Required if the column must not
// contain nulls; columns are nullable by default.
type Column struct {
	name       string
	physical   format.Type
	logical    *format.LogicalType
	converted  *int32
	typeLength int32 // FIXED_LEN_BYTE_ARRAY only
	precision  int32 // DECIMAL only
	scale      int32 // DECIMAL only
	required   bool
	kind       kind
	tsUnitNS   int64 // TIMESTAMP: nanoseconds per stored unit
	err        error // deferred constructor error, surfaced by NewSchema
}

// Required marks the column as non-nullable (Parquet REQUIRED repetition).
func (c *Column) Required() *Column {
	c.required = true
	return c
}

// Name returns the column name.
func (c *Column) Name() string { return c.name }

func newCol(name string, physical format.Type, k kind) *Column {
	return &Column{name: name, physical: physical, kind: k}
}

func i32ptr(v int32) *int32 { return &v }

// Bool declares a BOOLEAN column.
func Bool(name string) *Column { return newCol(name, format.TypeBoolean, kindBool) }

func intCol(name string, physical format.Type, k kind, bitWidth int8, signed bool, converted int32) *Column {
	c := newCol(name, physical, k)
	c.logical = &format.LogicalType{Kind: format.LogicalInteger, BitWidth: bitWidth, IsSigned: signed}
	c.converted = i32ptr(converted)
	return c
}

// Int8 declares an INT32 column annotated as an 8-bit signed integer.
func Int8(name string) *Column {
	return intCol(name, format.TypeInt32, kindInt32, 8, true, format.ConvertedInt8)
}

// Int16 declares an INT32 column annotated as a 16-bit signed integer.
func Int16(name string) *Column {
	return intCol(name, format.TypeInt32, kindInt32, 16, true, format.ConvertedInt16)
}

// Int32 declares an INT32 column.
func Int32(name string) *Column {
	return intCol(name, format.TypeInt32, kindInt32, 32, true, format.ConvertedInt32)
}

// Int64 declares an INT64 column.
func Int64(name string) *Column {
	return intCol(name, format.TypeInt64, kindInt64, 64, true, format.ConvertedInt64)
}

// Uint8 declares an INT32 column annotated as an 8-bit unsigned integer.
func Uint8(name string) *Column {
	return intCol(name, format.TypeInt32, kindInt32, 8, false, format.ConvertedUint8)
}

// Uint16 declares an INT32 column annotated as a 16-bit unsigned integer.
func Uint16(name string) *Column {
	return intCol(name, format.TypeInt32, kindInt32, 16, false, format.ConvertedUint16)
}

// Uint32 declares an INT32 column annotated as a 32-bit unsigned integer.
func Uint32(name string) *Column {
	return intCol(name, format.TypeInt32, kindInt32, 32, false, format.ConvertedUint32)
}

// Uint64 declares an INT64 column annotated as a 64-bit unsigned integer.
func Uint64(name string) *Column {
	return intCol(name, format.TypeInt64, kindInt64, 64, false, format.ConvertedUint64)
}

// Float32 declares a FLOAT column.
func Float32(name string) *Column { return newCol(name, format.TypeFloat, kindFloat32) }

// Float64 declares a DOUBLE column.
func Float64(name string) *Column { return newCol(name, format.TypeDouble, kindFloat64) }

// String declares a UTF-8 string column (BYTE_ARRAY with STRING annotation).
func String(name string) *Column {
	c := newCol(name, format.TypeByteArray, kindByteArray)
	c.logical = &format.LogicalType{Kind: format.LogicalString}
	c.converted = i32ptr(format.ConvertedUTF8)
	return c
}

// Binary declares an unannotated BYTE_ARRAY column (BLOB in DuckDB).
func Binary(name string) *Column { return newCol(name, format.TypeByteArray, kindByteArray) }

// JSON declares a BYTE_ARRAY column annotated as JSON.
func JSON(name string) *Column {
	c := newCol(name, format.TypeByteArray, kindByteArray)
	c.logical = &format.LogicalType{Kind: format.LogicalJSON}
	c.converted = i32ptr(format.ConvertedJSON)
	return c
}

// Date declares an INT32 column annotated as DATE (days since Unix epoch).
// Accepts time.Time or integer day counts.
func Date(name string) *Column {
	c := newCol(name, format.TypeInt32, kindDate)
	c.logical = &format.LogicalType{Kind: format.LogicalDate}
	c.converted = i32ptr(format.ConvertedDate)
	return c
}

func timestampCol(name string, unit format.TimeUnit, utc bool, nsPerUnit int64, converted int32) *Column {
	c := newCol(name, format.TypeInt64, kindTimestamp)
	c.logical = &format.LogicalType{Kind: format.LogicalTimestamp, IsAdjustedToUTC: utc, Unit: unit}
	if converted >= 0 {
		c.converted = i32ptr(converted)
	}
	c.tsUnitNS = nsPerUnit
	return c
}

// TimestampMillis declares an INT64 TIMESTAMP(MILLIS) column. utc selects
// isAdjustedToUTC (instant semantics; DuckDB reads it as TIMESTAMP WITH TIME
// ZONE). Accepts time.Time or int64 milliseconds since epoch.
func TimestampMillis(name string, utc bool) *Column {
	return timestampCol(name, format.UnitMillis, utc, int64(1e6), format.ConvertedTimestampMillis)
}

// TimestampMicros declares an INT64 TIMESTAMP(MICROS) column.
func TimestampMicros(name string, utc bool) *Column {
	return timestampCol(name, format.UnitMicros, utc, 1e3, format.ConvertedTimestampMicros)
}

// TimestampNanos declares an INT64 TIMESTAMP(NANOS) column. There is no
// legacy ConvertedType for nanoseconds; only the LogicalType is written.
func TimestampNanos(name string, utc bool) *Column {
	return timestampCol(name, format.UnitNanos, utc, 1, -1)
}

// TimeMillis declares an INT32 TIME(MILLIS) column: milliseconds since
// midnight, local semantics (isAdjustedToUTC=false, so DuckDB reads plain
// TIME). No legacy ConvertedType is written: TIME_MILLIS implies UTC-adjusted
// semantics, which would contradict the logical annotation.
func TimeMillis(name string) *Column {
	c := newCol(name, format.TypeInt32, kindTime32)
	c.logical = &format.LogicalType{Kind: format.LogicalTime, Unit: format.UnitMillis}
	return c
}

// TimeMicros declares an INT64 TIME(MICROS) column: microseconds since
// midnight, local semantics (see TimeMillis).
func TimeMicros(name string) *Column {
	c := newCol(name, format.TypeInt64, kindTime64)
	c.logical = &format.LogicalType{Kind: format.LogicalTime, Unit: format.UnitMicros}
	return c
}

// Decimal declares a DECIMAL(precision, scale) column. The physical type is
// chosen by precision: INT32 (≤9), INT64 (≤18), else minimal-width
// FIXED_LEN_BYTE_ARRAY. Values are unscaled integers: int types, or *big.Int
// / big-endian two's-complement []byte for the fixed-width form.
func Decimal(name string, precision, scale int32) *Column {
	var c *Column
	switch {
	case precision <= 0 || scale < 0 || scale > precision:
		c = newCol(name, format.TypeInt32, kindDecimal32)
		c.err = fmt.Errorf("minparquet: column %q: invalid DECIMAL(%d,%d)", name, precision, scale)
	case precision <= 9:
		c = newCol(name, format.TypeInt32, kindDecimal32)
	case precision <= 18:
		c = newCol(name, format.TypeInt64, kindDecimal64)
	default:
		c = newCol(name, format.TypeFixedLenByteArray, kindDecimalFixed)
		c.typeLength = decimalFixedLen(precision)
	}
	c.precision, c.scale = precision, scale
	c.logical = &format.LogicalType{Kind: format.LogicalDecimal, Precision: precision, Scale: scale}
	c.converted = i32ptr(format.ConvertedDecimal)
	return c
}

// decimalFixedLen returns the smallest byte length whose signed
// two's-complement range covers `precision` decimal digits.
func decimalFixedLen(precision int32) int32 {
	for n := int32(1); ; n++ {
		if int32(float64(8*n-1)*math.Log10(2)) >= precision {
			return n
		}
	}
}

// UUID declares a FIXED_LEN_BYTE_ARRAY(16) column annotated as UUID.
// Accepts [16]byte, 16-byte []byte, or the canonical string form.
func UUID(name string) *Column {
	c := newCol(name, format.TypeFixedLenByteArray, kindUUID)
	c.typeLength = 16
	c.logical = &format.LogicalType{Kind: format.LogicalUUID}
	return c
}

// Fixed declares an unannotated FIXED_LEN_BYTE_ARRAY(n) column.
func Fixed(name string, n int32) *Column {
	c := newCol(name, format.TypeFixedLenByteArray, kindFixed)
	c.typeLength = n
	if n <= 0 {
		c.err = fmt.Errorf("minparquet: column %q: fixed length must be positive, got %d", name, n)
	}
	return c
}

// Int96 declares an INT96 column (deprecated legacy timestamp; prefer
// TimestampMicros). Accepts time.Time or a raw [12]byte value.
func Int96(name string) *Column { return newCol(name, format.TypeInt96, kindInt96) }

// Float16 declares a FIXED_LEN_BYTE_ARRAY(2) column annotated as FLOAT16.
// Accepts the raw IEEE 754 half-precision bits as uint16.
func Float16(name string) *Column {
	c := newCol(name, format.TypeFixedLenByteArray, kindFloat16)
	c.typeLength = 2
	c.logical = &format.LogicalType{Kind: format.LogicalFloat16}
	return c
}

// Schema is an ordered set of leaf columns (flat; no nesting).
type Schema struct {
	cols []*Column
}

// NewSchema validates the columns and assembles a schema.
func NewSchema(cols ...*Column) (*Schema, error) {
	if len(cols) == 0 {
		return nil, fmt.Errorf("minparquet: schema needs at least one column")
	}
	seen := make(map[string]bool, len(cols))
	for _, c := range cols {
		if c.err != nil {
			return nil, c.err
		}
		if c.name == "" {
			return nil, fmt.Errorf("minparquet: column name must not be empty")
		}
		if seen[c.name] {
			return nil, fmt.Errorf("minparquet: duplicate column name %q", c.name)
		}
		seen[c.name] = true
	}
	return &Schema{cols: cols}, nil
}

// elements builds the flat SchemaElement list: root group + one leaf per column.
func (s *Schema) elements() []format.SchemaElement {
	out := make([]format.SchemaElement, 0, len(s.cols)+1)
	out = append(out, format.SchemaElement{
		Name:           "schema",
		RepetitionType: i32ptr(format.RepetitionRequired),
		NumChildren:    i32ptr(int32(len(s.cols))),
	})
	for _, c := range s.cols {
		rep := format.RepetitionOptional
		if c.required {
			rep = format.RepetitionRequired
		}
		el := format.SchemaElement{
			Type:           i32ptr(c.physical),
			RepetitionType: i32ptr(rep),
			Name:           c.name,
			ConvertedType:  c.converted,
			Logical:        c.logical,
		}
		if c.physical == format.TypeFixedLenByteArray {
			el.TypeLength = i32ptr(c.typeLength)
		}
		if c.kind == kindDecimal32 || c.kind == kindDecimal64 || c.kind == kindDecimalFixed {
			el.Scale = i32ptr(c.scale)
			el.Precision = i32ptr(c.precision)
		}
		out = append(out, el)
	}
	return out
}
