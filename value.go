package minparquet

import (
	"encoding/hex"
	"fmt"
	"math"
	"math/big"
	"strings"
	"time"

	"github.com/seacom93/minimalparquet/internal/encoding"
	"github.com/seacom93/minimalparquet/internal/format"
)

// appendValue coerces v and appends its PLAIN encoding to b. v must not be nil.
func appendValue(c *Column, b *colBuf, v any) error {
	switch c.kind {
	case kindBool:
		bv, ok := v.(bool)
		if !ok {
			return typeErr(c, "bool", v)
		}
		b.vals = b.bools.Append(b.vals, bv)

	case kindInt32:
		iv, err := asInt64(c, v)
		if err != nil {
			return err
		}
		if err := checkIntRange(c, iv); err != nil {
			return err
		}
		b.vals = encoding.AppendInt32(b.vals, int32(iv))

	case kindInt64:
		iv, err := asInt64(c, v)
		if err != nil {
			return err
		}
		b.vals = encoding.AppendInt64(b.vals, iv)

	case kindFloat32:
		switch fv := v.(type) {
		case float32:
			b.vals = encoding.AppendFloat32(b.vals, fv)
		case float64:
			b.vals = encoding.AppendFloat32(b.vals, float32(fv))
		default:
			return typeErr(c, "float32", v)
		}

	case kindFloat64:
		switch fv := v.(type) {
		case float64:
			b.vals = encoding.AppendFloat64(b.vals, fv)
		case float32:
			b.vals = encoding.AppendFloat64(b.vals, float64(fv))
		default:
			return typeErr(c, "float64", v)
		}

	case kindByteArray:
		switch bv := v.(type) {
		case string:
			b.vals = encoding.AppendByteArray(b.vals, []byte(bv))
		case []byte:
			b.vals = encoding.AppendByteArray(b.vals, bv)
		default:
			return typeErr(c, "string or []byte", v)
		}

	case kindFixed:
		bv, err := asFixed(c, v, int(c.typeLength))
		if err != nil {
			return err
		}
		b.vals = append(b.vals, bv...)

	case kindInt96:
		switch tv := v.(type) {
		case time.Time:
			nanos, julian := int96FromTime(tv)
			b.vals = encoding.AppendInt96(b.vals, nanos, julian)
		case [12]byte:
			b.vals = append(b.vals, tv[:]...)
		default:
			return typeErr(c, "time.Time or [12]byte", v)
		}

	case kindDate:
		switch tv := v.(type) {
		case time.Time:
			b.vals = encoding.AppendInt32(b.vals, int32(floorDiv(tv.Unix(), 86400)))
		default:
			iv, err := asInt64(c, v)
			if err != nil {
				return err
			}
			if iv < math.MinInt32 || iv > math.MaxInt32 {
				return fmt.Errorf("minparquet: column %q: date %d out of range", c.name, iv)
			}
			b.vals = encoding.AppendInt32(b.vals, int32(iv))
		}

	case kindTimestamp:
		switch tv := v.(type) {
		case time.Time:
			var ticks int64
			switch c.tsUnitNS {
			case 1e6:
				ticks = tv.UnixMilli()
			case 1e3:
				ticks = tv.UnixMicro()
			default:
				ticks = tv.UnixNano()
			}
			b.vals = encoding.AppendInt64(b.vals, ticks)
		default:
			iv, err := asInt64(c, v)
			if err != nil {
				return err
			}
			b.vals = encoding.AppendInt64(b.vals, iv)
		}

	case kindTime32:
		iv, err := asInt64(c, v)
		if err != nil {
			return err
		}
		if iv < 0 || iv >= 86400_000 {
			return fmt.Errorf("minparquet: column %q: TIME(MILLIS) value %d outside [0, 86400000)", c.name, iv)
		}
		b.vals = encoding.AppendInt32(b.vals, int32(iv))

	case kindTime64:
		iv, err := asInt64(c, v)
		if err != nil {
			return err
		}
		if iv < 0 || iv >= 86400_000_000 {
			return fmt.Errorf("minparquet: column %q: TIME(MICROS) value %d outside [0, 86400000000)", c.name, iv)
		}
		b.vals = encoding.AppendInt64(b.vals, iv)

	case kindDecimal32, kindDecimal64:
		iv, err := asInt64(c, v)
		if err != nil {
			return err
		}
		if !decimalFitsInt(iv, c.precision) {
			return fmt.Errorf("minparquet: column %q: unscaled value %d exceeds DECIMAL(%d,%d)", c.name, iv, c.precision, c.scale)
		}
		if c.kind == kindDecimal32 {
			b.vals = encoding.AppendInt32(b.vals, int32(iv))
		} else {
			b.vals = encoding.AppendInt64(b.vals, iv)
		}

	case kindDecimalFixed:
		bv, err := asDecimalFixed(c, v)
		if err != nil {
			return err
		}
		b.vals = append(b.vals, bv...)

	case kindUUID:
		bv, err := asUUID(c, v)
		if err != nil {
			return err
		}
		b.vals = append(b.vals, bv...)

	case kindFloat16:
		hv, ok := v.(uint16)
		if !ok {
			return typeErr(c, "uint16 (IEEE 754 half bits)", v)
		}
		b.vals = append(b.vals, byte(hv), byte(hv>>8))

	default:
		return fmt.Errorf("minparquet: column %q: unsupported column kind", c.name)
	}
	return nil
}

func typeErr(c *Column, want string, got any) error {
	return fmt.Errorf("minparquet: column %q: want %s, got %T", c.name, want, got)
}

// asInt64 coerces any Go integer type to int64. Unsigned 64-bit values above
// MaxInt64 are only accepted for unsigned-annotated 64-bit columns, where the
// bit pattern round-trips.
func asInt64(c *Column, v any) (int64, error) {
	switch n := v.(type) {
	case int:
		return int64(n), nil
	case int8:
		return int64(n), nil
	case int16:
		return int64(n), nil
	case int32:
		return int64(n), nil
	case int64:
		return n, nil
	case uint:
		return asUint64ToInt64(c, uint64(n))
	case uint8:
		return int64(n), nil
	case uint16:
		return int64(n), nil
	case uint32:
		return int64(n), nil
	case uint64:
		return asUint64ToInt64(c, n)
	}
	return 0, typeErr(c, "integer", v)
}

func asUint64ToInt64(c *Column, n uint64) (int64, error) {
	if n > math.MaxInt64 {
		if c.logical != nil && !c.logical.IsSigned && c.logical.BitWidth == 64 {
			return int64(n), nil // stored as raw bits, annotated unsigned
		}
		return 0, fmt.Errorf("minparquet: column %q: value %d overflows int64", c.name, n)
	}
	return int64(n), nil
}

// checkIntRange validates iv against the column's INTEGER annotation
// (bit width and signedness) for INT32-backed columns.
func checkIntRange(c *Column, iv int64) error {
	lo, hi := int64(math.MinInt32), int64(math.MaxInt32)
	if l := c.logical; l != nil && l.Kind == format.LogicalInteger {
		bits := uint(l.BitWidth)
		if l.IsSigned {
			hi = 1<<(bits-1) - 1
			lo = -1 << (bits - 1)
		} else {
			lo = 0
			hi = 1<<bits - 1
			if bits == 32 {
				hi = math.MaxUint32
			}
		}
	}
	if iv < lo || iv > hi {
		return fmt.Errorf("minparquet: column %q: value %d outside [%d, %d]", c.name, iv, lo, hi)
	}
	return nil
}

func asFixed(c *Column, v any, n int) ([]byte, error) {
	var b []byte
	switch fv := v.(type) {
	case []byte:
		b = fv
	case string:
		b = []byte(fv)
	default:
		return nil, typeErr(c, fmt.Sprintf("[]byte of length %d", n), v)
	}
	if len(b) != n {
		return nil, fmt.Errorf("minparquet: column %q: want %d bytes, got %d", c.name, n, len(b))
	}
	return b, nil
}

func asUUID(c *Column, v any) ([]byte, error) {
	switch uv := v.(type) {
	case [16]byte:
		return uv[:], nil
	case []byte:
		if len(uv) != 16 {
			return nil, fmt.Errorf("minparquet: column %q: UUID needs 16 bytes, got %d", c.name, len(uv))
		}
		return uv, nil
	case string:
		s := strings.ReplaceAll(uv, "-", "")
		b, err := hex.DecodeString(s)
		if err != nil || len(b) != 16 {
			return nil, fmt.Errorf("minparquet: column %q: invalid UUID string %q", c.name, uv)
		}
		return b, nil
	}
	return nil, typeErr(c, "[16]byte, []byte, or UUID string", v)
}

// asDecimalFixed produces the big-endian two's-complement representation of
// the unscaled value at the column's fixed width.
func asDecimalFixed(c *Column, v any) ([]byte, error) {
	n := int(c.typeLength)
	switch dv := v.(type) {
	case []byte:
		if len(dv) != n {
			return nil, fmt.Errorf("minparquet: column %q: want %d bytes, got %d", c.name, n, len(dv))
		}
		return dv, nil
	case *big.Int:
		return bigToTwosComplement(c, dv, n)
	default:
		iv, err := asInt64(c, v)
		if err != nil {
			return nil, typeErr(c, "*big.Int, []byte, or integer", v)
		}
		return bigToTwosComplement(c, big.NewInt(iv), n)
	}
}

func bigToTwosComplement(c *Column, v *big.Int, n int) ([]byte, error) {
	// Range check: -2^(8n-1) <= v < 2^(8n-1).
	limit := new(big.Int).Lsh(big.NewInt(1), uint(8*n-1))
	if v.Cmp(limit) >= 0 || v.Cmp(new(big.Int).Neg(limit)) < 0 {
		return nil, fmt.Errorf("minparquet: column %q: unscaled value %s exceeds %d-byte decimal", c.name, v, n)
	}
	u := v
	if v.Sign() < 0 {
		u = new(big.Int).Add(new(big.Int).Lsh(big.NewInt(1), uint(8*n)), v)
	}
	out := make([]byte, n)
	u.FillBytes(out)
	return out, nil
}

// decimalFitsInt checks |iv| < 10^precision for precision <= 18.
func decimalFitsInt(iv int64, precision int32) bool {
	limit := int64(1)
	for i := int32(0); i < precision; i++ {
		limit *= 10
	}
	return iv > -limit && iv < limit
}

// int96FromTime converts t to the legacy INT96 timestamp layout:
// nanoseconds within the UTC day and the Julian day number.
func int96FromTime(t time.Time) (nanosInDay uint64, julianDay uint32) {
	const julianUnixEpoch = 2440588
	unix := t.Unix()
	days := floorDiv(unix, 86400)
	secs := unix - days*86400
	return uint64(secs)*1e9 + uint64(t.Nanosecond()), uint32(days + julianUnixEpoch)
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}
