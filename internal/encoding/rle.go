package encoding

// EncodeHybrid encodes levels with the Parquet RLE/bit-packed hybrid.
// bitWidth must be in [1, 8] (definition levels for flat schemas use 1; the
// encoder is general so nested support can reuse it).
//
// Run grammar: uvarint header. Even header => RLE run of (header >> 1)
// repeats followed by the value in ceil(bitWidth/8) bytes. Odd header =>
// (header >> 1) groups of 8 bit-packed values, LSB-first.
func EncodeHybrid(levels []uint8, bitWidth int) []byte {
	var out []byte
	valBytes := (bitWidth + 7) / 8
	var lit []uint8 // pending literals; multiple of 8 except possibly at the end

	flushLit := func(final bool) {
		if final {
			// Zero padding is only legal in the last group of the stream,
			// where the reader stops at the known level count.
			for len(lit)%8 != 0 {
				lit = append(lit, 0)
			}
		}
		if len(lit) == 0 {
			return
		}
		out = appendUvarint(out, uint64(len(lit)/8)<<1|1)
		out = appendBitPacked(out, lit, bitWidth)
		lit = lit[:0]
	}

	for i := 0; i < len(levels); {
		j := i + 1
		for j < len(levels) && levels[j] == levels[i] {
			j++
		}
		run := j - i
		switch {
		case run >= 8 && len(lit)%8 == 0:
			flushLit(false)
			out = appendUvarint(out, uint64(run)<<1)
			for b := 0; b < valBytes; b++ {
				out = append(out, byte(uint(levels[i])>>(8*b)))
			}
			i = j
		case run >= 8:
			// A worthwhile run, but pending literals don't end on a group
			// boundary: feed values from the run into the literal group up to
			// the boundary, then reconsider the (still long) remainder.
			need := 8 - len(lit)%8
			for k := 0; k < need; k++ {
				lit = append(lit, levels[i])
			}
			i += need
		default:
			lit = append(lit, levels[i:j]...)
			i = j
		}
	}
	flushLit(true)
	return out
}

func appendUvarint(dst []byte, v uint64) []byte {
	for v >= 0x80 {
		dst = append(dst, byte(v)|0x80)
		v >>= 7
	}
	return append(dst, byte(v))
}

// appendBitPacked packs vals (len must be a multiple of 8) at bitWidth bits
// each, LSB-first within each byte.
func appendBitPacked(dst []byte, vals []uint8, bitWidth int) []byte {
	start := len(dst)
	dst = append(dst, make([]byte, len(vals)*bitWidth/8)...)
	bit := 0
	for _, v := range vals {
		for b := 0; b < bitWidth; b++ {
			if v>>uint(b)&1 == 1 {
				dst[start+bit/8] |= 1 << uint(bit%8)
			}
			bit++
		}
	}
	return dst
}
