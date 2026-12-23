package meetings

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Drive is Riwaq Drive's private listener as Meet reaches it, to keep recordings in organizers' spaces. Every call
// names the person Meet acts for; Drive decides as for that person's own pages (see Drive's internal/api/products.go).
type Drive struct {
	URL    string // http://…:8090
	Secret string // Drive's MEET_SECRET
	HTTP   *http.Client
}

// DriveError is Drive's answer to a request it refused.
type DriveError struct {
	Status int
	Code   string
}

func (e *DriveError) Error() string { return fmt.Sprintf("drive: %d %s", e.Status, e.Code) }

// Final reports whether trying again later can't help: the person can't use Drive, it is too large or not allowed,
// the upload is gone. Out of space can change, so it is not final; nor are Drive being down or busy.
func (e *DriveError) Final() bool {
	switch {
	case e.Status == http.StatusInsufficientStorage, e.Status >= 500, e.Status == http.StatusTooManyRequests,
		e.Code == "directory_unavailable":
		return false
	}
	return true
}

type driveUpload struct {
	ID       uuid.UUID `json:"id"`
	PartSize int64     `json:"partSize"`
	Parts    int       `json:"parts"`
	Received []int     `json:"received"`
}

func (d *Drive) call(ctx context.Context, method, path string, owner uuid.UUID, body io.Reader, size int64, headers map[string]string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(d.URL, "/")+"/internal/v1/meet"+path+sep+"owner="+url.QueryEscape(owner.String()), body)
	if err != nil {
		return err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	req.Header.Set("Authorization", "Bearer "+d.Secret)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	c := d.HTTP
	if c == nil {
		c = http.DefaultClient
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		var e struct{ Code string }
		_ = json.Unmarshal(b, &e)
		return &DriveError{Status: res.StatusCode, Code: e.Code}
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

func (d *Drive) send(ctx context.Context, method, path string, owner uuid.UUID, in, out any) error {
	var body io.Reader
	size := int64(-1)
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, size = bytes.NewReader(b), int64(len(b))
	}
	return d.call(ctx, method, path, owner, body, size, map[string]string{"Content-Type": "application/json"}, out)
}

func (d *Drive) Begin(ctx context.Context, owner uuid.UUID, folder, name string, size int64) (driveUpload, error) {
	var u driveUpload
	err := d.send(ctx, "POST", "/uploads", owner, map[string]any{"folder": folder, "name": name, "size": size}, &u)
	return u, err
}

func (d *Drive) Upload(ctx context.Context, owner, id uuid.UUID) (driveUpload, error) {
	var u driveUpload
	err := d.send(ctx, "GET", "/uploads/"+id.String(), owner, nil, &u)
	return u, err
}

func (d *Drive) Part(ctx context.Context, owner, id uuid.UUID, n int, data []byte) error {
	sum := sha256.Sum256(data)
	return d.call(ctx, "PUT", "/uploads/"+id.String()+"/parts/"+strconv.Itoa(n), owner, bytes.NewReader(data), int64(len(data)),
		map[string]string{"Content-Type": "application/octet-stream", "X-Riwaq-Checksum": base64.StdEncoding.EncodeToString(sum[:])}, nil)
}

func (d *Drive) Complete(ctx context.Context, owner, id uuid.UUID) (uuid.UUID, error) {
	var v struct {
		ID uuid.UUID `json:"id"`
	}
	err := d.send(ctx, "POST", "/uploads/"+id.String()+"/complete", owner, nil, &v)
	return v.ID, err
}

func (d *Drive) Cancel(ctx context.Context, owner, id uuid.UUID) error {
	return d.send(ctx, "DELETE", "/uploads/"+id.String(), owner, nil, nil)
}

// Access lets these people view the item, or everyone in the organization with its link (whose token it returns).
// Unless outside, Drive never lets it be shared by link with people outside.
func (d *Drive) Access(ctx context.Context, owner, item uuid.UUID, viewers []uuid.UUID, organization, outside bool) (string, error) {
	var out struct {
		Link *struct {
			Token string `json:"token"`
		} `json:"link"`
	}
	err := d.send(ctx, "POST", "/items/"+item.String()+"/access", owner, map[string]any{"viewers": viewers, "organization": organization, "outside": outside}, &out)
	if out.Link != nil {
		return out.Link.Token, err
	}
	return "", err
}

// Storage is the person's Drive space: used (with uploads on their way) and their quota, if they have one.
func (d *Drive) Storage(ctx context.Context, owner uuid.UUID) (used int64, quota *int64, orgFull bool, err error) {
	var v struct {
		Quota   *int64 `json:"quota"`
		Used    int64  `json:"used"`
		OrgFull bool   `json:"organizationFull"`
	}
	err = d.send(ctx, "GET", "/storage", owner, nil, &v)
	return v.Used, v.Quota, v.OrgFull, err
}

// Item tells whether the item is still there for its owner: found, and in their trash or not.
func (d *Drive) Item(ctx context.Context, owner, item uuid.UUID) (found, trashed bool, err error) {
	var v struct {
		Trashed bool `json:"trashed"`
	}
	err = d.send(ctx, "GET", "/items/"+item.String(), owner, nil, &v)
	if e := (*DriveError)(nil); errors.As(err, &e) && e.Status == http.StatusNotFound {
		return false, false, nil
	}
	return err == nil, v.Trashed, err
}

// Trash puts the item in its owner's trash; one already there, or gone, is no error.
func (d *Drive) Trash(ctx context.Context, owner, item uuid.UUID) error {
	err := d.send(ctx, "DELETE", "/items/"+item.String(), owner, nil, nil)
	if e := (*DriveError)(nil); errors.As(err, &e) && (e.Status == http.StatusNotFound || e.Code == "in_trash") {
		return nil
	}
	return err
}

// Alive reports whether Drive's private listener answers.
func (d *Drive) Alive(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(d.URL, "/")+"/healthz", nil)
	if err != nil {
		return false
	}
	c := d.HTTP
	if c == nil {
		c = http.DefaultClient
	}
	res, err := c.Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK
}
