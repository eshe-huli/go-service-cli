// Package id makes and reads UUIDs from the platform's cryptographic random
// source (EDGE). Choose the version by what the identifier is for: V7 is
// time-ordered (records, events, rows that index well), V4 is random (public
// references and correlation IDs that must not reveal time or order), and V5
// derives the same key from the same business operation (idempotency keys).
package id

import (
	"crypto/rand"
	"crypto/sha1" // #nosec G505 -- RFC 9562 defines UUIDv5 with SHA-1; it is a name hash, not a security control.
	"encoding/binary"
	"encoding/hex"
	"errors"
	"time"
)

// UUID is a 128-bit identifier in RFC 9562 layout.
type UUID [16]byte

// Nil is the all-zero UUID; it never names anything.
var Nil UUID

// ErrInvalid means the text is not a canonical UUID.
var ErrInvalid = errors.New("must be a UUID such as 0193b9f0-8e4c-7a10-9f3e-2b6d4c1a5e77")

// NewV4 is a random UUID.
func NewV4() UUID {
	var u UUID
	random(u[:])
	u[6] = (u[6] & 0x0f) | 0x40
	u[8] = (u[8] & 0x3f) | 0x80
	return u
}

// NewV7 is a time-ordered UUID: 48 bits of Unix milliseconds, then randomness.
func NewV7() UUID {
	var u UUID
	random(u[6:])
	ms := uint64(time.Now().UnixMilli())
	var t [8]byte
	binary.BigEndian.PutUint64(t[:], ms)
	copy(u[:6], t[2:])
	u[6] = (u[6] & 0x0f) | 0x70
	u[8] = (u[8] & 0x3f) | 0x80
	return u
}

// NewV5 derives a stable UUID from a namespace and a name, so the same
// business operation always produces the same key.
func NewV5(namespace UUID, name string) UUID {
	h := sha1.New() // #nosec G401 -- see the import note.
	h.Write(namespace[:])
	h.Write([]byte(name))
	var u UUID
	copy(u[:], h.Sum(nil))
	u[6] = (u[6] & 0x0f) | 0x50
	u[8] = (u[8] & 0x3f) | 0x80
	return u
}

// Parse reads the canonical 8-4-4-4-12 hexadecimal form.
func Parse(s string) (UUID, error) {
	var u UUID
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return Nil, ErrInvalid
	}
	hexText := s[0:8] + s[9:13] + s[14:18] + s[19:23] + s[24:36]
	if _, err := hex.Decode(u[:], []byte(hexText)); err != nil {
		return Nil, ErrInvalid
	}
	return u, nil
}

// IsZero reports whether u is Nil.
func (u UUID) IsZero() bool { return u == Nil }

// Version is the RFC 9562 version number.
func (u UUID) Version() int { return int(u[6] >> 4) }

func (u UUID) String() string {
	var b [36]byte
	hex.Encode(b[0:8], u[0:4])
	b[8] = '-'
	hex.Encode(b[9:13], u[4:6])
	b[13] = '-'
	hex.Encode(b[14:18], u[6:8])
	b[18] = '-'
	hex.Encode(b[19:23], u[8:10])
	b[23] = '-'
	hex.Encode(b[24:36], u[10:16])
	return string(b[:])
}

// random fills b from crypto/rand. Since Go 1.24 Read never fails; a failure
// on an older toolchain means the platform has no entropy, and no identifier
// may be issued.
func random(b []byte) {
	if _, err := rand.Read(b); err != nil {
		panic("id: the platform random source failed: " + err.Error())
	}
}
