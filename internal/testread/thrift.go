package testread

import (
	"fmt"
	"math"

	"github.com/seacom93/minimalparquet/internal/format"
)

func f32frombits(v uint32) float32 { return math.Float32frombits(v) }
func f64frombits(v uint64) float64 { return math.Float64frombits(v) }

// dec is a minimal Thrift compact-protocol decoder.
type dec struct {
	b []byte
	i int
}

func (d *dec) u8() (byte, error) {
	if d.i >= len(d.b) {
		return 0, fmt.Errorf("thrift: truncated")
	}
	v := d.b[d.i]
	d.i++
	return v, nil
}

func (d *dec) uvarint() (uint64, error) {
	var v uint64
	for shift := 0; ; shift += 7 {
		c, err := d.u8()
		if err != nil {
			return 0, err
		}
		v |= uint64(c&0x7F) << shift
		if c&0x80 == 0 {
			return v, nil
		}
		if shift > 63 {
			return 0, fmt.Errorf("thrift: varint overflow")
		}
	}
}

func (d *dec) zigzag() (int64, error) {
	u, err := d.uvarint()
	if err != nil {
		return 0, err
	}
	return int64(u>>1) ^ -int64(u&1), nil
}

func (d *dec) binary() ([]byte, error) {
	n, err := d.uvarint()
	if err != nil {
		return nil, err
	}
	if d.i+int(n) > len(d.b) {
		return nil, fmt.Errorf("thrift: truncated binary")
	}
	v := d.b[d.i : d.i+int(n)]
	d.i += int(n)
	return v, nil
}

// fields iterates the fields of a struct. fn must consume the field value
// (or call d.skip(typ)). Bool values are passed via typ (1=true, 2=false).
func (d *dec) fields(fn func(id int16, typ byte) error) error {
	last := int16(0)
	for {
		h, err := d.u8()
		if err != nil {
			return err
		}
		if h == 0 {
			return nil
		}
		typ := h & 0x0F
		var id int16
		if delta := h >> 4; delta != 0 {
			id = last + int16(delta)
		} else {
			z, err := d.zigzag()
			if err != nil {
				return err
			}
			id = int16(z)
		}
		last = id
		if err := fn(id, typ); err != nil {
			return err
		}
	}
}

func (d *dec) listHeader() (elemType byte, size int, err error) {
	h, err := d.u8()
	if err != nil {
		return 0, 0, err
	}
	elemType = h & 0x0F
	size = int(h >> 4)
	if size == 15 {
		n, err := d.uvarint()
		if err != nil {
			return 0, 0, err
		}
		size = int(n)
	}
	return elemType, size, nil
}

func (d *dec) skip(typ byte) error {
	switch typ {
	case 1, 2: // bool encoded in type nibble
		return nil
	case 3: // byte
		_, err := d.u8()
		return err
	case 4, 5, 6: // i16, i32, i64
		_, err := d.uvarint()
		return err
	case 7: // double
		d.i += 8
		if d.i > len(d.b) {
			return fmt.Errorf("thrift: truncated double")
		}
		return nil
	case 8: // binary
		_, err := d.binary()
		return err
	case 9, 10: // list, set
		et, n, err := d.listHeader()
		if err != nil {
			return err
		}
		for i := 0; i < n; i++ {
			t := et
			if t == 1 || t == 2 {
				// bool list elements are one byte each
				if _, err := d.u8(); err != nil {
					return err
				}
				continue
			}
			if err := d.skip(t); err != nil {
				return err
			}
		}
		return nil
	case 12: // struct
		return d.fields(func(id int16, t byte) error { return d.skip(t) })
	default:
		return fmt.Errorf("thrift: cannot skip type %d", typ)
	}
}

// --- parsed metadata ---

type schemaElem struct {
	typ        int32
	typeLength int32
	repetition int32
	name       string
	numChilds  int32
}

type columnMeta struct {
	typ            int32
	numValues      int64
	dataPageOffset int64
}

type columnChunk struct {
	meta      columnMeta
	encrypted bool
}

type rowGroup struct {
	columns []columnChunk
	numRows int64
}

type fileMeta struct {
	version   int32
	schema    []schemaElem
	numRows   int64
	rowGroups []rowGroup
	createdBy string
}

func (d *dec) i32() (int32, error) {
	z, err := d.zigzag()
	return int32(z), err
}

func parseSchemaElement(d *dec) (schemaElem, error) {
	var s schemaElem
	s.repetition = -1
	err := d.fields(func(id int16, typ byte) error {
		switch id {
		case 1:
			v, err := d.i32()
			s.typ = v
			return err
		case 2:
			v, err := d.i32()
			s.typeLength = v
			return err
		case 3:
			v, err := d.i32()
			s.repetition = v
			return err
		case 4:
			b, err := d.binary()
			s.name = string(b)
			return err
		case 5:
			v, err := d.i32()
			s.numChilds = v
			return err
		default:
			return d.skip(typ)
		}
	})
	return s, err
}

func parseColumnChunk(d *dec) (columnChunk, error) {
	var c columnChunk
	err := d.fields(func(id int16, typ byte) error {
		switch id {
		case 3:
			return d.fields(func(id int16, typ byte) error {
				switch id {
				case 1:
					v, err := d.i32()
					c.meta.typ = v
					return err
				case 5:
					v, err := d.zigzag()
					c.meta.numValues = v
					return err
				case 9:
					v, err := d.zigzag()
					c.meta.dataPageOffset = v
					return err
				default:
					return d.skip(typ)
				}
			})
		case 8:
			c.encrypted = true
			return d.skip(typ)
		default:
			return d.skip(typ)
		}
	})
	return c, err
}

func parseFileMetaData(d *dec) (*fileMeta, error) {
	m := &fileMeta{}
	err := d.fields(func(id int16, typ byte) error {
		switch id {
		case 1:
			v, err := d.i32()
			m.version = v
			return err
		case 2:
			_, n, err := d.listHeader()
			if err != nil {
				return err
			}
			for i := 0; i < n; i++ {
				s, err := parseSchemaElement(d)
				if err != nil {
					return err
				}
				m.schema = append(m.schema, s)
			}
			return nil
		case 3:
			v, err := d.zigzag()
			m.numRows = v
			return err
		case 4:
			_, n, err := d.listHeader()
			if err != nil {
				return err
			}
			for i := 0; i < n; i++ {
				var rg rowGroup
				err := d.fields(func(id int16, typ byte) error {
					switch id {
					case 1:
						_, cn, err := d.listHeader()
						if err != nil {
							return err
						}
						for j := 0; j < cn; j++ {
							cc, err := parseColumnChunk(d)
							if err != nil {
								return err
							}
							rg.columns = append(rg.columns, cc)
						}
						return nil
					case 3:
						v, err := d.zigzag()
						rg.numRows = v
						return err
					default:
						return d.skip(typ)
					}
				})
				if err != nil {
					return err
				}
				m.rowGroups = append(m.rowGroups, rg)
			}
			return nil
		case 6:
			b, err := d.binary()
			m.createdBy = string(b)
			return err
		default:
			return d.skip(typ)
		}
	})
	return m, err
}

type pageHeader struct {
	pageType         int32
	uncompressedSize int32
	compressedSize   int32
	numValues        int32
}

func parsePageHeader(d *dec) (*pageHeader, error) {
	p := &pageHeader{}
	err := d.fields(func(id int16, typ byte) error {
		switch id {
		case 1:
			v, err := d.i32()
			p.pageType = v
			return err
		case 2:
			v, err := d.i32()
			p.uncompressedSize = v
			return err
		case 3:
			v, err := d.i32()
			p.compressedSize = v
			return err
		case 5:
			return d.fields(func(id int16, typ byte) error {
				if id == 1 {
					v, err := d.i32()
					p.numValues = v
					return err
				}
				return d.skip(typ)
			})
		default:
			return d.skip(typ)
		}
	})
	if err != nil {
		return nil, err
	}
	if p.pageType != format.PageTypeData {
		return nil, fmt.Errorf("testread: unexpected page type %d", p.pageType)
	}
	return p, nil
}

// parseFileCryptoMetaData extracts aad_file_unique from a FileCryptoMetaData
// struct, leaving d positioned after it.
func parseFileCryptoMetaData(d *dec) ([]byte, error) {
	var aad []byte
	sawGCM := false
	err := d.fields(func(id int16, typ byte) error {
		if id != 1 {
			return d.skip(typ)
		}
		// EncryptionAlgorithm union
		return d.fields(func(id int16, typ byte) error {
			if id != 1 { // not AES_GCM_V1
				return d.skip(typ)
			}
			sawGCM = true
			return d.fields(func(id int16, typ byte) error {
				if id == 2 {
					b, err := d.binary()
					aad = append([]byte(nil), b...)
					return err
				}
				return d.skip(typ)
			})
		})
	})
	if err != nil {
		return nil, err
	}
	if !sawGCM {
		return nil, fmt.Errorf("testread: file not encrypted with AES_GCM_V1")
	}
	return aad, nil
}
