package records

import (
	"encoding/binary"
	"hash/crc32"
)

// MaxValue is the largest allowed payload in bytes.
const MaxValue = 1 << 20
const maxName = 80
const overhead = 1 + 1 + 8 + 4

// The format is one format byte, a length-prefixed name, a little-endian
// version, the payload and a little-endian CRC of all preceding bytes.
func encode(name string, r Record) ([]byte, error) {
	if !validName(name) || r.Version == 0 {
		return nil, ErrFormat
	}
	if len(r.Value) > MaxValue {
		return nil, ErrSize
	}
	n := len(name)
	total := overhead + n + len(r.Value)
	buf := make([]byte, total)
	buf[0] = 1
	buf[1] = byte(n)
	copy(buf[2:], name)
	binary.LittleEndian.PutUint64(buf[2+n:], r.Version)
	copy(buf[10+n:], r.Value)
	end := total - 4
	binary.LittleEndian.PutUint32(buf[end:], crc32.ChecksumIEEE(buf[:end]))
	return buf, nil
}

func decode(name string, buf []byte) (Record, error) {
	n := len(name)
	if !validName(name) || len(buf) < overhead+n || len(buf) > overhead+n+MaxValue ||
		buf[0] != 1 || int(buf[1]) != n || string(buf[2:2+n]) != name {
		return Record{}, ErrFormat
	}
	v := binary.LittleEndian.Uint64(buf[2+n:])
	if v == 0 {
		return Record{}, ErrFormat
	}
	end := len(buf) - 4
	if crc32.ChecksumIEEE(buf[:end]) != binary.LittleEndian.Uint32(buf[end:]) {
		return Record{}, ErrFormat
	}
	return Record{Version: v, Value: buf[10+n : end : end]}, nil
}
