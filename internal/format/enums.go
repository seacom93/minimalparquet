// Package format defines the Parquet metadata structures minimal-parquet writes
// and their Thrift compact-protocol serialization. Field IDs mirror
// parquet.thrift from https://github.com/apache/parquet-format.
package format

// Type is the Parquet physical type.
type Type = int32

const (
	TypeBoolean           Type = 0
	TypeInt32             Type = 1
	TypeInt64             Type = 2
	TypeInt96             Type = 3
	TypeFloat             Type = 4
	TypeDouble            Type = 5
	TypeByteArray         Type = 6
	TypeFixedLenByteArray Type = 7
)

// Encoding values (subset used by this writer).
const (
	EncodingPlain int32 = 0
	EncodingRLE   int32 = 3
)

// CompressionCodec values.
const CodecUncompressed int32 = 0

// FieldRepetitionType values.
const (
	RepetitionRequired int32 = 0
	RepetitionOptional int32 = 1
	RepetitionRepeated int32 = 2
)

// PageType values.
const PageTypeData int32 = 0

// ConvertedType values (legacy logical annotations, written alongside
// LogicalType for compatibility with older readers).
const (
	ConvertedUTF8            int32 = 0
	ConvertedDecimal         int32 = 5
	ConvertedDate            int32 = 6
	ConvertedTimeMillis      int32 = 7
	ConvertedTimeMicros      int32 = 8
	ConvertedTimestampMillis int32 = 9
	ConvertedTimestampMicros int32 = 10
	ConvertedUint8           int32 = 11
	ConvertedUint16          int32 = 12
	ConvertedUint32          int32 = 13
	ConvertedUint64          int32 = 14
	ConvertedInt8            int32 = 15
	ConvertedInt16           int32 = 16
	ConvertedInt32           int32 = 17
	ConvertedInt64           int32 = 18
	ConvertedJSON            int32 = 19
)

// TimeUnit identifies the TimeUnit union variant by its Thrift field ID.
type TimeUnit int16

const (
	UnitMillis TimeUnit = 1
	UnitMicros TimeUnit = 2
	UnitNanos  TimeUnit = 3
)

// Encryption module types (AES-GCM AAD suffix), per Encryption.md.
const (
	ModuleFooter         byte = 0
	ModuleColumnMetaData byte = 1
	ModuleDataPage       byte = 2
	ModuleDataPageHeader byte = 4
)
