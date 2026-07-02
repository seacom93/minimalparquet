// Package encoding implements the two page encodings minimal-parquet emits:
// PLAIN for values and the RLE/bit-packed hybrid for definition levels.
package encoding

import "math"

// AppendInt32 appends v in PLAIN encoding (4 bytes little-endian).
func AppendInt32(dst []byte, v int32) []byte {
	u := uint32(v)
	return append(dst, byte(u), byte(u>>8), byte(u>>16), byte(u>>24))
}

// AppendInt64 appends v in PLAIN encoding (8 bytes little-endian).
func AppendInt64(dst []byte, v int64) []byte {
	u := uint64(v)
	return append(dst, byte(u), byte(u>>8), byte(u>>16), byte(u>>24),
		byte(u>>32), byte(u>>40), byte(u>>48), byte(u>>56))
}

// AppendFloat32 appends v in PLAIN encoding (IEEE 754, little-endian).
func AppendFloat32(dst []byte, v float32) []byte {
	return AppendInt32(dst, int32(math.Float32bits(v)))
}

// AppendFloat64 appends v in PLAIN encoding (IEEE 754, little-endian).
func AppendFloat64(dst []byte, v float64) []byte {
	return AppendInt64(dst, int64(math.Float64bits(v)))
}

// AppendByteArray appends v in PLAIN encoding (u32 LE length prefix + bytes).
func AppendByteArray(dst []byte, v []byte) []byte {
	dst = AppendInt32(dst, int32(len(v)))
	return append(dst, v...)
}

// AppendInt96 appends an INT96 value: 8 bytes LE nanoseconds-in-day followed
// by 4 bytes LE Julian day number.
func AppendInt96(dst []byte, nanosInDay uint64, julianDay uint32) []byte {
	dst = AppendInt64(dst, int64(nanosInDay))
	return AppendInt32(dst, int32(julianDay))
}

// BoolPacker accumulates BOOLEAN values in PLAIN encoding: bit-packed,
// LSB-first, final byte zero-padded by Finish.
type BoolPacker struct {
	cur byte
	n   uint8
}

// Append adds one boolean value, flushing full bytes to dst.
func (p *BoolPacker) Append(dst []byte, v bool) []byte {
	if v {
		p.cur |= 1 << p.n
	}
	p.n++
	if p.n == 8 {
		dst = append(dst, p.cur)
		p.cur, p.n = 0, 0
	}
	return dst
}

// Finish flushes any partial trailing byte and resets the packer.
func (p *BoolPacker) Finish(dst []byte) []byte {
	if p.n > 0 {
		dst = append(dst, p.cur)
		p.cur, p.n = 0, 0
	}
	return dst
}
