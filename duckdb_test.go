package minparquet

// Integration tests: DuckDB must be able to query the files we write. These
// skip when the duckdb CLI is not found; point MINPARQUET_DUCKDB at the
// binary or put duckdb on PATH.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func duckdbPath(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("MINPARQUET_DUCKDB"); p != "" {
		return p
	}
	if p, err := exec.LookPath("duckdb"); err == nil {
		return p
	}
	t.Skip("duckdb CLI not found: set MINPARQUET_DUCKDB or add duckdb to PATH")
	return ""
}

// runDuck executes a SQL script in an in-memory DuckDB with JSON output and
// returns one decoded result set per output-producing statement.
func runDuck(t *testing.T, script string) [][]map[string]any {
	t.Helper()
	cmd := exec.Command(duckdbPath(t), "-json")
	cmd.Stdin = strings.NewReader(script)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("duckdb failed: %v\nscript:\n%s\nstderr:\n%s", err, script, stderr.String())
	}
	if s := stderr.String(); s != "" {
		t.Fatalf("duckdb stderr:\n%s\nscript:\n%s", s, script)
	}
	var results [][]map[string]any
	dec := json.NewDecoder(&stdout)
	dec.UseNumber()
	for {
		var rs []map[string]any
		if err := dec.Decode(&rs); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("bad duckdb json output: %v\nscript:\n%s", err, script)
		}
		results = append(results, rs)
	}
	return results
}

// queryLast runs the script and returns the last statement's result set.
func queryLast(t *testing.T, script string) []map[string]any {
	t.Helper()
	rs := runDuck(t, script)
	if len(rs) == 0 {
		t.Fatalf("no result sets from script:\n%s", script)
	}
	return rs[len(rs)-1]
}

func writeTempFile(t *testing.T, name string, s *Schema, rows [][]any, opts ...Option) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w, err := NewWriter(f, s, opts...)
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
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(path)
}

// norm renders a decoded JSON value in a canonical comparable form.
func norm(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case json.Number:
		return x.String()
	case string:
		return x
	case bool:
		return fmt.Sprint(x)
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

func TestDuckDBAllTypes(t *testing.T) {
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
			int64(45045123), int64(45045000123),
			int64(-12345), int64(123456789012345), big.NewInt(-1),
			uuid, []byte("abc"), ts, uint16(0x3C00),
		},
		{
			nil, nil, nil, nil, int64(99),
			nil, nil, nil, nil,
			nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
			nil, nil, nil, nil, nil, nil, nil,
		},
	}
	path := writeTempFile(t, "alltypes.parquet", s, rows)

	// Expected DuckDB types and row-0 values, column by column.
	expect := []struct {
		name     string
		duckType string
		row0     string
	}{
		{"b", "BOOLEAN", "true"},
		{"i8", "TINYINT", "-8"},
		{"i16", "SMALLINT", "-1600"},
		{"i32", "INTEGER", "-320000"},
		{"i64", "BIGINT", "-64"},
		{"u8", "UTINYINT", "200"},
		{"u16", "USMALLINT", "60000"},
		{"u32", "UINTEGER", "4000000000"},
		{"u64", "UBIGINT", "18446744073709551615"},
		{"f32", "FLOAT", "1.5"},
		{"f64", "DOUBLE", "-2.25"},
		{"s", "VARCHAR", "hello"},
		{"bin", "BLOB", "\\xDE\\xAD"},
		{"j", "JSON", `{"k":1}`},
		{"d", "DATE", "2024-03-15"},
		{"tsu", "TIMESTAMP WITH TIME ZONE", "2024-03-15 12:30:45.123456+00"},
		{"tsm", "TIMESTAMP", "2024-03-15 12:30:45.123"},
		{"tsn", "TIMESTAMP_NS", "2024-03-15 12:30:45.123456789"},
		{"tmi", "TIME", "12:30:45.123"},
		{"tmu", "TIME", "12:30:45.000123"},
		{"dec9", "DECIMAL(9,2)", "-123.45"},
		{"dec18", "DECIMAL(18,4)", "12345678901.2345"},
		{"dec38", "DECIMAL(38,6)", "-0.000001"},
		{"uid", "UUID", "00010203-0405-0607-0809-0a0b0c0d0e0f"},
		{"fx", "BLOB", "abc"},
		// DuckDB reads legacy INT96 as microsecond TIMESTAMP (ns truncated).
		{"i96", "TIMESTAMP", "2024-03-15 12:30:45.123456"},
		{"h", "FLOAT", "1.0"},
	}

	desc := queryLast(t, fmt.Sprintf("DESCRIBE SELECT * FROM read_parquet('%s');", path))
	if len(desc) != len(expect) {
		t.Fatalf("DESCRIBE returned %d columns, want %d: %v", len(desc), len(expect), desc)
	}
	for i, e := range expect {
		gotName := norm(desc[i]["column_name"])
		gotType := norm(desc[i]["column_type"])
		if gotName != e.name || gotType != e.duckType {
			t.Errorf("column %d: got %s %s, want %s %s", i, gotName, gotType, e.name, e.duckType)
		}
	}

	// Pin the session timezone so TIMESTAMPTZ rendering is deterministic.
	data := queryLast(t, fmt.Sprintf("SET TimeZone='UTC'; SELECT * FROM read_parquet('%s');", path))
	if len(data) != 2 {
		t.Fatalf("got %d rows, want 2", len(data))
	}
	for _, e := range expect {
		if got := norm(data[0][e.name]); got != e.row0 {
			t.Errorf("row 0 %s: got %q, want %q", e.name, got, e.row0)
		}
	}
	for _, e := range expect {
		want := "NULL"
		if e.name == "i64" {
			want = "99"
		}
		if got := norm(data[1][e.name]); got != want {
			t.Errorf("row 1 %s: got %q, want %q", e.name, got, want)
		}
	}
}

func TestDuckDBAggregate(t *testing.T) {
	s := mustSchema(t, Int64("n").Required(), Float64("x"))
	var rows [][]any
	sum := int64(0)
	for i := 0; i < 1000; i++ {
		var x any = float64(i)
		if i%3 == 0 {
			x = nil
		}
		rows = append(rows, []any{int64(i), x})
		sum += int64(i)
	}
	path := writeTempFile(t, "agg.parquet", s, rows)
	res := queryLast(t, fmt.Sprintf(
		"SELECT count(*) AS c, sum(n) AS s, count(x) AS nn FROM read_parquet('%s');", path))
	if norm(res[0]["c"]) != "1000" || norm(res[0]["s"]) != fmt.Sprint(sum) || norm(res[0]["nn"]) != "666" {
		t.Fatalf("aggregate mismatch: %v", res[0])
	}
}

func TestDuckDBEmptyFile(t *testing.T) {
	s := mustSchema(t, Int64("n"), String("s"))
	path := writeTempFile(t, "empty.parquet", s, nil)
	res := queryLast(t, fmt.Sprintf("SELECT count(*) AS c FROM read_parquet('%s');", path))
	if norm(res[0]["c"]) != "0" {
		t.Fatalf("want 0 rows, got %v", res[0])
	}
	desc := queryLast(t, fmt.Sprintf("DESCRIBE SELECT * FROM read_parquet('%s');", path))
	if len(desc) != 2 || norm(desc[0]["column_type"]) != "BIGINT" || norm(desc[1]["column_type"]) != "VARCHAR" {
		t.Fatalf("empty-file schema wrong: %v", desc)
	}
}

func TestDuckDBMultiRowGroup(t *testing.T) {
	s := mustSchema(t, Int64("n").Required())
	path := filepath.Join(t.TempDir(), "multi.parquet")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w, err := NewWriter(f, s)
	if err != nil {
		t.Fatal(err)
	}
	for g := 0; g < 4; g++ {
		for i := 0; i < 250; i++ {
			if err := w.WriteRow(int64(g*250 + i)); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	res := queryLast(t, fmt.Sprintf(
		"SELECT count(*) AS c, sum(n) AS s, min(n) AS mn, max(n) AS mx FROM read_parquet('%s');",
		filepath.ToSlash(path)))
	if norm(res[0]["c"]) != "1000" || norm(res[0]["s"]) != "499500" ||
		norm(res[0]["mn"]) != "0" || norm(res[0]["mx"]) != "999" {
		t.Fatalf("multi row group mismatch: %v", res[0])
	}
}

func TestDuckDBEncrypted(t *testing.T) {
	key := "0123456789abcdef0123456789abcdef" // 32 bytes = AES-256
	s := mustSchema(t, Int64("n").Required(), String("s"), Float64("x"))
	rows := [][]any{
		{int64(1), "alpha", 1.5},
		{int64(2), nil, nil},
		{int64(3), "gamma", -2.25},
	}
	path := writeTempFile(t, "enc.parquet", s, rows, WithEncryption([]byte(key)))

	res := queryLast(t, fmt.Sprintf(`
PRAGMA add_parquet_key('k1', '%s');
SELECT count(*) AS c, sum(n) AS sn, max(s) AS mx
FROM read_parquet('%s', encryption_config={footer_key: 'k1'});`, key, path))
	if norm(res[0]["c"]) != "3" || norm(res[0]["sn"]) != "6" || norm(res[0]["mx"]) != "gamma" {
		t.Fatalf("encrypted read mismatch: %v", res[0])
	}

	// Reading without the key must fail.
	cmd := exec.Command(duckdbPath(t), "-json")
	cmd.Stdin = strings.NewReader(fmt.Sprintf("SELECT * FROM read_parquet('%s');", path))
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("read without key unexpectedly succeeded: %s", out)
	}
}

func TestDuckDBIngestRoundTrip(t *testing.T) {
	// The stated end goal: DuckDB ingests our minimal file and re-emits it
	// with its own Parquet writer.
	s := mustSchema(t, Int64("id").Required(), String("kind"), TimestampMicros("at", true), Float64("v"))
	ts := time.Date(2026, 7, 2, 9, 0, 0, 0, time.UTC)
	rows := [][]any{
		{int64(1), "click", ts, 0.5},
		{int64(2), "view", ts.Add(time.Second), nil},
		{int64(3), nil, ts.Add(2 * time.Second), 2.75},
	}
	path := writeTempFile(t, "events.parquet", s, rows)
	out := filepath.ToSlash(filepath.Join(t.TempDir(), "reencoded.parquet"))

	res := queryLast(t, fmt.Sprintf(`
CREATE TABLE events AS SELECT * FROM read_parquet('%s');
COPY events TO '%s' (FORMAT parquet);
SELECT count(*) AS c, sum(id) AS s, count(kind) AS k FROM read_parquet('%s');`,
		path, out, out))
	if norm(res[0]["c"]) != "3" || norm(res[0]["s"]) != "6" || norm(res[0]["k"]) != "2" {
		t.Fatalf("ingest round trip mismatch: %v", res[0])
	}
}
