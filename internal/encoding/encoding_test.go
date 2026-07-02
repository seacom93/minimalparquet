package encoding

import (
	"bytes"
	"math/rand"
	"testing"

	"github.com/seacom93/minimalparquet/internal/testread"
)

func TestRLEGolden(t *testing.T) {
	cases := []struct {
		name   string
		levels []uint8
		want   []byte
	}{
		{"run of 8 ones", []uint8{1, 1, 1, 1, 1, 1, 1, 1}, []byte{0x10, 0x01}},
		{"run of 8 zeros", []uint8{0, 0, 0, 0, 0, 0, 0, 0}, []byte{0x10, 0x00}},
		// 4 literals padded to one bit-packed group of 8: header (1<<1|1)=3,
		// packed 0,1,0,1,0,0,0,0 LSB-first = 0b00001010.
		{"alternating literals", []uint8{0, 1, 0, 1}, []byte{0x03, 0x0A}},
		{"single value", []uint8{1}, []byte{0x03, 0x01}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := EncodeHybrid(tc.levels, 1)
			if !bytes.Equal(got, tc.want) {
				t.Errorf("got % X, want % X", got, tc.want)
			}
		})
	}
}

func TestRLERoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	for trial := 0; trial < 200; trial++ {
		n := 1 + rng.Intn(500)
		levels := make([]uint8, n)
		mode := trial % 4
		for i := range levels {
			switch mode {
			case 0: // random
				levels[i] = uint8(rng.Intn(2))
			case 1: // all ones
				levels[i] = 1
			case 2: // long runs
				levels[i] = uint8(i / 50 % 2)
			case 3: // mostly ones, sparse zeros
				if rng.Intn(10) == 0 {
					levels[i] = 0
				} else {
					levels[i] = 1
				}
			}
		}
		enc := EncodeHybrid(levels, 1)
		dec, err := testread.DecodeHybrid(enc, 1, n)
		if err != nil {
			t.Fatalf("trial %d: decode: %v", trial, err)
		}
		if !bytes.Equal(dec, levels) {
			t.Fatalf("trial %d (mode %d, n=%d): round trip mismatch", trial, mode, n)
		}
	}
}

func TestRLEWiderBitWidth(t *testing.T) {
	levels := []uint8{0, 1, 2, 3, 3, 3, 3, 3, 3, 3, 3, 3, 0}
	enc := EncodeHybrid(levels, 2)
	dec, err := testread.DecodeHybrid(enc, 2, len(levels))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dec, levels) {
		t.Fatalf("got %v, want %v", dec, levels)
	}
}

func TestPlainGolden(t *testing.T) {
	if got := AppendInt32(nil, -2); !bytes.Equal(got, []byte{0xFE, 0xFF, 0xFF, 0xFF}) {
		t.Errorf("int32: got % X", got)
	}
	if got := AppendInt64(nil, 1); !bytes.Equal(got, []byte{1, 0, 0, 0, 0, 0, 0, 0}) {
		t.Errorf("int64: got % X", got)
	}
	if got := AppendFloat64(nil, 1.0); !bytes.Equal(got, []byte{0, 0, 0, 0, 0, 0, 0xF0, 0x3F}) {
		t.Errorf("float64: got % X", got)
	}
	if got := AppendByteArray(nil, []byte("hi")); !bytes.Equal(got, []byte{2, 0, 0, 0, 'h', 'i'}) {
		t.Errorf("byte array: got % X", got)
	}
}

func TestBoolPacker(t *testing.T) {
	var p BoolPacker
	var out []byte
	// 10 values: 1,0,1,1,0,0,0,1 | 1,0 -> 0x8D, 0x01
	for _, v := range []bool{true, false, true, true, false, false, false, true, true, false} {
		out = p.Append(out, v)
	}
	out = p.Finish(out)
	if !bytes.Equal(out, []byte{0x8D, 0x01}) {
		t.Errorf("got % X, want 8D 01", out)
	}
}
