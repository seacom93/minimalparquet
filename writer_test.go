package minparquet

import (
	"bytes"
	"math"
	"math/big"
	"reflect"
	"testing"
	"time"

	"github.com/seacom93/minimalparquet/internal/testread"
)

func mustSchema(t *testing.T, cols ...*Column) *Schema {
	t.Helper()
	s, err := NewSchema(cols...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func writeFile(t *testing.T, s *Schema, rows [][]any, opts ...Option) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := NewWriter(&buf, s, opts...)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if err := w.WriteRow(r...); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestRoundTripAllTypes(t *testing.T) {
	ts := time.Date(2024, 3, 15, 12, 30, 45, 123456789, time.UTC)
	s := mustSchema(t,
		Bool("b"),
		Int8("i8"), Int16("i16"), Int32("i32"), Int64("i64").Required(),
		Uint8("u8"), Uint16("u16"), Uint32("u32"), Uint64("u64"),
		Float32("f32"), Float64("f64"),
		String("s"), Binary("bin"), JSON("j"),
		Date("d"), TimestampMicros("tsu", true), TimestampMillis("tsm", false), TimestampNanos("tsn", false),
		TimeMillis("tmi"), TimeMicros("tmu"),
		Decimal("dec9", 9, 2), Decimal("dec18", 18, 4), Decimal("dec38", 38, 6),
		UUID("uid"), Fixed("fx", 3), Int96("i96"), Float16("h"),
	)

	uuid := [16]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	rows := [][]any{
		{
			true,
			int8(-8), int16(-1600), int32(-320000), int64(-64),
			uint8(200), uint16(60000), uint32(4000000000), uint64(math.MaxUint64),
			float32(1.5), float64(-2.25),
			"hello", []byte{0xDE, 0xAD}, `{"k":1}`,
			time.Date(2024, 3, 15, 0, 0, 0, 0, time.UTC), ts, ts, ts,
			int64(45045000), int64(45045000123),
			int64(-12345), int64(123456789012345), big.NewInt(-1),
			uuid, []byte("abc"), ts, uint16(0x3C00), // 0x3C00 = 1.0 half-precision
		},
		// second row: all nulls where allowed
		{
			nil, nil, nil, nil, int64(99),
			nil, nil, nil, nil,
			nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
			nil, nil, nil, nil, nil, nil, nil,
		},
	}
	f, err := testread.Read(writeFile(t, s, rows), nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.NumRows != 2 || len(f.Rows) != 2 {
		t.Fatalf("num rows: meta %d, decoded %d", f.NumRows, len(f.Rows))
	}

	// Expected raw decoded values (physical representation).
	dec38 := make([]byte, 16)
	for i := range dec38 {
		dec38[i] = 0xFF // -1 in two's complement
	}
	nanosInDay := uint64((12*3600+30*60+45))*1e9 + 123456789
	int96 := make([]byte, 12)
	for i := 0; i < 8; i++ {
		int96[i] = byte(nanosInDay >> (8 * i))
	}
	julian := uint32(19797 + 2440588) // 2024-03-15 is day 19797 since epoch
	for i := 0; i < 4; i++ {
		int96[8+i] = byte(julian >> (8 * i))
	}

	want := []any{
		true,
		int32(-8), int32(-1600), int32(-320000), int64(-64),
		int32(200), int32(60000), int32(-294967296) /* 4000000000 as int32 bits */, int64(-1), /* MaxUint64 bits */
		float32(1.5), float64(-2.25),
		[]byte("hello"), []byte{0xDE, 0xAD}, []byte(`{"k":1}`),
		int32(19797), int64(ts.UnixMicro()), int64(ts.UnixMilli()), int64(ts.UnixNano()),
		int32(45045000), int64(45045000123),
		int32(-12345), int64(123456789012345), dec38,
		uuid[:], []byte("abc"), int96, []byte{0x00, 0x3C},
	}
	for i, w := range want {
		if got := f.Rows[0][i]; !reflect.DeepEqual(got, w) {
			t.Errorf("row 0 col %d (%s): got %#v, want %#v", i, f.ColumnNames[i], got, w)
		}
	}
	for i, got := range f.Rows[1] {
		if f.ColumnNames[i] == "i64" {
			if !reflect.DeepEqual(got, int64(99)) {
				t.Errorf("row 1 i64: got %#v", got)
			}
			continue
		}
		if got != nil {
			t.Errorf("row 1 col %d (%s): got %#v, want nil", i, f.ColumnNames[i], got)
		}
	}
}

func TestMultiRowGroup(t *testing.T) {
	s := mustSchema(t, Int64("n").Required(), String("s"))
	var buf bytes.Buffer
	w, err := NewWriter(&buf, s)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for g := 0; g < 3; g++ {
		for i := 0; i < 10; i++ {
			var sv any
			if i%3 != 0 {
				sv = "v"
			}
			if err := w.WriteRow(int64(g*10+i), sv); err != nil {
				t.Fatal(err)
			}
			total++
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := testread.Read(buf.Bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Rows) != total || f.NumRows != int64(total) {
		t.Fatalf("rows: got %d/%d, want %d", len(f.Rows), f.NumRows, total)
	}
	for i, r := range f.Rows {
		if r[0] != int64(i) {
			t.Fatalf("row %d: got %v", i, r[0])
		}
	}
}

func TestEmptyFile(t *testing.T) {
	s := mustSchema(t, Int64("n"), String("s"))
	b := writeFile(t, s, nil)
	f, err := testread.Read(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.NumRows != 0 || len(f.Rows) != 0 {
		t.Fatalf("want empty, got %d rows", len(f.Rows))
	}
	if len(b) >= 200 {
		t.Errorf("empty file is %d bytes; expected well under 200", len(b))
	}
}

func TestLargerFile(t *testing.T) {
	s := mustSchema(t, Int64("n").Required(), Float64("x"), String("s"))
	var rows [][]any
	for i := 0; i < 10000; i++ {
		var x any = float64(i) / 7
		var sv any = "row"
		if i%5 == 0 {
			x = nil
		}
		if i%7 == 0 {
			sv = nil
		}
		rows = append(rows, []any{int64(i), x, sv})
	}
	f, err := testread.Read(writeFile(t, s, rows), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Rows) != 10000 {
		t.Fatalf("got %d rows", len(f.Rows))
	}
	if f.Rows[9999][0] != int64(9999) {
		t.Fatalf("last row: %v", f.Rows[9999])
	}
	if f.Rows[35][1] != nil || f.Rows[36][1] == nil {
		t.Fatalf("null pattern broken at rows 35/36: %v %v", f.Rows[35], f.Rows[36])
	}
}

func TestEncryptedRoundTrip(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef") // AES-256
	s := mustSchema(t, Int64("n").Required(), String("s"))
	rows := [][]any{{int64(1), "alpha"}, {int64(2), nil}, {int64(3), "gamma"}}
	b := writeFile(t, s, rows, WithEncryption(key))

	if !bytes.Equal(b[:4], []byte("PARE")) || !bytes.Equal(b[len(b)-4:], []byte("PARE")) {
		t.Fatal("missing PARE magic")
	}
	if bytes.Contains(b, []byte("alpha")) || bytes.Contains(b, []byte("gamma")) {
		t.Fatal("plaintext values leaked into encrypted file")
	}

	f, err := testread.Read(b, key)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Rows) != 3 || !bytes.Equal(f.Rows[0][1].([]byte), []byte("alpha")) || f.Rows[1][1] != nil {
		t.Fatalf("decoded rows: %v", f.Rows)
	}

	wrong := []byte("ffffffffffffffffffffffffffffffff")
	if _, err := testread.Read(b, wrong); err == nil {
		t.Fatal("wrong key must fail authentication")
	}
}

func TestErrors(t *testing.T) {
	s := mustSchema(t, Int64("n").Required(), String("s"))
	var buf bytes.Buffer
	w, err := NewWriter(&buf, s)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.WriteRow(int64(1)); err == nil {
		t.Error("arity mismatch accepted")
	}
	if err := w.WriteRow(nil, "x"); err == nil {
		t.Error("nil for REQUIRED accepted")
	}
	// The writer is now in a failed state (sticky error) by design.
	if err := w.WriteRow(int64(1), "x"); err == nil {
		t.Error("write after failure accepted")
	}

	w2, _ := NewWriter(&bytes.Buffer{}, s)
	if err := w2.WriteRow("not an int", "x"); err == nil {
		t.Error("type mismatch accepted")
	}

	w3, _ := NewWriter(&bytes.Buffer{}, s)
	if err := w3.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w3.WriteRow(int64(1), "x"); err == nil {
		t.Error("write after close accepted")
	}
	if err := w3.Close(); err == nil {
		t.Error("double close accepted")
	}

	if _, err := NewSchema(Int64("a"), Int64("a")); err == nil {
		t.Error("duplicate column accepted")
	}
	if _, err := NewSchema(); err == nil {
		t.Error("empty schema accepted")
	}
	if _, err := NewSchema(Decimal("d", 5, 9)); err == nil {
		t.Error("scale > precision accepted")
	}
	if _, err := NewSchema(Fixed("f", 0)); err == nil {
		t.Error("zero-length fixed accepted")
	}
	if _, err := NewWriter(&bytes.Buffer{}, s, WithEncryption([]byte("short"))); err == nil {
		t.Error("bad key length accepted")
	}

	w4, _ := NewWriter(&bytes.Buffer{}, s)
	if err := w4.WriteRowMap(map[string]any{"n": int64(1), "bogus": 2}); err == nil {
		t.Error("unknown map key accepted")
	}
	if err := w4.WriteRowMap(map[string]any{"n": int64(1)}); err != nil {
		t.Errorf("missing optional key should be null: %v", err)
	}

	// Range checks.
	w5, _ := NewWriter(&bytes.Buffer{}, mustSchema(t, Int8("v")))
	if err := w5.WriteRow(int64(300)); err == nil {
		t.Error("int8 overflow accepted")
	}
	w6, _ := NewWriter(&bytes.Buffer{}, mustSchema(t, Uint16("v")))
	if err := w6.WriteRow(int64(-1)); err == nil {
		t.Error("negative uint16 accepted")
	}
	w7, _ := NewWriter(&bytes.Buffer{}, mustSchema(t, Decimal("v", 4, 1)))
	if err := w7.WriteRow(int64(10000)); err == nil {
		t.Error("decimal overflow accepted")
	}
	w8, _ := NewWriter(&bytes.Buffer{}, mustSchema(t, UUID("v")))
	if err := w8.WriteRow("not-a-uuid"); err == nil {
		t.Error("bad uuid accepted")
	}
}

func TestWriteRowMap(t *testing.T) {
	s := mustSchema(t, Int64("n").Required(), String("s"), Float64("x"))
	var buf bytes.Buffer
	w, _ := NewWriter(&buf, s)
	if err := w.WriteRowMap(map[string]any{"n": 1, "s": "hi"}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := testread.Read(buf.Bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []any{int64(1), []byte("hi"), nil}
	if !reflect.DeepEqual(f.Rows[0], want) {
		t.Fatalf("got %#v, want %#v", f.Rows[0], want)
	}
}

func TestDecimalFixedWidths(t *testing.T) {
	// precision 19 needs 9 bytes, 38 needs 16.
	if n := decimalFixedLen(19); n != 9 {
		t.Errorf("p=19: got %d bytes, want 9", n)
	}
	if n := decimalFixedLen(38); n != 16 {
		t.Errorf("p=38: got %d bytes, want 16", n)
	}
	s := mustSchema(t, Decimal("d", 38, 0))
	var buf bytes.Buffer
	w, _ := NewWriter(&buf, s)
	big1 := new(big.Int).Exp(big.NewInt(10), big.NewInt(37), nil) // 10^37
	if err := w.WriteRow(big1); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteRow(new(big.Int).Neg(big1)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := testread.Read(buf.Bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	pos := f.Rows[0][0].([]byte)
	neg := f.Rows[1][0].([]byte)
	got := new(big.Int).SetBytes(pos)
	if got.Cmp(big1) != 0 {
		t.Errorf("positive: got %s", got)
	}
	// Two's complement of negative: value = bytes - 2^128.
	gotNeg := new(big.Int).SetBytes(neg)
	gotNeg.Sub(gotNeg, new(big.Int).Lsh(big.NewInt(1), 128))
	if gotNeg.Cmp(new(big.Int).Neg(big1)) != 0 {
		t.Errorf("negative: got %s", gotNeg)
	}
}
