// Command events writes a small example event batch as events.parquet and an
// AES-256 encrypted copy as events_enc.parquet in the current directory.
package main

import (
	"fmt"
	"log"
	"os"
	"time"

	minparquet "github.com/seacom93/minimalparquet"
)

func main() {
	schema, err := minparquet.NewSchema(
		minparquet.Int64("event_id").Required(),
		minparquet.String("kind"),
		minparquet.TimestampMicros("at", true),
		minparquet.Float64("value"),
		minparquet.UUID("trace_id"),
	)
	if err != nil {
		log.Fatal(err)
	}

	at := time.Date(2026, 7, 2, 9, 0, 0, 0, time.UTC)
	rows := [][]any{
		{int64(1), "click", at, 0.42, "0195b7a4-83fe-7cc3-8000-3f2a51b9c001"},
		{int64(2), "view", at.Add(time.Second), nil, "0195b7a4-83fe-7cc3-8000-3f2a51b9c002"},
		{int64(3), nil, at.Add(2 * time.Second), 2.75, nil},
	}

	write := func(name string, opts ...minparquet.Option) {
		f, err := os.Create(name)
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		w, err := minparquet.NewWriter(f, schema, opts...)
		if err != nil {
			log.Fatal(err)
		}
		for _, r := range rows {
			if err := w.WriteRow(r...); err != nil {
				log.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			log.Fatal(err)
		}
		st, _ := os.Stat(name)
		fmt.Printf("%s: %d bytes\n", name, st.Size())
	}

	write("events.parquet")
	write("events_enc.parquet", minparquet.WithEncryption([]byte("0123456789abcdef0123456789abcdef")))
}
