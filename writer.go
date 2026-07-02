package minparquet

import (
	"crypto/rand"
	"fmt"
	"io"

	"github.com/seacom93/minimalparquet/internal/crypto"
	"github.com/seacom93/minimalparquet/internal/encoding"
	"github.com/seacom93/minimalparquet/internal/format"
)

const defaultCreatedBy = "minimal-parquet version 0.1.0"

var (
	magicPlain     = []byte("PAR1")
	magicEncrypted = []byte("PARE")
)

// Option configures a Writer.
type Option func(*Writer) error

// WithCreatedBy overrides the created_by footer string.
func WithCreatedBy(s string) Option {
	return func(w *Writer) error {
		w.createdBy = s
		return nil
	}
}

// WithEncryption enables Parquet Modular Encryption in encrypted-footer mode
// (AES_GCM_V1, uniform footer key for all columns). key must be 16, 24, or
// 32 bytes (AES-128/192/256). The key is copied.
func WithEncryption(key []byte) Option {
	return func(w *Writer) error {
		switch len(key) {
		case 16, 24, 32:
		default:
			return fmt.Errorf("minparquet: encryption key must be 16, 24, or 32 bytes, got %d", len(key))
		}
		w.key = append([]byte(nil), key...)
		return nil
	}
}

// colBuf accumulates one column of the current row group.
type colBuf struct {
	defs  []uint8 // definition levels; nil for REQUIRED columns
	vals  []byte  // PLAIN-encoded non-null values
	bools encoding.BoolPacker
	count int64 // values including nulls (REQUIRED columns have no defs)
}

func (b *colBuf) reset() {
	b.defs = b.defs[:0]
	b.vals = b.vals[:0]
	b.count = 0
}

// Writer streams one Parquet file to an io.Writer. Not goroutine-safe.
type Writer struct {
	dst       io.Writer
	schema    *Schema
	createdBy string
	key       []byte // nil => unencrypted
	fileAAD   []byte

	offset    int64
	cols      []colBuf
	groupRows int64
	totalRows int64
	rowGroups []format.RowGroup
	closed    bool
	err       error // sticky
}

// NewWriter writes the magic header to dst and returns a Writer for schema.
func NewWriter(dst io.Writer, schema *Schema, opts ...Option) (*Writer, error) {
	if schema == nil || len(schema.cols) == 0 {
		return nil, fmt.Errorf("minparquet: nil or empty schema")
	}
	w := &Writer{dst: dst, schema: schema, createdBy: defaultCreatedBy}
	for _, opt := range opts {
		if err := opt(w); err != nil {
			return nil, err
		}
	}
	w.cols = make([]colBuf, len(schema.cols))
	for i, c := range schema.cols {
		if !c.required {
			w.cols[i].defs = []uint8{}
		}
	}
	magic := magicPlain
	if w.key != nil {
		magic = magicEncrypted
		w.fileAAD = make([]byte, 8) // aad_file_unique; no AAD prefix
		if _, err := rand.Read(w.fileAAD); err != nil {
			return nil, err
		}
	}
	if err := w.write(magic); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *Writer) write(b []byte) error {
	if w.err != nil {
		return w.err
	}
	n, err := w.dst.Write(b)
	w.offset += int64(n)
	if err != nil {
		w.err = fmt.Errorf("minparquet: write: %w", err)
	}
	return w.err
}

func (w *Writer) fail(err error) error {
	if w.err == nil {
		w.err = err
	}
	return err
}

// WriteRow appends one row. Values are given in schema order; nil writes a
// null (rejected for REQUIRED columns). See the package docs for the Go
// types accepted per column type.
func (w *Writer) WriteRow(vals ...any) error {
	if w.err != nil {
		return w.err
	}
	if w.closed {
		return fmt.Errorf("minparquet: writer is closed")
	}
	if len(vals) != len(w.schema.cols) {
		return fmt.Errorf("minparquet: got %d values for %d columns", len(vals), len(w.schema.cols))
	}
	for i, v := range vals {
		c := w.schema.cols[i]
		b := &w.cols[i]
		if v == nil {
			if c.required {
				return w.fail(fmt.Errorf("minparquet: column %q is REQUIRED, got nil", c.name))
			}
			b.defs = append(b.defs, 0)
			b.count++
			continue
		}
		if err := appendValue(c, b, v); err != nil {
			return w.fail(err)
		}
		if b.defs != nil {
			b.defs = append(b.defs, 1)
		}
		b.count++
	}
	w.groupRows++
	w.totalRows++
	return nil
}

// WriteRowMap appends one row from a name->value map. Missing keys write
// null; unknown keys are an error.
func (w *Writer) WriteRowMap(m map[string]any) error {
	vals := make([]any, len(w.schema.cols))
	found := 0
	for i, c := range w.schema.cols {
		if v, ok := m[c.name]; ok {
			vals[i] = v
			found++
		}
	}
	if found != len(m) {
		for k := range m {
			known := false
			for _, c := range w.schema.cols {
				if c.name == k {
					known = true
					break
				}
			}
			if !known {
				return fmt.Errorf("minparquet: unknown column %q", k)
			}
		}
	}
	return w.WriteRow(vals...)
}

// Flush ends the current row group. It is a no-op when no rows are pending;
// calling it between batches bounds memory at the cost of footer size.
func (w *Writer) Flush() error {
	if w.err != nil {
		return w.err
	}
	if w.closed {
		return fmt.Errorf("minparquet: writer is closed")
	}
	if w.groupRows == 0 {
		return nil
	}
	rgOrdinal := int16(len(w.rowGroups))
	rg := format.RowGroup{NumRows: w.groupRows}
	for i := range w.cols {
		c := w.schema.cols[i]
		b := &w.cols[i]
		if c.physical == format.TypeBoolean {
			b.vals = b.bools.Finish(b.vals)
		}

		// Page body: [u32 len + RLE def levels] (OPTIONAL only) + PLAIN values.
		var body []byte
		if b.defs != nil {
			levels := encoding.EncodeHybrid(b.defs, 1)
			body = encoding.AppendInt32(body, int32(len(levels)))
			body = append(body, levels...)
			body = append(body, b.vals...)
		} else {
			body = b.vals
		}

		compressedSize := len(body)
		if w.key != nil {
			compressedSize += crypto.Overhead // size of the encrypted body module
		}
		header := (&format.PageHeader{
			UncompressedPageSize: int32(len(body)),
			CompressedPageSize:   int32(compressedSize),
			DataPage: format.DataPageHeader{
				NumValues:        int32(b.count),
				Encoding:         format.EncodingPlain,
				DefLevelEncoding: format.EncodingRLE,
				RepLevelEncoding: format.EncodingRLE,
			},
		}).Marshal()

		chunkOffset := w.offset
		var written int
		if w.key == nil {
			if err := w.write(header); err != nil {
				return err
			}
			if err := w.write(body); err != nil {
				return err
			}
			written = len(header) + len(body)
		} else {
			encHeader, err := crypto.EncryptModule(w.key, header,
				crypto.ModuleAAD(w.fileAAD, format.ModuleDataPageHeader, rgOrdinal, int16(i), 0))
			if err != nil {
				return w.fail(err)
			}
			encBody, err := crypto.EncryptModule(w.key, body,
				crypto.ModuleAAD(w.fileAAD, format.ModuleDataPage, rgOrdinal, int16(i), 0))
			if err != nil {
				return w.fail(err)
			}
			if err := w.write(encHeader); err != nil {
				return err
			}
			if err := w.write(encBody); err != nil {
				return err
			}
			written = len(encHeader) + len(encBody)
		}

		encodings := []int32{format.EncodingPlain}
		if b.defs != nil {
			encodings = []int32{format.EncodingRLE, format.EncodingPlain}
		}
		rg.Columns = append(rg.Columns, format.ColumnChunk{
			Meta: format.ColumnMetaData{
				Type:                  c.physical,
				Encodings:             encodings,
				PathInSchema:          []string{c.name},
				Codec:                 format.CodecUncompressed,
				NumValues:             b.count,
				TotalUncompressedSize: int64(len(header) + len(body)),
				TotalCompressedSize:   int64(written),
				DataPageOffset:        chunkOffset,
			},
			EncryptedWithFooterKey: w.key != nil,
		})
		rg.TotalByteSize += int64(len(header) + len(body))
		b.reset()
	}
	w.rowGroups = append(w.rowGroups, rg)
	w.groupRows = 0
	return nil
}

// Close flushes pending rows and writes the footer and trailing magic. The
// Writer is unusable afterwards. Close does not close the underlying writer.
func (w *Writer) Close() error {
	if w.closed {
		return fmt.Errorf("minparquet: writer already closed")
	}
	if err := w.Flush(); err != nil {
		return err
	}
	w.closed = true

	footer := (&format.FileMetaData{
		Version:   1,
		Schema:    w.schema.elements(),
		NumRows:   w.totalRows,
		RowGroups: w.rowGroups,
		CreatedBy: w.createdBy,
	}).Marshal()

	var tail []byte
	if w.key == nil {
		tail = append(tail, footer...)
		tail = appendU32LE(tail, uint32(len(footer)))
		tail = append(tail, magicPlain...)
	} else {
		encFooter, err := crypto.EncryptModule(w.key, footer,
			crypto.FooterAAD(w.fileAAD, format.ModuleFooter))
		if err != nil {
			return w.fail(err)
		}
		fcmd := (&format.FileCryptoMetaData{AadFileUnique: w.fileAAD}).Marshal()
		tail = append(tail, fcmd...)
		tail = append(tail, encFooter...)
		tail = appendU32LE(tail, uint32(len(fcmd)+len(encFooter)))
		tail = append(tail, magicEncrypted...)
	}
	return w.write(tail)
}

func appendU32LE(dst []byte, v uint32) []byte {
	return append(dst, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}
