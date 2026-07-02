// Package thrift implements the write-only subset of the Apache Thrift
// compact protocol needed to serialize Parquet file metadata.
//
// Reference:
// https://github.com/apache/thrift/blob/master/doc/specs/thrift-compact-protocol.md
package thrift

// Compact protocol type IDs (field-header nibble values).
const (
	TBoolTrue  byte = 1
	TBoolFalse byte = 2
	TByte      byte = 3
	TI16       byte = 4
	TI32       byte = 5
	TI64       byte = 6
	TDouble    byte = 7
	TBinary    byte = 8
	TList      byte = 9
	TSet       byte = 10
	TMap       byte = 11
	TStruct    byte = 12
)

// Encoder serializes Thrift structs in the compact protocol. Structs are
// opened with StructBegin and closed with StructEnd; fields are written with
// the *Field methods, which handle field-ID delta encoding. Fields must be
// written in increasing field-ID order within a struct.
type Encoder struct {
	buf  []byte
	last []int16 // last field ID written, one entry per open struct
}

// Bytes returns the serialized output accumulated so far.
func (e *Encoder) Bytes() []byte { return e.buf }

// Len returns the number of bytes accumulated so far.
func (e *Encoder) Len() int { return len(e.buf) }

// StructBegin opens a struct scope (top-level or after StructField).
func (e *Encoder) StructBegin() { e.last = append(e.last, 0) }

// StructEnd writes the stop field and closes the current struct scope.
func (e *Encoder) StructEnd() {
	e.buf = append(e.buf, 0)
	e.last = e.last[:len(e.last)-1]
}

func (e *Encoder) varint(v uint64) {
	for v >= 0x80 {
		e.buf = append(e.buf, byte(v)|0x80)
		v >>= 7
	}
	e.buf = append(e.buf, byte(v))
}

func (e *Encoder) zigzag(v int64) {
	e.varint(uint64(v<<1) ^ uint64(v>>63))
}

func (e *Encoder) fieldHeader(id int16, typ byte) {
	i := len(e.last) - 1
	delta := id - e.last[i]
	if delta > 0 && delta <= 15 {
		e.buf = append(e.buf, byte(delta)<<4|typ)
	} else {
		e.buf = append(e.buf, typ)
		e.zigzag(int64(id))
	}
	e.last[i] = id
}

// BoolField writes a bool field; the value is carried in the type nibble.
func (e *Encoder) BoolField(id int16, v bool) {
	if v {
		e.fieldHeader(id, TBoolTrue)
	} else {
		e.fieldHeader(id, TBoolFalse)
	}
}

// ByteField writes an i8 field.
func (e *Encoder) ByteField(id int16, v int8) {
	e.fieldHeader(id, TByte)
	e.buf = append(e.buf, byte(v))
}

// I16Field writes an i16 field.
func (e *Encoder) I16Field(id int16, v int16) {
	e.fieldHeader(id, TI16)
	e.zigzag(int64(v))
}

// I32Field writes an i32 field. Thrift enums are i32.
func (e *Encoder) I32Field(id int16, v int32) {
	e.fieldHeader(id, TI32)
	e.zigzag(int64(v))
}

// I64Field writes an i64 field.
func (e *Encoder) I64Field(id int16, v int64) {
	e.fieldHeader(id, TI64)
	e.zigzag(v)
}

// BinaryField writes a binary field.
func (e *Encoder) BinaryField(id int16, v []byte) {
	e.fieldHeader(id, TBinary)
	e.varint(uint64(len(v)))
	e.buf = append(e.buf, v...)
}

// StringField writes a string field (same wire format as binary).
func (e *Encoder) StringField(id int16, v string) {
	e.fieldHeader(id, TBinary)
	e.varint(uint64(len(v)))
	e.buf = append(e.buf, v...)
}

// ListField writes a list field header. The caller must then write exactly
// size elements using the Elem* methods (or StructBegin/StructEnd pairs for
// struct elements).
func (e *Encoder) ListField(id int16, elemType byte, size int) {
	e.fieldHeader(id, TList)
	if size < 15 {
		e.buf = append(e.buf, byte(size)<<4|elemType)
	} else {
		e.buf = append(e.buf, 0xF0|elemType)
		e.varint(uint64(size))
	}
}

// StructField writes a struct field header. The caller must follow with
// StructBegin ... StructEnd.
func (e *Encoder) StructField(id int16) {
	e.fieldHeader(id, TStruct)
}

// ElemI32 writes an i32 list element.
func (e *Encoder) ElemI32(v int32) { e.zigzag(int64(v)) }

// ElemI64 writes an i64 list element.
func (e *Encoder) ElemI64(v int64) { e.zigzag(v) }

// ElemString writes a string list element.
func (e *Encoder) ElemString(v string) {
	e.varint(uint64(len(v)))
	e.buf = append(e.buf, v...)
}
