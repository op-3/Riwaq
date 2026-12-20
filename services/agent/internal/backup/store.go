package backup

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	Suffix = ".riwaq-backup"

	Everything = "everything" // databases, settings, secrets, certificates and stored files
	Database   = "database"   // databases only

	Manual    = "manual"
	Scheduled = "scheduled"
	Update    = "update"  // taken by an update before it changes anything
	Safety    = "restore" // taken by a restore before it replaces anything
)

var idForm = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)

// ValidID says whether s names a backup.
func ValidID(s string) bool { return idForm.MatchString(s) }

// NewID names a backup by its time, so that names sort by age.
func NewID(now time.Time) string {
	b := make([]byte, 3)
	rand.Read(b)
	return now.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b)
}

// Copy is the state of one backup at one destination.
type Copy struct {
	State  string    `json:"state"` // done, failed
	At     time.Time `json:"at"`
	Detail string    `json:"detail,omitempty"`
}

// Description is what can be known about a backup without its key. It holds no secret and no data.
type Description struct {
	ID         string            `json:"id"`
	Created    time.Time         `json:"created"`
	Ended      time.Time         `json:"ended"`
	Reason     string            `json:"reason"`
	Scope      string            `json:"scope"`
	Schedule   string            `json:"schedule,omitempty"`
	Note       string            `json:"note,omitempty"`
	Version    string            `json:"version"`              // Riwaq's version when it was taken
	Components map[string]string `json:"components,omitempty"` // component → image content ID
	Databases  []string          `json:"databases"`
	// Rows is the exact number of rows of each table of each database, from the dump's own snapshot. A restore
	// is checked against it.
	Rows       map[string]map[string]int64 `json:"rows,omitempty"`
	Files      int                         `json:"files"`
	Objects    int                         `json:"objects"` // stored files of Drive
	Size       int64                       `json:"size"`
	SHA256     string                      `json:"sha256"`
	KeyID      string                      `json:"keyId"`
	VerifiedAt *time.Time                  `json:"verifiedAt,omitempty"`
	Copies     map[string]Copy             `json:"copies"`
	OpID       string                      `json:"operation,omitempty"`
}

// Destination is a place backups are kept.
type Destination struct {
	ID   string `json:"id"`   // local, second
	Path string `json:"path"` // on the server
}

// Store keeps backups in a directory, with a second copy in another when it is a separate mount.
type Store struct {
	Dir    string // /opt/riwaq/backups
	Second string // /opt/riwaq/backups-second: an NFS or SMB share or another disk, mounted there by the administrator
	Key    string // /opt/riwaq/secrets/backup.key
	Root   string // /opt/riwaq: a second copy on the same disk as this protects from nothing
}

// LoadKey reads the backup key, making one the first time.
func (s Store) LoadKey(create bool) ([]byte, error) {
	raw, err := os.ReadFile(s.Key)
	if errors.Is(err, os.ErrNotExist) && create {
		k := make([]byte, 32)
		if _, err := rand.Read(k); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(s.Key, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			return s.LoadKey(false)
		} else if err != nil {
			return nil, err
		}
		if _, err := f.WriteString(base64.StdEncoding.EncodeToString(k) + "\n"); err != nil {
			f.Close()
			return nil, err
		}
		if err := f.Sync(); err != nil {
			f.Close()
			return nil, err
		}
		return k, f.Close()
	}
	if err != nil {
		return nil, err
	}
	return ParseKey(string(raw))
}

// ParseKey reads a key as it is written in the key file and in the recovery key administrators keep.
func ParseKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "riwaq-backup-key:")
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(k) != 32 {
		return nil, errors.New("backup: this is not a Riwaq backup key")
	}
	return k, nil
}

func (s Store) path(dir, id, suffix string) string { return filepath.Join(dir, id+suffix) }

// File is the path of a backup in the main directory.
func (s Store) File(id string) string { return s.path(s.Dir, id, Suffix) }

// List returns the descriptions of the backups in the main directory, newest first.
func (s Store) List() ([]Description, error) {
	names, err := filepath.Glob(filepath.Join(s.Dir, "*.json"))
	if err != nil {
		return nil, err
	}
	var out []Description
	for _, n := range names {
		id := strings.TrimSuffix(filepath.Base(n), ".json")
		if !ValidID(id) {
			continue
		}
		d, err := s.Get(id)
		if err != nil {
			continue
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b Description) int { return strings.Compare(b.ID, a.ID) })
	return out, nil
}

// Get reads one description. A backup whose file is gone is not listed.
func (s Store) Get(id string) (Description, error) {
	if !ValidID(id) {
		return Description{}, os.ErrNotExist
	}
	raw, err := os.ReadFile(s.path(s.Dir, id, ".json"))
	if err != nil {
		return Description{}, err
	}
	var d Description
	if err := json.Unmarshal(raw, &d); err != nil || d.ID != id {
		return Description{}, fmt.Errorf("backup: the description of %s can't be read", id)
	}
	if _, err := os.Stat(s.File(id)); err != nil {
		return Description{}, err
	}
	return d, nil
}

// Save writes a description so that a crash leaves the old or the new one.
func (s Store) Save(d Description) error { return writeJSON(s.path(s.Dir, d.ID, ".json"), d) }

func writeJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// Delete removes a backup from every destination.
func (s Store) Delete(id string) error {
	if !ValidID(id) {
		return os.ErrNotExist
	}
	for _, dir := range []string{s.Dir, s.Second} {
		if dir == "" {
			continue
		}
		for _, suffix := range []string{Suffix, ".json"} {
			if err := os.Remove(s.path(dir, id, suffix)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// SecondReady says whether the second destination can hold copies: it must exist and be a mount of its own,
// because a copy on the same disk protects from nothing.
func (s Store) SecondReady() (bool, string) {
	if s.Second == "" {
		return false, "not_configured"
	}
	info, err := os.Stat(s.Second)
	if err != nil || !info.IsDir() {
		return false, "missing"
	}
	separate, err := otherDevice(s.Second, s.Root)
	if err != nil {
		return false, "unreadable"
	}
	if !separate {
		return false, "same_disk"
	}
	probe := filepath.Join(s.Second, ".riwaq-write-test")
	if err := os.WriteFile(probe, []byte("x"), 0o600); err != nil {
		return false, "read_only"
	}
	os.Remove(probe)
	return true, ""
}

// CopySecond copies a finished backup to the second destination and checks the copy against its checksum.
func (s Store) CopySecond(d Description) error {
	src, err := os.Open(s.File(d.ID))
	if err != nil {
		return err
	}
	defer src.Close()
	partial := s.path(s.Second, "."+d.ID, ".partial")
	dst, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(dst, h), src)
	if err == nil {
		err = dst.Sync()
	}
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != d.SHA256 {
		err = errors.New("the copy differs from the backup")
	}
	if err != nil {
		os.Remove(partial)
		return err
	}
	// Read back from the share: what was written must be what is there.
	if sum, err := FileSum(partial); err != nil || sum != d.SHA256 {
		os.Remove(partial)
		return errors.New("the copy read back from the second destination differs")
	}
	if err := os.Rename(partial, s.File2(d.ID)); err != nil {
		return err
	}
	return writeJSON(s.path(s.Second, d.ID, ".json"), d)
}

// File2 is the path of a backup's second copy.
func (s Store) File2(id string) string { return s.path(s.Second, id, Suffix) }

// FileSum is the SHA-256 of a file.
func FileSum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Space is the size and free space of the disk holding a directory.
type Space struct {
	Total int64 `json:"total"`
	Free  int64 `json:"free"`
}
