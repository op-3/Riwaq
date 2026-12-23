package api

import (
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"riwaq/common/httpx"
	"riwaq/drive/internal/files"
	"riwaq/drive/internal/storage"
)

// meetRoutes: Riwaq Meet keeps meeting recordings in the organizer's Drive. Meet proves itself with a secret of its
// own (not Admin's) and names the person it acts for; every operation is then that person's, decided like one of
// their pages: the directory must let them use Drive now, and their access, quotas and the organization's limits
// apply. Meet can't read any file: there is no route here that opens one.
func meetRoutes(r chi.Router, svc *files.Service, secret string, ready func() bool) {
	r.Route("/internal/v1/meet", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
				given, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
				if !found || secret == "" || subtle.ConstantTimeCompare([]byte(given), []byte(secret)) != 1 {
					return httpx.E(http.StatusUnauthorized, "unauthorized", "Not allowed.")
				}
				w.Header().Set("Cache-Control", "no-store")
				next.ServeHTTP(w, r)
				return nil
			})
		})
		as := func(f func(w http.ResponseWriter, r *http.Request, owner uuid.UUID) error) http.HandlerFunc {
			return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
				owner, err := uuid.Parse(r.URL.Query().Get("owner"))
				if err != nil {
					return httpx.Invalid(map[string]string{"owner": "invalid"})
				}
				if !ready() {
					return errCopy
				}
				if d := svc.Directory.MayOpen(App, owner.String(), time.Now()); !d.Allowed {
					return httpx.E(http.StatusForbidden, d.Reason, "This person can't use Riwaq Drive now.")
				}
				return f(w, r, owner)
			})
		}
		// A new file in a folder of the person's own space, made when needed: an upload in parts, as from a page.
		r.Post("/uploads", as(func(w http.ResponseWriter, r *http.Request, owner uuid.UUID) error {
			var in struct {
				Folder string `json:"folder"`
				Name   string `json:"name"`
				Size   int64  `json:"size"`
			}
			if err := httpx.Decode(w, r, &in); err != nil {
				return err
			}
			folder, err := svc.ProductFolder(r.Context(), owner, in.Folder)
			if err != nil {
				return err
			}
			u, err := svc.Begin(r.Context(), owner, files.BeginParams{Folder: &folder, Name: in.Name, Size: in.Size, Conflict: "rename"})
			if err != nil {
				return err
			}
			httpx.JSON(w, http.StatusCreated, u)
			return nil
		}))
		r.Get("/uploads/{id}", as(func(w http.ResponseWriter, r *http.Request, owner uuid.UUID) error {
			id, err := idParam(r, "id")
			if err != nil {
				return err
			}
			u, err := svc.Upload(r.Context(), owner, id)
			if err != nil {
				return err
			}
			httpx.JSON(w, http.StatusOK, u)
			return nil
		}))
		r.Put("/uploads/{id}/parts/{n}", as(func(w http.ResponseWriter, r *http.Request, owner uuid.UUID) error {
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
			if err := svc.Part(r.Context(), owner, id, n, http.MaxBytesReader(w, r.Body, r.ContentLength), r.ContentLength, sum); err != nil {
				return err
			}
			w.WriteHeader(http.StatusNoContent)
			return nil
		}))
		r.Post("/uploads/{id}/complete", as(func(w http.ResponseWriter, r *http.Request, owner uuid.UUID) error {
			id, err := idParam(r, "id")
			if err != nil {
				return err
			}
			v, err := svc.Complete(r.Context(), owner, id)
			if err != nil {
				return err
			}
			httpx.JSON(w, http.StatusOK, v)
			return nil
		}))
		r.Delete("/uploads/{id}", as(func(w http.ResponseWriter, r *http.Request, owner uuid.UUID) error {
			id, err := idParam(r, "id")
			if err != nil {
				return err
			}
			if err := svc.Cancel(r.Context(), owner, id); err != nil {
				return err
			}
			w.WriteHeader(http.StatusNoContent)
			return nil
		}))
		// Who else may open it: people as viewers, or everyone in the organization with its link.
		r.Post("/items/{id}/access", as(func(w http.ResponseWriter, r *http.Request, owner uuid.UUID) error {
			id, err := idParam(r, "id")
			if err != nil {
				return err
			}
			var in struct {
				Viewers      []uuid.UUID `json:"viewers"`
				Organization bool        `json:"organization"`
				Outside      bool        `json:"outside"` // it may later be shared by link outside the organization
			}
			if err := httpx.Decode(w, r, &in); err != nil {
				return err
			}
			if !in.Outside {
				if err := svc.KeepInside(r.Context(), owner, id); err != nil {
					return err
				}
			}
			if err := svc.ProductShare(r.Context(), owner, id, in.Viewers); err != nil {
				return err
			}
			out := map[string]any{}
			if in.Organization {
				l, err := svc.SetLink(r.Context(), owner, id, files.LinkParams{Audience: "organization", Download: true})
				if err != nil {
					return err
				}
				out["link"] = l
			}
			httpx.JSON(w, http.StatusOK, out)
			return nil
		}))
		// The person's space, for the organizer's "start recording" dialog: what is used and what is left.
		r.Get("/storage", as(func(w http.ResponseWriter, r *http.Request, owner uuid.UUID) error {
			st, err := svc.StorageOf(r.Context(), owner)
			if err != nil {
				return err
			}
			httpx.JSON(w, http.StatusOK, map[string]any{"quota": st.Quota, "used": st.Used + st.Reserved, "organizationFull": st.OrgIsFull})
			return nil
		}))
		// Whether it is still there, for Meet's list: in Drive, in its trash, or gone.
		r.Get("/items/{id}", as(func(w http.ResponseWriter, r *http.Request, owner uuid.UUID) error {
			id, err := idParam(r, "id")
			if err != nil {
				return err
			}
			d, err := svc.Get(r.Context(), owner, id)
			if err != nil {
				return err
			}
			httpx.JSON(w, http.StatusOK, map[string]any{"id": id, "size": d.Size, "trashed": d.TrashedAt != nil, "locked": d.Locked})
			return nil
		}))
		// Deleted in Meet, or past the organization's time for recordings: to the person's trash, as from a page.
		r.Delete("/items/{id}", as(func(w http.ResponseWriter, r *http.Request, owner uuid.UUID) error {
			id, err := idParam(r, "id")
			if err != nil {
				return err
			}
			if err := svc.Trash(r.Context(), owner, id); err != nil {
				return err
			}
			w.WriteHeader(http.StatusNoContent)
			return nil
		}))
	})
}
