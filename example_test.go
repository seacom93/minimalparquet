package minparquet_test

import (
	"bytes"
	"fmt"
	"log"
	"time"

	minparquet "github.com/seacom93/minimalparquet"
)

func Example() {
	schema, err := minparquet.NewSchema(
		minparquet.Int64("event_id").Required(),
		minparquet.String("kind"),
		minparquet.TimestampMicros("at", true),
		minparquet.Float64("value"),
	)
	if err != nil {
		log.Fatal(err)
	}

	var buf bytes.Buffer // any io.Writer works, e.g. an *os.File
	w, err := minparquet.NewWriter(&buf, schema)
	if err != nil {
		log.Fatal(err)
	}

	at := time.Date(2026, 7, 2, 9, 0, 0, 0, time.UTC)
	if err := w.WriteRow(int64(1), "click", at, 0.42); err != nil {
		log.Fatal(err)
	}
	if err := w.WriteRow(int64(2), nil, at, nil); err != nil { // nil writes null
		log.Fatal(err)
	}
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}

	fmt.Println(string(buf.Bytes()[:4]))
	// Output: PAR1
}

func ExampleWithEncryption() {
	schema, err := minparquet.NewSchema(
		minparquet.Int64("id").Required(),
		minparquet.String("secret"),
	)
	if err != nil {
		log.Fatal(err)
	}

	key := []byte("0123456789abcdef0123456789abcdef") // 32 bytes selects AES-256

	var buf bytes.Buffer
	w, err := minparquet.NewWriter(&buf, schema, minparquet.WithEncryption(key))
	if err != nil {
		log.Fatal(err)
	}
	if err := w.WriteRow(int64(1), "hunter2"); err != nil {
		log.Fatal(err)
	}
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}

	// Encrypted files carry the PARE magic and are unreadable without the key.
	fmt.Println(string(buf.Bytes()[:4]))
	fmt.Println(bytes.Contains(buf.Bytes(), []byte("hunter2")))
	// Output:
	// PARE
	// false
}

func ExampleWriter_WriteRowMap() {
	schema, err := minparquet.NewSchema(
		minparquet.Int64("id").Required(),
		minparquet.String("name"),
		minparquet.Float64("score"),
	)
	if err != nil {
		log.Fatal(err)
	}

	var buf bytes.Buffer
	w, err := minparquet.NewWriter(&buf, schema)
	if err != nil {
		log.Fatal(err)
	}

	// Missing keys are written as null.
	err = w.WriteRowMap(map[string]any{"id": 7, "name": "alice"})
	if err != nil {
		log.Fatal(err)
	}
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}

	fmt.Println(err == nil)
	// Output: true
}
