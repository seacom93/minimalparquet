package format

import "github.com/seacom93/minimalparquet/internal/thrift"

// LogicalKind selects the LogicalType union variant. The constant values are
// the Thrift field IDs of the union variants in parquet.thrift.
type LogicalKind int16

const (
	LogicalNone      LogicalKind = 0
	LogicalString    LogicalKind = 1
	LogicalDecimal   LogicalKind = 5
	LogicalDate      LogicalKind = 6
	LogicalTime      LogicalKind = 7
	LogicalTimestamp LogicalKind = 8
	LogicalInteger   LogicalKind = 10
	LogicalJSON      LogicalKind = 12
	LogicalUUID      LogicalKind = 14
	LogicalFloat16   LogicalKind = 15
)

// LogicalType is the LogicalType union. Only the fields relevant to Kind are
// consulted during serialization.
type LogicalType struct {
	Kind            LogicalKind
	Scale           int32 // DECIMAL
	Precision       int32 // DECIMAL
	BitWidth        int8  // INTEGER
	IsSigned        bool  // INTEGER
	IsAdjustedToUTC bool  // TIME, TIMESTAMP
	Unit            TimeUnit
}

// writeEmptyStructField writes `field id: EmptyStruct {}`.
func writeEmptyStructField(e *thrift.Encoder, id int16) {
	e.StructField(id)
	e.StructBegin()
	e.StructEnd()
}

func (l *LogicalType) write(e *thrift.Encoder) {
	e.StructBegin()
	switch l.Kind {
	case LogicalDecimal:
		e.StructField(int16(l.Kind))
		e.StructBegin()
		e.I32Field(1, l.Scale)
		e.I32Field(2, l.Precision)
		e.StructEnd()
	case LogicalTime, LogicalTimestamp:
		e.StructField(int16(l.Kind))
		e.StructBegin()
		e.BoolField(1, l.IsAdjustedToUTC)
		e.StructField(2) // unit: TimeUnit union
		e.StructBegin()
		writeEmptyStructField(e, int16(l.Unit))
		e.StructEnd()
		e.StructEnd()
	case LogicalInteger:
		e.StructField(int16(l.Kind))
		e.StructBegin()
		e.ByteField(1, l.BitWidth)
		e.BoolField(2, l.IsSigned)
		e.StructEnd()
	default: // STRING, DATE, JSON, UUID, FLOAT16: empty variant structs
		writeEmptyStructField(e, int16(l.Kind))
	}
	e.StructEnd()
}

// SchemaElement mirrors parquet.thrift SchemaElement. Pointer fields are
// Thrift-optional and omitted when nil.
type SchemaElement struct {
	Type           *Type        // 1
	TypeLength     *int32       // 2, FIXED_LEN_BYTE_ARRAY only
	RepetitionType *int32       // 3
	Name           string       // 4, required
	NumChildren    *int32       // 5, root only
	ConvertedType  *int32       // 6
	Scale          *int32       // 7, DECIMAL only
	Precision      *int32       // 8, DECIMAL only
	Logical        *LogicalType // 10
}

func (s *SchemaElement) write(e *thrift.Encoder) {
	e.StructBegin()
	if s.Type != nil {
		e.I32Field(1, *s.Type)
	}
	if s.TypeLength != nil {
		e.I32Field(2, *s.TypeLength)
	}
	if s.RepetitionType != nil {
		e.I32Field(3, *s.RepetitionType)
	}
	e.StringField(4, s.Name)
	if s.NumChildren != nil {
		e.I32Field(5, *s.NumChildren)
	}
	if s.ConvertedType != nil {
		e.I32Field(6, *s.ConvertedType)
	}
	if s.Scale != nil {
		e.I32Field(7, *s.Scale)
	}
	if s.Precision != nil {
		e.I32Field(8, *s.Precision)
	}
	if s.Logical != nil {
		e.StructField(10)
		s.Logical.write(e)
	}
	e.StructEnd()
}

// ColumnMetaData mirrors parquet.thrift ColumnMetaData (required fields only;
// no statistics, no bloom filters, no encoding stats).
type ColumnMetaData struct {
	Type                  Type     // 1
	Encodings             []int32  // 2
	PathInSchema          []string // 3
	Codec                 int32    // 4
	NumValues             int64    // 5
	TotalUncompressedSize int64    // 6
	TotalCompressedSize   int64    // 7
	DataPageOffset        int64    // 9
}

func (c *ColumnMetaData) write(e *thrift.Encoder) {
	e.StructBegin()
	e.I32Field(1, c.Type)
	e.ListField(2, thrift.TI32, len(c.Encodings))
	for _, enc := range c.Encodings {
		e.ElemI32(enc)
	}
	e.ListField(3, thrift.TBinary, len(c.PathInSchema))
	for _, p := range c.PathInSchema {
		e.ElemString(p)
	}
	e.I32Field(4, c.Codec)
	e.I64Field(5, c.NumValues)
	e.I64Field(6, c.TotalUncompressedSize)
	e.I64Field(7, c.TotalCompressedSize)
	e.I64Field(9, c.DataPageOffset)
	e.StructEnd()
}

// ColumnChunk mirrors parquet.thrift ColumnChunk.
type ColumnChunk struct {
	FileOffset int64          // 2, required but deprecated; we write 0
	Meta       ColumnMetaData // 3
	// EncryptedWithFooterKey emits crypto_metadata (field 8) as the
	// ENCRYPTION_WITH_FOOTER_KEY union variant.
	EncryptedWithFooterKey bool
}

func (c *ColumnChunk) write(e *thrift.Encoder) {
	e.StructBegin()
	e.I64Field(2, c.FileOffset)
	e.StructField(3)
	c.Meta.write(e)
	if c.EncryptedWithFooterKey {
		e.StructField(8) // crypto_metadata: ColumnCryptoMetaData union
		e.StructBegin()
		writeEmptyStructField(e, 1) // ENCRYPTION_WITH_FOOTER_KEY {}
		e.StructEnd()
	}
	e.StructEnd()
}

// RowGroup mirrors parquet.thrift RowGroup (required fields only).
type RowGroup struct {
	Columns       []ColumnChunk // 1
	TotalByteSize int64         // 2
	NumRows       int64         // 3
}

func (r *RowGroup) write(e *thrift.Encoder) {
	e.StructBegin()
	e.ListField(1, thrift.TStruct, len(r.Columns))
	for i := range r.Columns {
		r.Columns[i].write(e)
	}
	e.I64Field(2, r.TotalByteSize)
	e.I64Field(3, r.NumRows)
	e.StructEnd()
}

// FileMetaData mirrors parquet.thrift FileMetaData.
type FileMetaData struct {
	Version   int32           // 1
	Schema    []SchemaElement // 2
	NumRows   int64           // 3
	RowGroups []RowGroup      // 4
	CreatedBy string          // 6, omitted when empty
}

// Marshal serializes the footer to Thrift compact bytes.
func (f *FileMetaData) Marshal() []byte {
	e := &thrift.Encoder{}
	e.StructBegin()
	e.I32Field(1, f.Version)
	e.ListField(2, thrift.TStruct, len(f.Schema))
	for i := range f.Schema {
		f.Schema[i].write(e)
	}
	e.I64Field(3, f.NumRows)
	e.ListField(4, thrift.TStruct, len(f.RowGroups))
	for i := range f.RowGroups {
		f.RowGroups[i].write(e)
	}
	if f.CreatedBy != "" {
		e.StringField(6, f.CreatedBy)
	}
	e.StructEnd()
	return e.Bytes()
}

// DataPageHeader mirrors parquet.thrift DataPageHeader (v1, no statistics).
type DataPageHeader struct {
	NumValues        int32 // 1
	Encoding         int32 // 2
	DefLevelEncoding int32 // 3
	RepLevelEncoding int32 // 4
}

// PageHeader mirrors parquet.thrift PageHeader for a v1 data page.
type PageHeader struct {
	UncompressedPageSize int32 // 2
	CompressedPageSize   int32 // 3
	DataPage             DataPageHeader
}

// Marshal serializes the page header to Thrift compact bytes.
func (p *PageHeader) Marshal() []byte {
	e := &thrift.Encoder{}
	e.StructBegin()
	e.I32Field(1, PageTypeData)
	e.I32Field(2, p.UncompressedPageSize)
	e.I32Field(3, p.CompressedPageSize)
	e.StructField(5)
	e.StructBegin()
	e.I32Field(1, p.DataPage.NumValues)
	e.I32Field(2, p.DataPage.Encoding)
	e.I32Field(3, p.DataPage.DefLevelEncoding)
	e.I32Field(4, p.DataPage.RepLevelEncoding)
	e.StructEnd()
	e.StructEnd()
	return e.Bytes()
}

// FileCryptoMetaData mirrors parquet.thrift FileCryptoMetaData, fixed to the
// AES_GCM_V1 algorithm with no AAD prefix and no key metadata.
type FileCryptoMetaData struct {
	AadFileUnique []byte
}

// Marshal serializes the crypto metadata to Thrift compact bytes.
func (f *FileCryptoMetaData) Marshal() []byte {
	e := &thrift.Encoder{}
	e.StructBegin()
	e.StructField(1) // encryption_algorithm: EncryptionAlgorithm union
	e.StructBegin()
	e.StructField(1) // AES_GCM_V1
	e.StructBegin()
	if len(f.AadFileUnique) > 0 {
		e.BinaryField(2, f.AadFileUnique)
	}
	e.StructEnd()
	e.StructEnd()
	e.StructEnd()
	return e.Bytes()
}
