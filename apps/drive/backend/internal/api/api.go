// Package api is Drive's HTTP server: sign-in and the files API. Every request is checked against Drive's copy of
// Admin's directory (may this person use Drive now?) and then against the person's role on each item, on the
// server; nothing is decided by the page.
package api

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"riwaq/common/directory"
	"riwaq/common/httpx"
	"riwaq/common/obs"
	"riwaq/common/session"
	"riwaq/drive/internal/files"
	"riwaq/drive/internal/storage"
)

// App is Drive's ID in the directory.
const App = "drive"

type Server struct {
	Sessions  *session.Manager
	Directory *directory.Reader
	Files     *files.Service
	PublicURL string
	Ready     func(context.Context) error
	// Static serves the pages. Without it (development, where Vite serves them) unknown addresses are 404.
	Static http.Handler
	Now    func() time.Time
	// Auth puts the signed-in person in the request. Unset, it is Sessions.Require; tests name a person instead.
	Auth func(http.Handler) http.Handler
	// Visitor names the signed-in person on the pages a link opens, where signing in is not required. Unset, it
	// reads the session; tests name a person instead.
	Visitor func(*http.Request) string
}

func (s *Server) Handler() http.Handler {
	if s.Now == nil {
		s.Now = time.Now
	}
	if s.Auth == nil {
		s.Auth = s.Sessions.Require
	}
	r := chi.NewRouter()
	r.Use(httpx.Base, obs.Metrics)
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		if p := r.URL.Path; s.Static == nil || strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/auth/") {
			httpx.Fail(w, r, httpx.ErrNotFound)
			return
		}
		s.Static.ServeHTTP(w, r)
	})
	r.MethodNotAllowed(httpx.Handler(func(http.ResponseWriter, *http.Request) error {
		return httpx.E(http.StatusMethodNotAllowed, "method_not_allowed", "This method is not supported here.")
	}))
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/readyz", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := s.Ready(ctx); err != nil {
			slog.WarnContext(ctx, "not ready", "error", err)
			return httpx.E(http.StatusServiceUnavailable, "not_ready", "A required service is not available.")
		}
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ready"})
		return nil
	}))
	r.Post("/auth/backchannel", httpx.Handler(s.Sessions.Backchannel))
	r.Group(func(r chi.Router) {
		r.Use(httpx.SameOrigin(s.PublicURL))
		r.Get("/auth/login", httpx.Handler(s.Sessions.Login))
		r.Get("/auth/callback", httpx.Handler(s.Sessions.Callback))
		r.Post("/auth/logout", httpx.Handler(s.Sessions.Logout))
		r.Route("/api/v1/links", s.linkRoutes)
		r.Route("/api/v1", func(r chi.Router) {
			r.Use(s.Auth, s.mayUseDrive)
			s.sharingRoutes(r)
			r.Get("/me", httpx.Handler(s.me))
			r.Get("/items", s.do(s.list))
			r.Post("/folders", s.do(s.createFolder))
			r.Get("/items/{id}", s.do(s.get))
			r.Patch("/items/{id}", s.do(s.rename))
			r.Put("/items/{id}/favorite", s.do(s.favorite(true)))
			r.Delete("/items/{id}/favorite", s.do(s.favorite(false)))
			r.Get("/items/{id}/activity", s.do(s.activity))
			r.Get("/items/{id}/versions", s.do(s.versions))
			r.Post("/items/{id}/versions/{version}/restore", s.do(s.changeVersion(s.Files.RestoreVersion)))
			r.Delete("/items/{id}/versions/{version}", s.do(s.changeVersion(s.Files.RemoveVersion)))
			r.Get("/items/{id}/content", s.do(s.content))
			r.Get("/items/{id}/preview", s.do(s.preview))
			r.Get("/items/{id}/show", s.do(s.show))
			r.Post("/items/move", s.do(s.move))
			r.Post("/items/copy", s.do(s.copy))
			r.Post("/items/trash", s.do(s.each(s.Files.Trash)))
			r.Post("/items/restore", s.do(s.restore))
			r.Post("/items/delete", s.do(s.each(s.Files.Delete)))
			r.Get("/archive", s.do(s.archive))
			r.Get("/trash", s.do(s.trash))
			r.Post("/trash/empty", s.do(s.emptyTrash))
			r.Get("/favorites", s.do(s.favorites))
			r.Get("/recent", s.do(s.recent))
			r.Get("/activity", s.do(s.lately))
			r.Get("/search", s.do(s.search))
			r.Get("/storage", s.do(s.storage))
			r.Get("/uploads", s.do(s.uploads))
			r.Post("/uploads", s.do(s.begin))
			r.Get("/uploads/{id}", s.do(s.upload))
			r.Put("/uploads/{id}/parts/{n}", s.do(s.part))
			r.Post("/uploads/{id}/complete", s.do(s.complete))
			r.Delete("/uploads/{id}", s.do(s.cancel))
		})
	})
	return r
}

var errCopy = httpx.E(http.StatusServiceUnavailable, "directory_unavailable", "Drive has not received the directory from Admin yet.")

// mayUseDrive refuses a person whom the directory does not let use Drive now, whatever their session says: access
// taken away in Admin, a suspension or Drive switched off apply from the next request, downloads included.
func (s *Server) mayUseDrive(next http.Handler) http.Handler {
	return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if !s.Directory.Ready() {
			return errCopy
		}
		if d := s.Directory.Copy.MayOpen(App, session.From(r.Context()).UserID, s.Now()); !d.Allowed {
			return httpx.E(http.StatusForbidden, d.Reason, "You can't use Riwaq Drive now.")
		}
		next.ServeHTTP(w, r)
		return nil
	})
}

// do gives a handler the person's ID.
func (s *Server) do(f func(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error) http.HandlerFunc {
	return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := uuid.Parse(session.From(r.Context()).UserID)
		if err != nil {
			return httpx.ErrForbidden
		}
		return f(w, r, actor)
	})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) error {
	ses := session.From(r.Context())
	p, _ := s.Directory.Copy.Person(ses.UserID) // mayUseDrive found them
	o := s.Directory.Copy.Organization()
	// Where Portal is: its own address in the subdomain layout, its path on the shared domain otherwise.
	portal := "/"
	if a, ok := s.Directory.Copy.App("portal"); ok {
		if portal = a.URL; a.Address != "" {
			portal = strings.TrimRight(a.Address, "/") + "/"
		}
	}
	rules := s.Files.Rules()
	httpx.JSON(w, http.StatusOK, map[string]any{"id": p.ID, "portal": portal, "firstName": p.FirstName, "name": p.Name(), "email": p.Email, "lang": p.Lang,
		"photoVersion": p.PhotoVersion, "organization": map[string]string{"nameEn": o.NameEn, "nameAr": o.NameAr},
		"links": map[string]any{"outside": o.DriveOutsideLinks, "days": o.DriveLinkDays, "password": o.DriveLinkPassword,
			"download": o.DriveLinkDownload == nil || *o.DriveLinkDownload},
		"types": typeNames(), "limits": map[string]any{"maxFileBytes": rules.MaxFileBytes, "blocked": rules.Blocked,
			"trashDays": int(rules.TrashFor / (24 * time.Hour)), "partSize": storage.PartSize,
			"versionDays": int(rules.VersionsFor / (24 * time.Hour)), "versionsKept": rules.VersionsKept}})
	return nil
}

func typeNames() []string {
	// Folders first, then the kinds of file in a fixed order, so that the filter reads the same every time.
	kinds := slices.Sorted(maps.Keys(files.Types))
	return append([]string{"folder"}, kinds...)
}

func idParam(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, name))
	if err != nil {
		return id, httpx.ErrNotFound
	}
	return id, nil
}

// optionalID reads an ID that may be absent: absent means the top of the person's My Drive.
func optionalID(v string) (*uuid.UUID, error) {
	if v == "" {
		return nil, nil
	}
	id, err := uuid.Parse(v)
	if err != nil {
		return nil, httpx.ErrNotFound
	}
	return &id, nil
}

func (s *Server) list(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	q := r.URL.Query()
	folder, err := optionalID(q.Get("folder"))
	if err != nil {
		return err
	}
	space, err := optionalID(q.Get("space"))
	if err != nil {
		return err
	}
	size, _ := strconv.Atoi(q.Get("size"))
	page, err := s.Files.List(r.Context(), actor, files.ListParams{Folder: folder, Space: space, Sort: q.Get("sort"), Descending: q.Get("order") == "desc",
		Cursor: q.Get("cursor"), Size: size})
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, page)
	return nil
}

func (s *Server) createFolder(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	var in struct {
		ParentID *uuid.UUID `json:"parentId"`
		SpaceID  *uuid.UUID `json:"spaceId"` // with no parent: the top of this Shared Drive
		Name     string     `json:"name"`
		Conflict string     `json:"conflict"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Files.CreateFolder(r.Context(), actor, in.ParentID, in.SpaceID, in.Name, in.Conflict)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusCreated, v)
	return nil
}

func (s *Server) get(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	d, err := s.Files.Get(r.Context(), actor, id)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, d)
	return nil
}

func (s *Server) rename(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Files.Rename(r.Context(), actor, id, in.Name)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, v)
	return nil
}

func (s *Server) favorite(on bool) func(http.ResponseWriter, *http.Request, uuid.UUID) error {
	return func(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
		id, err := idParam(r, "id")
		if err != nil {
			return err
		}
		if err := s.Files.Favorite(r.Context(), actor, id, on); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}

func (s *Server) activity(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	var before *int64
	if b, err := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64); err == nil {
		before = &b
	}
	ev, err := s.Files.Activity(r.Context(), actor, id, before)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": ev})
	return nil
}

func (s *Server) versions(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	vs, err := s.Files.Versions(r.Context(), actor, id)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": vs})
	return nil
}

// changeVersion restores or removes a version, and answers with the versions as they are now.
func (s *Server) changeVersion(change func(ctx context.Context, actor, id, version uuid.UUID) ([]files.VersionView, error)) func(http.ResponseWriter, *http.Request, uuid.UUID) error {
	return func(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
		id, err := idParam(r, "id")
		if err != nil {
			return err
		}
		version, err := idParam(r, "version")
		if err != nil {
			return err
		}
		vs, err := change(r.Context(), actor, id, version)
		if err != nil {
			return err
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"items": vs})
		return nil
	}
}

// ids reads {"ids": [...]} and the other fields of an operation on several items.
type many struct {
	IDs      []uuid.UUID `json:"ids"`
	To       *uuid.UUID  `json:"to"`
	Space    *uuid.UUID  `json:"spaceId"` // a copy with no folder: the top of this Shared Drive, or of My Drive
	Conflict string      `json:"conflict"`
}

func (s *Server) results(w http.ResponseWriter, out []files.Result, err error) error {
	if err != nil && out == nil {
		return err
	}
	if err != nil {
		slog.Error("drive: an operation on several items failed for some", "error", err)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"results": out})
	return nil
}

func (s *Server) each(do func(context.Context, uuid.UUID, uuid.UUID) error) func(http.ResponseWriter, *http.Request, uuid.UUID) error {
	return func(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
		var in many
		if err := httpx.Decode(w, r, &in); err != nil {
			return err
		}
		out, err := files.Each(in.IDs, func(id uuid.UUID) error { return do(r.Context(), actor, id) })
		return s.results(w, out, err)
	}
}

func (s *Server) move(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	var in many
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	out, err := files.Each(in.IDs, func(id uuid.UUID) error {
		_, err := s.Files.Move(r.Context(), actor, id, in.To, in.Conflict)
		return err
	})
	return s.results(w, out, err)
}

func (s *Server) copy(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	var in many
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if len(in.IDs) > 100 {
		return httpx.E(http.StatusUnprocessableEntity, "too_many", "That is more items than can be copied at once.")
	}
	out, err := files.Each(in.IDs, func(id uuid.UUID) error {
		_, err := s.Files.Copy(r.Context(), actor, id, in.To, in.Space)
		return err
	})
	return s.results(w, out, err)
}

func (s *Server) restore(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	var in many
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	type restored struct {
		files.Result
		Item *files.Restored `json:"item,omitempty"`
	}
	items := map[uuid.UUID]*files.Restored{}
	out, err := files.Each(in.IDs, func(id uuid.UUID) error {
		v, err := s.Files.Restore(r.Context(), actor, id)
		if err == nil {
			items[id] = &v
		}
		return err
	})
	if err != nil && out == nil {
		return err
	}
	list := make([]restored, len(out))
	for i, o := range out {
		list[i] = restored{Result: o, Item: items[o.ID]}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"results": list})
	return nil
}

func (s *Server) trash(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	size, _ := strconv.Atoi(r.URL.Query().Get("size"))
	space, err := optionalID(r.URL.Query().Get("space"))
	if err != nil {
		return err
	}
	p, err := s.Files.TrashList(r.Context(), actor, space, r.URL.Query().Get("cursor"), size)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, p)
	return nil
}

func (s *Server) emptyTrash(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	space, err := optionalID(r.URL.Query().Get("space"))
	if err != nil {
		return err
	}
	n, err := s.Files.EmptyTrash(r.Context(), actor, space)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"deleted": n})
	return nil
}

func (s *Server) favorites(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	v, err := s.Files.Favorites(r.Context(), actor)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": v})
	return nil
}

func (s *Server) recent(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	v, err := s.Files.Recent(r.Context(), actor)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": v})
	return nil
}

func (s *Server) search(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	q := r.URL.Query()
	p := files.SearchParams{Q: q.Get("q"), Types: q["type"], Sharing: q.Get("sharing"), Trash: q.Get("trash") == "true", Cursor: q.Get("cursor")}
	p.Size, _ = strconv.Atoi(q.Get("size"))
	for name, into := range map[string]**uuid.UUID{"owner": &p.Owner, "place": &p.Place, "drive": &p.Drive} {
		if v := q.Get(name); v != "" {
			id, err := uuid.Parse(v)
			if err != nil {
				return httpx.Invalid(map[string]string{name: "invalid"})
			}
			*into = &id
		}
	}
	for name, into := range map[string]**time.Time{"modifiedAfter": &p.ModifiedAfter, "modifiedBefore": &p.ModifiedBefore,
		"createdAfter": &p.CreatedAfter, "createdBefore": &p.CreatedBefore} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return httpx.Invalid(map[string]string{name: "invalid"})
			}
			*into = &t
		}
	}
	page, err := s.Files.Search(r.Context(), actor, p)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, page)
	return nil
}

func (s *Server) storage(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	st, err := s.Files.StorageOf(r.Context(), actor)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, st)
	return nil
}

func (s *Server) uploads(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	us, err := s.Files.Uploads(r.Context(), actor)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": us})
	return nil
}

func (s *Server) begin(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	var in files.BeginParams
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	u, err := s.Files.Begin(r.Context(), actor, in)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusCreated, u)
	return nil
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	u, err := s.Files.Upload(r.Context(), actor, id)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, u)
	return nil
}

// part receives one part. Its length must be announced, and its SHA-256 sent in X-Riwaq-Checksum (base64), which
// the store checks before it keeps anything.
func (s *Server) part(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(chi.URLParam(r, "n"))
	if err != nil {
		return httpx.ErrNotFound
	}
	if r.ContentLength < 0 {
		return httpx.E(http.StatusLengthRequired, "length_required", "Send the length of the part.")
	}
	if r.ContentLength > storage.PartSize {
		return httpx.E(http.StatusRequestEntityTooLarge, "too_large", "A part is at most "+strconv.Itoa(storage.PartSize)+" bytes.")
	}
	sum, err := base64.StdEncoding.DecodeString(r.Header.Get("X-Riwaq-Checksum"))
	if err != nil {
		return httpx.Invalid(map[string]string{"checksum": "invalid"})
	}
	body := http.MaxBytesReader(w, r.Body, r.ContentLength)
	if err := s.Files.Part(r.Context(), actor, id, n, body, r.ContentLength, sum); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) complete(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Files.Complete(r.Context(), actor, id)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, v)
	return nil
}

func (s *Server) cancel(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	if err := s.Files.Cancel(r.Context(), actor, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// oneRange is the only form of Range passed on to the store: a single range of bytes.
var oneRange = regexp.MustCompile(`^bytes=(\d{1,19}-\d{0,19}|-\d{1,19})$`)

// content sends a file, always as a download: contents are never shown by the browser in Drive's own origin,
// where a page among them could act as the person.
func (s *Server) content(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	version, err := optionalID(r.URL.Query().Get("version"))
	if err != nil {
		return err
	}
	byteRange := r.Header.Get("Range")
	if !oneRange.MatchString(byteRange) {
		byteRange = "" // several ranges, or a form the store does not need to understand: the whole file
	}
	if ir := r.Header.Get("If-Range"); ir != "" && byteRange != "" {
		// The range only applies to the version the browser already has part of.
		current := version
		if current == nil {
			d, err := s.Files.Get(r.Context(), actor, id)
			if err != nil {
				return err
			}
			current = d.VersionID
		}
		if current == nil || ir != etag(*current) {
			byteRange = ""
		}
	}
	c, err := s.Files.Open(r.Context(), actor, id, version, byteRange)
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

func etag(version uuid.UUID) string { return `"` + version.String() + `"` }

// disposition names the download, in UTF-8 and with a plain fallback for old clients.
func disposition(name string) string {
	plain := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' || r == '/' {
			return '_'
		}
		return r
	}, name)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, plain, strings.ReplaceAll(url.PathEscape(name), "'", "%27"))
}

func (s *Server) preview(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	version, err := optionalID(r.URL.Query().Get("version"))
	if err != nil {
		return err
	}
	p, err := s.Files.Preview(r.Context(), actor, id, version)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, p)
	return nil
}

// show sends what a preview shows, for the page to put in an image, a player or its PDF viewer. Only the types the
// page shows are sent, each as one fixed type and still as an attachment, under a policy that runs nothing: opened
// on its own, the address downloads the file and never shows it in Drive's origin.
func (s *Server) show(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	version, err := optionalID(r.URL.Query().Get("version"))
	if err != nil {
		return err
	}
	byteRange := r.Header.Get("Range")
	if !oneRange.MatchString(byteRange) {
		byteRange = ""
	}
	c, err := s.Files.Show(r.Context(), actor, id, version, byteRange)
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
	h.Set("Content-Type", c.Mime)
	h.Set("Content-Disposition", disposition(c.Item.Name))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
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

func (s *Server) archive(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	var ids []uuid.UUID
	for v := range strings.SplitSeq(r.URL.Query().Get("ids"), ",") {
		id, err := uuid.Parse(v)
		if err != nil {
			return httpx.ErrNotFound
		}
		ids = append(ids, id)
	}
	write, err := s.Files.Archive(r.Context(), actor, ids)
	if err != nil {
		return err
	}
	name := "Riwaq Drive.zip"
	if len(ids) == 1 {
		if d, err := s.Files.Get(r.Context(), actor, ids[0]); err == nil {
			name = d.Name + ".zip"
		}
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", disposition(name))
	w.WriteHeader(http.StatusOK)
	if err := write(w); err != nil {
		if r.Context().Err() == nil {
			slog.ErrorContext(r.Context(), "drive: an archive stopped", "error", err)
		}
		panic(http.ErrAbortHandler) // the browser sees a failed download, not a short archive
	}
	return nil
}

func (s *Server) lately(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	var before *int64
	if b, err := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64); err == nil {
		before = &b
	}
	ev, err := s.Files.Lately(r.Context(), actor, before)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": ev})
	return nil
}
