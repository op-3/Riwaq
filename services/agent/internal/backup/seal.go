// Package backup writes, checks and reads Riwaq's backups. A backup is one file, encrypted as a whole with the
// installation's backup key; next to it a small description without secrets says what it holds.
package backup

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
)

const (
	magic     = "RIWAQ-BACKUP-1\n"
	chunkSize = 64 << 10
	prefixLen = 7
	headerLen = len(magic) + 8 + prefixLen
)

var (
	ErrNotBackup = errors.New("backup: not a Riwaq backup")
	ErrWrongKey  = errors.New("backup: made with another backup key")
	ErrDamaged   = errors.New("backup: the file is damaged or was changed")
)

// KeyID names a key without revealing it: the first 8 bytes of its SHA-256.
func KeyID(key []byte) [8]byte {
	s := sha256.Sum256(key)
	var id [8]byte
	copy(id[:], s[:8])
	return id
}

// sealer encrypts a stream in chunks (the STREAM construction): every chunk has its own nonce made of a random
// prefix, its number and a flag for the last chunk, so that chunks can't be reordered, dropped or cut off.
type sealer struct {
	w      io.Writer
	aead   cipher.AEAD
	header []byte
	prefix [prefixLen]byte
	n      uint32
	buf    []byte
	closed bool
}

func newSealer(w io.Writer, key []byte) (*sealer, error) {
	aead, err := gcm(key)
	if err != nil {
		return nil, err
	}
	s := &sealer{w: w, aead: aead, buf: make([]byte, 0, chunkSize)}
	if _, err := rand.Read(s.prefix[:]); err != nil {
		return nil, err
	}
	id := KeyID(key)
	s.header = append(append([]byte(magic), id[:]...), s.prefix[:]...)
	_, err = w.Write(s.header)
	return s, err
}

func gcm(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, errors.New("backup: the key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func nonce(prefix [prefixLen]byte, n uint32, last bool) []byte {
	b := make([]byte, 12)
	copy(b, prefix[:])
	binary.BigEndian.PutUint32(b[prefixLen:], n)
	if last {
		b[11] = 1
	}
	return b
}

func (s *sealer) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		take := min(chunkSize-len(s.buf), len(p))
		s.buf = append(s.buf, p[:take]...)
		p, written = p[take:], written+take
		// A full chunk is written only once more data follows, so that the last chunk is never empty unless the
		// whole stream is.
		if len(s.buf) == chunkSize && len(p) > 0 {
			if err := s.flush(false); err != nil {
				return written, err
			}
		}
	}
	return written, nil
}

func (s *sealer) flush(last bool) error {
	if s.n == ^uint32(0) {
		return errors.New("backup: too large")
	}
	out := s.aead.Seal(nil, nonce(s.prefix, s.n, last), s.buf, s.header)
	s.n++
	s.buf = s.buf[:0]
	_, err := s.w.Write(out)
	return err
}

// Close writes the last chunk. Without it the backup can't be read: a cut-off file is detected, never accepted.
func (s *sealer) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	return s.flush(true)
}

// opener decrypts what a sealer wrote and fails on any change, on a missing end and on data after the end.
type opener struct {
	r      *bufio.Reader
	aead   cipher.AEAD
	header []byte
	prefix [prefixLen]byte
	n      uint32
	plain  []byte
	done   bool
	chunk  []byte
}

func newOpener(r io.Reader, key []byte) (*opener, error) {
	header := make([]byte, headerLen)
	if _, err := io.ReadFull(r, header); err != nil || !bytes.Equal(header[:len(magic)], []byte(magic)) {
		return nil, ErrNotBackup
	}
	id := KeyID(key)
	if !bytes.Equal(header[len(magic):len(magic)+8], id[:]) {
		return nil, ErrWrongKey
	}
	aead, err := gcm(key)
	if err != nil {
		return nil, err
	}
	o := &opener{r: bufio.NewReaderSize(r, 2*chunkSize), aead: aead, header: header, chunk: make([]byte, chunkSize+aead.Overhead())}
	copy(o.prefix[:], header[len(magic)+8:])
	return o, nil
}

// PeekKeyID reads the key ID a backup file was made with.
func PeekKeyID(r io.Reader) ([8]byte, error) {
	var id [8]byte
	header := make([]byte, headerLen)
	if _, err := io.ReadFull(r, header); err != nil || !bytes.Equal(header[:len(magic)], []byte(magic)) {
		return id, ErrNotBackup
	}
	copy(id[:], header[len(magic):])
	return id, nil
}

func (o *opener) Read(p []byte) (int, error) {
	for len(o.plain) == 0 {
		if o.done {
			return 0, io.EOF
		}
		n, err := io.ReadFull(o.r, o.chunk)
		last := false
		switch {
		case errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF):
			last = true
		case err != nil:
			return 0, err
		default:
			// A full chunk is the last one when nothing follows it.
			if _, err := o.r.Peek(1); errors.Is(err, io.EOF) {
				last = true
			} else if err != nil {
				return 0, err
			}
		}
		plain, err := o.aead.Open(nil, nonce(o.prefix, o.n, last), o.chunk[:n], o.header)
		if err != nil {
			return 0, ErrDamaged
		}
		o.n++
		o.plain, o.done = plain, last
	}
	n := copy(p, o.plain)
	o.plain = o.plain[n:]
	return n, nil
}
