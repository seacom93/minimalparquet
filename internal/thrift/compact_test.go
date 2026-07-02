package thrift

import (
	"bytes"
	"testing"
)

func TestGoldenBytes(t *testing.T) {
	cases := []struct {
		name string
		fn   func(e *Encoder)
		want []byte
	}{
		{
			"i32 field 1 value 1",
			func(e *Encoder) { e.StructBegin(); e.I32Field(1, 1); e.StructEnd() },
			[]byte{0x15, 0x02, 0x00},
		},
		{
			"i32 field 1 value -1",
			func(e *Encoder) { e.StructBegin(); e.I32Field(1, -1); e.StructEnd() },
			[]byte{0x15, 0x01, 0x00},
		},
		{
			"i32 min value",
			func(e *Encoder) { e.StructBegin(); e.I32Field(1, -2147483648); e.StructEnd() },
			[]byte{0x15, 0xFF, 0xFF, 0xFF, 0xFF, 0x0F, 0x00},
		},
		{
			"i64 max value",
			func(e *Encoder) { e.StructBegin(); e.I64Field(1, 9223372036854775807); e.StructEnd() },
			[]byte{0x16, 0xFE, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x01, 0x00},
		},
		{
			"bool true then false, delta headers",
			func(e *Encoder) { e.StructBegin(); e.BoolField(1, true); e.BoolField(2, false); e.StructEnd() },
			[]byte{0x11, 0x12, 0x00},
		},
		{
			"field ID delta 16 uses long form",
			func(e *Encoder) { e.StructBegin(); e.I32Field(16, 0); e.StructEnd() },
			[]byte{0x05, 0x20, 0x00, 0x00},
		},
		{
			"string field",
			func(e *Encoder) { e.StructBegin(); e.StringField(2, "ab"); e.StructEnd() },
			[]byte{0x28, 0x02, 'a', 'b', 0x00},
		},
		{
			"short i32 list",
			func(e *Encoder) {
				e.StructBegin()
				e.ListField(1, TI32, 3)
				e.ElemI32(1)
				e.ElemI32(2)
				e.ElemI32(3)
				e.StructEnd()
			},
			[]byte{0x19, 0x35, 0x02, 0x04, 0x06, 0x00},
		},
		{
			"nested struct with delta continuation",
			func(e *Encoder) {
				e.StructBegin()
				e.I32Field(1, 5)
				e.StructField(3)
				e.StructBegin()
				e.I64Field(1, 7)
				e.StructEnd()
				e.I32Field(4, 9)
				e.StructEnd()
			},
			[]byte{0x15, 0x0A, 0x2C, 0x16, 0x0E, 0x00, 0x15, 0x12, 0x00},
		},
		{
			"byte field",
			func(e *Encoder) { e.StructBegin(); e.ByteField(1, -3); e.StructEnd() },
			[]byte{0x13, 0xFD, 0x00},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := &Encoder{}
			tc.fn(e)
			if !bytes.Equal(e.Bytes(), tc.want) {
				t.Errorf("got % X, want % X", e.Bytes(), tc.want)
			}
		})
	}
}

func TestLongList(t *testing.T) {
	e := &Encoder{}
	e.StructBegin()
	e.ListField(1, TI32, 20)
	for i := 0; i < 20; i++ {
		e.ElemI32(0)
	}
	e.StructEnd()
	want := append([]byte{0x19, 0xF5, 0x14}, append(bytes.Repeat([]byte{0x00}, 20), 0x00)...)
	if !bytes.Equal(e.Bytes(), want) {
		t.Errorf("got % X, want % X", e.Bytes(), want)
	}
}
