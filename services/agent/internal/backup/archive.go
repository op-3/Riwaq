package backup

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
)

// Inside the encrypted stream a backup is a list of entries, each a header, its data in frames, and the SHA-256
// of the data; an index of all entries closes it. Data streams in without being stored anywhere first.

const frame = 64 << 10

var entryName = regexp.MustCompile(`^(databases/[a-z0-9_]{1,63}\.pgdump|files/[A-Za-z0-9._/-]{1,200}|storage/[A-Za-z0-9._/=-]{1,1000})$`)

// Entry is one part of a backup.
type Entry struct {
	Name   string `json:"name"`
	Mode   uint32 `json:"mode,omitempty"` // file permissions, for files
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// ValidName says whether a name may appear in a backup: only these forms are ever written or read back.
func ValidName(name string) bool {
	return entryName.MatchString(name) && path.Clean(name) == name && !strings.Contains(name, "..") && !strings.Contains(name, "//")
}

type header struct {
	Name  string  `json:"name,omitempty"`
	Mode  uint32  `json:"mode,omitempty"`
	Index []Entry `json:"index,omitempty"`
	End   bool    `json:"end,omitempty"`
}

// Writer writes one backup.
type Writer struct {
	s       *sealer
	entries []Entry
	buf     []byte
}

func NewWriter(w io.Writer, key []byte) (*Writer, error) {
	s, err := newSealer(w, key)
	if err != nil {
		return nil, err
	}
	return &Writer{s: s, buf: make([]byte, frame)}, nil
}

func (w *Writer) writeHeader(h header) error {
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	if err := binary.Write(w.s, binary.BigEndian, uint32(len(b))); err != nil {
		return err
	}
	_, err = w.s.Write(b)
	return err
}

// Add writes one entry from r until its end.
func (w *Writer) Add(name string, mode uint32, r io.Reader) (Entry, error) {
	if !ValidName(name) {
		return Entry{}, fmt.Errorf("backup: refused name %q", name)
	}
	if err := w.writeHeader(header{Name: name, Mode: mode & 0o777}); err != nil {
		return Entry{}, err
	}
	h := sha256.New()
	var size int64
	for {
		n, err := io.ReadFull(r, w.buf)
		if n > 0 {
			if err := binary.Write(w.s, binary.BigEndian, uint32(n)); err != nil {
				return Entry{}, err
			}
			if _, err := w.s.Write(w.buf[:n]); err != nil {
				return Entry{}, err
			}
			h.Write(w.buf[:n])
			size += int64(n)
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return Entry{}, err
		}
	}
	if err := binary.Write(w.s, binary.BigEndian, uint32(0)); err != nil {
		return Entry{}, err
	}
	sum := h.Sum(nil)
	if _, err := w.s.Write(sum); err != nil {
		return Entry{}, err
	}
	e := Entry{Name: name, Mode: mode & 0o777, Size: size, SHA256: fmt.Sprintf("%x", sum)}
	w.entries = append(w.entries, e)
	return e, nil
}

// Close writes the index and the end of the encrypted stream.
func (w *Writer) Close() ([]Entry, error) {
	if err := w.writeHeader(header{Index: w.entries, End: true}); err != nil {
		return nil, err
	}
	return w.entries, w.s.Close()
}

// Reader reads a backup entry by entry. Each entry's data is checked against its checksum as it is read, and the
// index at the end against everything read: a changed, missing, added or reordered entry fails.
type Reader struct {
	o       *opener
	entries []Entry
	cur     *entryReader
	index   []Entry
	done    bool
}

func NewReader(r io.Reader, key []byte) (*Reader, error) {
	o, err := newOpener(r, key)
	if err != nil {
		return nil, err
	}
	return &Reader{o: o}, nil
}

// Next returns the next entry and a reader of its data, or io.EOF after the index was checked.
func (r *Reader) Next() (Entry, io.Reader, error) {
	if r.cur != nil {
		if _, err := io.Copy(io.Discard, r.cur); err != nil {
			return Entry{}, nil, err
		}
		r.cur = nil
	}
	if r.done {
		return Entry{}, nil, io.EOF
	}
	var n uint32
	if err := binary.Read(r.o, binary.BigEndian, &n); err != nil || n == 0 || n > 16<<20 {
		return Entry{}, nil, ErrDamaged
	}
	raw := make([]byte, n)
	if _, err := io.ReadFull(r.o, raw); err != nil {
		return Entry{}, nil, ErrDamaged
	}
	var h header
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&h); err != nil {
		return Entry{}, nil, ErrDamaged
	}
	if h.End {
		if len(h.Index) != len(r.entries) {
			return Entry{}, nil, ErrDamaged
		}
		for i := range h.Index {
			if h.Index[i] != r.entries[i] {
				return Entry{}, nil, ErrDamaged
			}
		}
		// Nothing may follow the index.
		if m, _ := r.o.Read(make([]byte, 1)); m != 0 {
			return Entry{}, nil, ErrDamaged
		}
		r.done, r.index = true, h.Index
		return Entry{}, nil, io.EOF
	}
	if !ValidName(h.Name) {
		return Entry{}, nil, fmt.Errorf("backup: an entry has a refused name: %w", ErrDamaged)
	}
	r.cur = &entryReader{r: r, name: h.Name, mode: h.Mode, h: sha256.New()}
	return Entry{Name: h.Name, Mode: h.Mode}, r.cur, nil
}

// Entries are the entries read so far, with their checked sizes and checksums.
func (r *Reader) Entries() []Entry { return r.entries }

type entryReader struct {
	r    *Reader
	name string
	mode uint32
	left uint32
	size int64
	h    interface {
		Write([]byte) (int, error)
		Sum([]byte) []byte
	}
	closed bool
}

func (e *entryReader) Read(p []byte) (int, error) {
	if e.closed {
		return 0, io.EOF
	}
	for e.left == 0 {
		if err := binary.Read(e.r.o, binary.BigEndian, &e.left); err != nil || e.left > frame {
			return 0, ErrDamaged
		}
		if e.left == 0 {
			sum := make([]byte, 32)
			if _, err := io.ReadFull(e.r.o, sum); err != nil || !bytes.Equal(sum, e.h.Sum(nil)) {
				return 0, ErrDamaged
			}
			e.closed = true
			e.r.entries = append(e.r.entries, Entry{Name: e.name, Mode: e.mode, Size: e.size, SHA256: fmt.Sprintf("%x", sum)})
			return 0, io.EOF
		}
	}
	n, err := e.r.o.Read(p[:min(len(p), int(e.left))])
	if err != nil && !errors.Is(err, io.EOF) {
		return n, err
	}
	if n == 0 {
		return 0, ErrDamaged
	}
	e.left -= uint32(n)
	e.size += int64(n)
	e.h.Write(p[:n])
	return n, nil
}

// Check reads a whole backup and confirms that every entry is intact. It returns the entries.
func Check(r io.Reader, key []byte) ([]Entry, error) {
	br, err := NewReader(r, key)
	if err != nil {
		return nil, err
	}
	for {
		_, data, err := br.Next()
		if errors.Is(err, io.EOF) {
			return br.Entries(), nil
		}
		if err != nil {
			return nil, err
		}
		if _, err := io.Copy(io.Discard, data); err != nil {
			return nil, err
		}
	}
}
