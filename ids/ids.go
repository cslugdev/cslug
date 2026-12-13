// Package ids makes UUIDv7 identifiers: time-ordered (good for b-tree indexes), random enough to be unguessable.
package ids

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"sync"
	"time"
)

var (
	mu       sync.Mutex
	lastMs   int64
	sequence uint16
)

// New returns a UUIDv7 string ("0193b1c2-…"). Ids made in the same millisecond still sort in creation order.
func New() string { return NewAt(time.Now()) }

// NewAt makes a UUIDv7 for time t (tests with a fake clock).
func NewAt(t time.Time) string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	ms := t.UnixMilli()
	mu.Lock()
	if ms <= lastMs {
		ms = lastMs
		sequence++
		if sequence > 0x0fff { // counter full: borrow the next millisecond (RFC 9562 §6.2)
			lastMs++
			ms = lastMs
			sequence = 0
		}
	} else {
		lastMs = ms
		sequence = binary.BigEndian.Uint16(b[6:8]) & 0x07ff // random start, room to count up
	}
	seq := sequence
	mu.Unlock()
	b[0], b[1], b[2], b[3], b[4], b[5] = byte(ms>>40), byte(ms>>32), byte(ms>>24), byte(ms>>16), byte(ms>>8), byte(ms)
	b[6] = 0x70 | byte(seq>>8)&0x0f // version 7, 12 bits of counter (rand_a)
	b[7] = byte(seq)
	b[8] = 0x80 | b[8]&0x3f // variant
	var s [36]byte
	hex.Encode(s[0:8], b[0:4])
	s[8] = '-'
	hex.Encode(s[9:13], b[4:6])
	s[13] = '-'
	hex.Encode(s[14:18], b[6:8])
	s[18] = '-'
	hex.Encode(s[19:23], b[8:10])
	s[23] = '-'
	hex.Encode(s[24:], b[10:])
	return string(s[:])
}
