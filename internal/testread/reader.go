// Package testread is a minimal Parquet reader used ONLY by minimal-parquet's
// tests to round-trip files the writer produces. It supports exactly what the
// writer emits (PLAIN, uncompressed, v1 data pages, flat schemas, optional
// AES_GCM_V1 encrypted-footer mode) and is deliberately not exported for
// production use.
package testread

import (
	"fmt"

	"github.com/seacom93/minimalparquet/internal/crypto"
	"github.com/seacom93/minimalparquet/internal/format"
)

// File is the decoded content of a Parquet file.
type File struct {
	Version     int32
	NumRows     int64
	CreatedBy   string
	ColumnNames []string
	// Rows holds decoded values: bool, int32, int64, float32, float64, or
	// []byte (BYTE_ARRAY, FIXED_LEN_BYTE_ARRAY, and raw INT96). Nulls are nil.
	Rows [][]any
}

// Read parses a file written by minparquet. key decrypts PARE files and must
// be nil for PAR1 files.
func Read(b []byte, key []byte) (*File, error) {
	if len(b) < 12 {
		return nil, fmt.Errorf("testread: file too short")
	}
	magic := string(b[:4])
	if string(b[len(b)-4:]) != magic {
		return nil, fmt.Errorf("testread: header/trailer magic mismatch")
	}
	encrypted := magic == "PARE"
	if !encrypted && magic != "PAR1" {
		return nil, fmt.Errorf("testread: bad magic %q", magic)
	}
	if encrypted != (key != nil) {
		return nil, fmt.Errorf("testread: magic %q vs key presence mismatch", magic)
	}

	tailLen := int(u32le(b[len(b)-8:]))
	tailStart := len(b) - 8 - tailLen
	if tailStart < 4 {
		return nil, fmt.Errorf("testread: bad footer length %d", tailLen)
	}

	var fileAAD []byte
	var footerBytes []byte
	if encrypted {
		d := &dec{b: b, i: tailStart}
		var err error
		fileAAD, err = parseFileCryptoMetaData(d)
		if err != nil {
			return nil, err
		}
		footerBytes, _, err = crypto.DecryptModule(key, b[d.i:], crypto.FooterAAD(fileAAD, format.ModuleFooter))
		if err != nil {
			return nil, fmt.Errorf("testread: footer decrypt: %w", err)
		}
	} else {
		footerBytes = b[tailStart : len(b)-8]
	}

	meta, err := parseFileMetaData(&dec{b: footerBytes})
	if err != nil {
		return nil, err
	}

	f := &File{Version: meta.version, NumRows: meta.numRows, CreatedBy: meta.createdBy}
	if len(meta.schema) < 1 {
		return nil, fmt.Errorf("testread: empty schema")
	}
	leaves := meta.schema[1:]
	for _, s := range leaves {
		f.ColumnNames = append(f.ColumnNames, s.name)
	}

	for rgIdx, rg := range meta.rowGroups {
		cols := make([][]any, len(rg.columns))
		for ci, cc := range rg.columns {
			if ci >= len(leaves) {
				return nil, fmt.Errorf("testread: more chunks than schema leaves")
			}
			vals, err := readChunk(b, key, fileAAD, int16(rgIdx), int16(ci), cc, leaves[ci])
			if err != nil {
				return nil, fmt.Errorf("testread: rg %d col %q: %w", rgIdx, leaves[ci].name, err)
			}
			cols[ci] = vals
		}
		for r := int64(0); r < rg.numRows; r++ {
			row := make([]any, len(cols))
			for ci := range cols {
				if int64(len(cols[ci])) != rg.numRows {
					return nil, fmt.Errorf("testread: column %d has %d values, want %d", ci, len(cols[ci]), rg.numRows)
				}
				row[ci] = cols[ci][r]
			}
			f.Rows = append(f.Rows, row)
		}
	}
	return f, nil
}

func readChunk(b, key, fileAAD []byte, rg, col int16, cc columnChunk, se schemaElem) ([]any, error) {
	pos := int(cc.meta.dataPageOffset)
	var headerBytes, rest []byte
	if key != nil {
		pt, n, err := crypto.DecryptModule(key, b[pos:],
			crypto.ModuleAAD(fileAAD, format.ModuleDataPageHeader, rg, col, 0))
		if err != nil {
			return nil, fmt.Errorf("page header decrypt: %w", err)
		}
		headerBytes = pt
		rest = b[pos+n:]
	} else {
		headerBytes = b[pos:]
		rest = nil // body follows the header within headerBytes
	}

	hd := &dec{b: headerBytes}
	ph, err := parsePageHeader(hd)
	if err != nil {
		return nil, err
	}

	var body []byte
	if key != nil {
		pt, _, err := crypto.DecryptModule(key, rest,
			crypto.ModuleAAD(fileAAD, format.ModuleDataPage, rg, col, 0))
		if err != nil {
			return nil, fmt.Errorf("page body decrypt: %w", err)
		}
		if len(pt) != int(ph.uncompressedSize) {
			return nil, fmt.Errorf("body size %d != header %d", len(pt), ph.uncompressedSize)
		}
		body = pt
	} else {
		body = headerBytes[hd.i : hd.i+int(ph.uncompressedSize)]
	}

	n := int(ph.numValues)
	defs := make([]uint8, n)
	optional := se.repetition == format.RepetitionOptional
	if optional {
		levelLen := int(u32le(body))
		var err error
		defs, err = DecodeHybrid(body[4:4+levelLen], 1, n)
		if err != nil {
			return nil, err
		}
		body = body[4+levelLen:]
	} else {
		for i := range defs {
			defs[i] = 1
		}
	}

	nonNull := 0
	for _, d := range defs {
		if d == 1 {
			nonNull++
		}
	}
	raw, err := decodePlain(body, se, nonNull)
	if err != nil {
		return nil, err
	}

	out := make([]any, n)
	vi := 0
	for i, d := range defs {
		if d == 1 {
			out[i] = raw[vi]
			vi++
		}
	}
	return out, nil
}

func decodePlain(b []byte, se schemaElem, n int) ([]any, error) {
	out := make([]any, 0, n)
	need := func(k int) error {
		if len(b) < k {
			return fmt.Errorf("plain: need %d bytes, have %d", k, len(b))
		}
		return nil
	}
	switch se.typ {
	case format.TypeBoolean:
		if err := need((n + 7) / 8); err != nil {
			return nil, err
		}
		for i := 0; i < n; i++ {
			out = append(out, b[i/8]>>(i%8)&1 == 1)
		}
	case format.TypeInt32:
		for i := 0; i < n; i++ {
			if err := need(4); err != nil {
				return nil, err
			}
			out = append(out, int32(u32le(b)))
			b = b[4:]
		}
	case format.TypeInt64:
		for i := 0; i < n; i++ {
			if err := need(8); err != nil {
				return nil, err
			}
			out = append(out, int64(u64le(b)))
			b = b[8:]
		}
	case format.TypeInt96:
		for i := 0; i < n; i++ {
			if err := need(12); err != nil {
				return nil, err
			}
			out = append(out, append([]byte(nil), b[:12]...))
			b = b[12:]
		}
	case format.TypeFloat:
		for i := 0; i < n; i++ {
			if err := need(4); err != nil {
				return nil, err
			}
			out = append(out, f32frombits(u32le(b)))
			b = b[4:]
		}
	case format.TypeDouble:
		for i := 0; i < n; i++ {
			if err := need(8); err != nil {
				return nil, err
			}
			out = append(out, f64frombits(u64le(b)))
			b = b[8:]
		}
	case format.TypeByteArray:
		for i := 0; i < n; i++ {
			if err := need(4); err != nil {
				return nil, err
			}
			l := int(u32le(b))
			b = b[4:]
			if err := need(l); err != nil {
				return nil, err
			}
			out = append(out, append([]byte(nil), b[:l]...))
			b = b[l:]
		}
	case format.TypeFixedLenByteArray:
		l := int(se.typeLength)
		for i := 0; i < n; i++ {
			if err := need(l); err != nil {
				return nil, err
			}
			out = append(out, append([]byte(nil), b[:l]...))
			b = b[l:]
		}
	default:
		return nil, fmt.Errorf("plain: unsupported physical type %d", se.typ)
	}
	return out, nil
}

func DecodeHybrid(b []byte, bitWidth, n int) ([]uint8, error) {
	d := &dec{b: b}
	valBytes := (bitWidth + 7) / 8
	out := make([]uint8, 0, n)
	for len(out) < n {
		h, err := d.uvarint()
		if err != nil {
			return nil, err
		}
		if h&1 == 0 { // RLE run
			run := int(h >> 1)
			var v uint8
			for i := 0; i < valBytes; i++ {
				vb, err := d.u8()
				if err != nil {
					return nil, err
				}
				if i == 0 {
					v = vb
				}
			}
			for i := 0; i < run; i++ {
				out = append(out, v)
			}
		} else { // bit-packed groups
			groups := int(h >> 1)
			nbytes := groups * bitWidth
			if d.i+nbytes > len(d.b) {
				return nil, fmt.Errorf("hybrid: truncated bit-packed run")
			}
			packed := d.b[d.i : d.i+nbytes]
			d.i += nbytes
			for i := 0; i < groups*8; i++ {
				var v uint8
				for bit := 0; bit < bitWidth; bit++ {
					pos := i*bitWidth + bit
					if packed[pos/8]>>(pos%8)&1 == 1 {
						v |= 1 << bit
					}
				}
				out = append(out, v)
			}
		}
	}
	return out[:n], nil
}

func u32le(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

func u64le(b []byte) uint64 {
	return uint64(u32le(b)) | uint64(u32le(b[4:]))<<32
}
