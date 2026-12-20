package api

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"riwaq/common/httpx"
	"riwaq/drive/internal/files"
)

// The sharing API: who has access, roles given and taken back, requests, links, Shared Drives and their members,
// and the pages a link opens.

func (s *Server) sharingRoutes(r chi.Router) {
	r.Get("/items/{id}/access", s.do(s.access))
	r.Post("/items/{id}/shares", s.do(s.share))
	r.Delete("/items/{id}/shares/{kind}/{principal}", s.do(s.unshare))
	r.Put("/items/{id}/link", s.do(s.setLink))
	r.Delete("/items/{id}/link", s.do(s.removeLink))
	r.Post("/items/{id}/requests", s.do(s.requestAccess))
	r.Post("/items/{id}/owner", s.do(s.giveAway))
	r.Get("/shared", s.do(s.shared))
	r.Get("/requests", s.do(s.requests))
	r.Post("/requests/{id}", s.do(s.decide))
	r.Get("/directory", s.do(s.directory))
	r.Get("/drives", s.do(s.drives))
	r.Post("/drives", s.do(s.createDrive))
	r.Get("/drives/{id}", s.do(s.getDrive))
	r.Patch("/drives/{id}", s.do(s.updateDrive))
	r.Delete("/drives/{id}", s.do(s.deleteDrive))
	r.Get("/drives/{id}/members", s.do(s.members))
	r.Get("/drives/{id}/activity", s.do(s.driveActivity))
	r.Put("/drives/{id}/members", s.do(s.setMembers))
}

// linkRoutes, under /api/v1/links, are open without signing in: a link for people outside needs none. A link for the organization reads
// the session when there is one.
func (s *Server) linkRoutes(r chi.Router) {
	r.Use(s.driveOn)
	r.Get("/{token}", httpx.Handler(s.linkInfo))
	r.Post("/{token}/unlock", httpx.Handler(s.unlock))
	r.Get("/{token}/content", httpx.Handler(s.linkContent))
}

// driveOn refuses every link while Drive is off or in maintenance, or before the directory was read.
func (s *Server) driveOn(next http.Handler) http.Handler {
	return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if !s.Directory.Ready() {
			return errCopy
		}
		if a, ok := s.Directory.Copy.App(App); !ok || a.State != "on" {
			return httpx.E(http.StatusServiceUnavailable, "app_off", "Riwaq Drive is not available now.")
		}
		w.Header().Set("Referrer-Policy", "no-referrer") // the token is in the address
		next.ServeHTTP(w, r)
		return nil
	})
}

// visitor is the signed-in person opening a link, nil for someone who has not signed in. A person whom the
// directory does not let use Drive opens it as someone who has not signed in.
func (s *Server) visitor(r *http.Request) *uuid.UUID {
	var id string
	if s.Visitor != nil {
		id = s.Visitor(r)
	} else if ses, err := s.Sessions.Get(r); err == nil {
		id = ses.UserID
	}
	if id == "" || !s.Directory.Copy.MayOpen(App, id, s.Now()).Allowed {
		return nil
	}
	u, err := uuid.Parse(id)
	if err != nil {
		return nil
	}
	return &u
}

func (s *Server) linkInfo(w http.ResponseWriter, r *http.Request) error {
	l, err := s.Files.LinkInfo(r.Context(), chi.URLParam(r, "token"), s.visitor(r))
	if err != nil {
		return err
	}
	org := s.Directory.Copy.Organization()
	httpx.JSON(w, http.StatusOK, map[string]any{"file": l, "organization": map[string]string{"nameEn": org.NameEn, "nameAr": org.NameAr}})
	return nil
}

func (s *Server) unlock(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Password string `json:"password"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	pass, err := s.Files.Unlock(r.Context(), chi.URLParam(r, "token"), s.visitor(r), in.Password)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"pass": pass})
	return nil
}

func (s *Server) linkContent(w http.ResponseWriter, r *http.Request) error {
	byteRange := r.Header.Get("Range")
	if !oneRange.MatchString(byteRange) || r.Header.Get("If-Range") != "" {
		byteRange = "" // a resumed download of a version that may have changed starts again
	}
	c, err := s.Files.OpenLinked(r.Context(), chi.URLParam(r, "token"), s.visitor(r), r.URL.Query().Get("pass"), byteRange)
	return s.send(w, c, byteRange, err)
}

// send writes a file's contents, always as a download.
func (s *Server) send(w http.ResponseWriter, c files.Content, byteRange string, err error) error {
	var unsatisfiable files.ErrRange
	if errors.As(err, &unsatisfiable) {
		w.Header().Set("Content-Range", "bytes */"+strconv.FormatInt(unsatisfiable.Size, 10))
		return httpx.E(http.StatusRequestedRangeNotSatisfiable, "range", "The range asked for is outside the file.")
	}
	if err != nil {
		return err
	}
	defer c.Body.Close()
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", disposition(c.Item.Name))
	h.Set("Content-Length", strconv.FormatInt(c.Length, 10))
	h.Set("ETag", etag(c.Version.ID))
	h.Set("Accept-Ranges", "bytes")
	h.Set("Cache-Control", "private, no-store")
	status := http.StatusOK
	if byteRange != "" && c.Range != "" {
		h.Set("Content-Range", c.Range)
		status = http.StatusPartialContent
	}
	w.WriteHeader(status)
	_, _ = io.Copy(w, c.Body)
	return nil
}

func (s *Server) access(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	a, err := s.Files.Access(r.Context(), actor, id)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, a)
	return nil
}

func (s *Server) share(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		To    []files.Principal `json:"to"`
		Role  string            `json:"role"`
		Until *time.Time        `json:"until"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	role, err := files.ParseRole(in.Role, files.Manager)
	if err != nil {
		return err
	}
	if err := s.Files.Share(r.Context(), actor, id, in.To, role, in.Until); err != nil {
		return err
	}
	return s.access(w, r, actor)
}

func principalParam(r *http.Request) (files.Principal, error) {
	kind := chi.URLParam(r, "kind")
	id, err := idParam(r, "principal")
	if err != nil || (kind != "person" && kind != "group") {
		return files.Principal{}, httpx.ErrNotFound
	}
	return files.Principal{Kind: kind, ID: id}, nil
}

func (s *Server) unshare(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	p, err := principalParam(r)
	if err != nil {
		return err
	}
	if err := s.Files.Unshare(r.Context(), actor, id, p); err != nil {
		return err
	}
	return s.access(w, r, actor)
}

func (s *Server) setLink(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	var in files.LinkParams
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Files.SetLink(r.Context(), actor, id, in)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, v)
	return nil
}

func (s *Server) removeLink(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	if err := s.Files.RemoveLink(r.Context(), actor, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) requestAccess(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Message string `json:"message"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := s.Files.RequestAccess(r.Context(), actor, id, in.Message); err != nil {
		return err
	}
	w.WriteHeader(http.StatusAccepted)
	return nil
}

func (s *Server) requests(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	list, err := s.Files.Requests(r.Context(), actor)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": list})
	return nil
}

func (s *Server) decide(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Approve bool       `json:"approve"`
		Role    string     `json:"role"`
		Until   *time.Time `json:"until"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	role := files.None
	if in.Approve {
		if role, err = files.ParseRole(in.Role, files.Manager); err != nil {
			return err
		}
	}
	if err := s.Files.Decide(r.Context(), actor, id, in.Approve, role, in.Until); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) giveAway(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		To uuid.UUID `json:"to"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Files.GiveAway(r.Context(), actor, id, in.To)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, v)
	return nil
}

func (s *Server) shared(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	list, err := s.Files.SharedWithMe(r.Context(), actor)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": list})
	return nil
}

// directory finds people and groups to share with: people who may use Drive, and groups. The person
// asking is left out.
func (s *Server) directory(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if len([]rune(q)) > 100 {
		return httpx.Invalid(map[string]string{"q": "too_long"})
	}
	type found struct {
		Kind    string `json:"kind"`
		ID      string `json:"id"`
		Name    string `json:"name"`
		Email   string `json:"email,omitempty"`
		Detail  string `json:"detail,omitempty"`
		Members *int   `json:"members,omitempty"`
	}
	out := []found{}
	now := s.Now()
	if q != "" {
		for _, p := range s.Directory.Copy.People() {
			// MayOpen below decides who is listed: active and invited people who may use Drive.
			if p.ID == actor.String() || !(strings.Contains(strings.ToLower(p.Name()), q) || strings.Contains(strings.ToLower(p.Email), q)) {
				continue
			}
			if !s.Directory.Copy.MayOpen(App, p.ID, now).Allowed {
				continue
			}
			name := p.Name()
			if name == "" {
				name = p.Email // an invited person has no name until they finish signing up
			}
			out = append(out, found{Kind: "person", ID: p.ID, Name: name, Email: p.Email, Detail: p.JobTitle})
		}
		for _, g := range s.Directory.Copy.Groups() {
			if strings.Contains(strings.ToLower(g.Name), q) {
				n := s.Directory.Copy.GroupSize(g.ID)
				out = append(out, found{Kind: "group", ID: g.ID, Name: g.Name, Members: &n})
			}
		}
	}
	slices.SortFunc(out, func(a, b found) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	if len(out) > 20 {
		out = out[:20]
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": out})
	return nil
}

func (s *Server) drives(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	list, err := s.Files.Drives(r.Context(), actor)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": list})
	return nil
}

func (s *Server) createDrive(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	var in files.DriveParams
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	d, err := s.Files.CreateDrive(r.Context(), actor, in)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusCreated, d)
	return nil
}

func (s *Server) getDrive(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	d, err := s.Files.GetDrive(r.Context(), actor, id)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, d)
	return nil
}

func (s *Server) updateDrive(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	var in files.DriveParams
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	d, err := s.Files.UpdateDrive(r.Context(), actor, id, in)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, d)
	return nil
}

func (s *Server) deleteDrive(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	if err := s.Files.DeleteDrive(r.Context(), actor, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) driveActivity(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	var before *int64
	if b, err := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64); err == nil {
		before = &b
	}
	list, err := s.Files.DriveActivity(r.Context(), actor, id, before)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": list})
	return nil
}

func (s *Server) members(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	list, err := s.Files.Members(r.Context(), actor, id)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": list})
	return nil
}

// setMembers adds people and groups with a role, changes it, or removes them with the role "none".
func (s *Server) setMembers(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Who  []files.Principal `json:"who"`
		Role string            `json:"role"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	role := files.None
	if in.Role != "none" {
		if role, err = files.ParseRole(in.Role, files.Manager); err != nil {
			return err
		}
	}
	if err := s.Files.SetMembers(r.Context(), actor, id, in.Who, role); err != nil {
		return err
	}
	return s.members(w, r, actor)
}
