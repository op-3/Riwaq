package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"riwaq/common/httpx"
	"riwaq/meet/internal/db"
	"riwaq/meet/internal/media"
	"riwaq/meet/internal/meetings"
)

// The rest of what Admin's Meet pages show and do: running meetings, supervised viewing, recordings, reports, and how
// media servers are chosen.
func (in *internal) monitoring(r chi.Router) {
	r.Get("/overview", httpx.Handler(in.overview))
	r.Get("/live/{id}", httpx.Handler(in.liveOne))
	r.Post("/live/{id}/watch", httpx.Handler(in.watch))
	r.Delete("/live/{id}/watch/{user}", httpx.Handler(in.stopWatching))
	r.Get("/reports", httpx.Handler(in.reports))
	r.Get("/reports/export", httpx.Handler(in.export))
	r.Get("/recordings", httpx.Handler(in.recordings))
	r.Post("/recordings/retry", httpx.Handler(in.retryRecordings))
	r.Post("/recordings/{id}/retry", httpx.Handler(in.retryRecordings))
	r.Post("/recordings/{id}/delete", httpx.Handler(in.deleteRecording))
	r.Get("/servers/{id}/activity", httpx.Handler(in.activity))
	r.Get("/balancing", httpx.Handler(in.balancing))
	r.Put("/balancing", httpx.Handler(in.setBalancing))
	r.Post("/groups", httpx.Handler(in.saveGroup))
	r.Put("/groups/{id}", httpx.Handler(in.saveGroup))
	r.Delete("/groups/{id}", httpx.Handler(in.deleteGroup))
}

func (in *internal) overview(w http.ResponseWriter, r *http.Request) error {
	o, err := in.svc.Overview(r.Context())
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, o)
	return nil
}

func (in *internal) liveOne(w http.ResponseWriter, r *http.Request) error {
	id, err := in.serverID(r)
	if err != nil {
		return err
	}
	v, err := in.svc.Rooms.Details(r.Context(), id)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, v)
	return nil
}

func (in *internal) watch(w http.ResponseWriter, r *http.Request) error {
	id, err := in.serverID(r)
	if err != nil {
		return err
	}
	var b struct {
		User     uuid.UUID `json:"user"`
		Name     string    `json:"name"`
		Approver string    `json:"approver"`
		Seconds  int       `json:"seconds"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	b.Name, b.Approver = strings.TrimSpace(b.Name), strings.TrimSpace(b.Approver)
	// The meeting is told both names: without either there is no watching.
	if b.User == uuid.Nil || b.Name == "" || b.Approver == "" {
		return httpx.Invalid(map[string]string{"name": "required"})
	}
	t, err := in.svc.Rooms.Supervise(id, b.User.String(), b.Name, b.Approver, time.Duration(b.Seconds)*time.Second)
	if err != nil {
		return err
	}
	// In the fragment: it reaches no server log and no other site.
	httpx.JSON(w, http.StatusOK, map[string]string{"url": in.svc.PublicURL + "/watch#" + t})
	return nil
}

func (in *internal) stopWatching(w http.ResponseWriter, r *http.Request) error {
	id, err := in.serverID(r)
	if err != nil {
		return err
	}
	if !in.svc.Rooms.StopWatching(id, chi.URLParam(r, "user"), "stopped") {
		return httpx.ErrNotFound
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (in *internal) reports(w http.ResponseWriter, r *http.Request) error {
	from, err1 := time.Parse(time.RFC3339, r.URL.Query().Get("from"))
	until, err2 := time.Parse(time.RFC3339, r.URL.Query().Get("until"))
	if err1 != nil || err2 != nil {
		return httpx.Invalid(map[string]string{"from": "invalid"})
	}
	v, err := in.svc.Report(r.Context(), from, until, r.URL.Query().Get("department"))
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, v)
	return nil
}

func (in *internal) export(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	from, err1 := time.Parse(time.RFC3339, q.Get("from"))
	until, err2 := time.Parse(time.RFC3339, q.Get("until"))
	if err1 != nil || err2 != nil {
		return httpx.Invalid(map[string]string{"from": "invalid"})
	}
	meetings, visits, err := in.svc.Export(r.Context(), from, until, q.Get("department"), q.Get("attendance") == "yes")
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"meetings": meetings, "visits": visits})
	return nil
}

func (in *internal) recordings(w http.ResponseWriter, r *http.Request) error {
	items, totals, err := in.svc.AdminRecordings(r.Context())
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items, "totals": totals})
	return nil
}

func (in *internal) retryRecordings(w http.ResponseWriter, r *http.Request) error {
	var one *uuid.UUID
	if chi.URLParam(r, "id") != "" {
		id, err := in.serverID(r)
		if err != nil {
			return err
		}
		one = &id
	}
	n, err := in.svc.AdminRetryRecordings(r.Context(), one)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"retried": n})
	return nil
}

func (in *internal) deleteRecording(w http.ResponseWriter, r *http.Request) error {
	id, err := in.serverID(r)
	if err != nil {
		return err
	}
	var b struct {
		Reason string `json:"reason"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if b.Reason = strings.TrimSpace(b.Reason); b.Reason == "" || len([]rune(b.Reason)) > 500 {
		return httpx.Invalid(map[string]string{"reason": "required"})
	}
	if err := in.svc.AdminDeleteRecording(r.Context(), actor(r), id, b.Reason); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (in *internal) activity(w http.ResponseWriter, r *http.Request) error {
	id := chi.URLParam(r, "id")
	switch id {
	case "builtin":
	case "all": // what happened to any of them
		id = ""
	default:
		if _, err := in.serverID(r); err != nil {
			return err
		}
	}
	q := db.New(in.svc.Pool)
	people, err := q.ServerPeople(r.Context(), db.ServerPeopleParams{ServerID: id, Since: time.Now().Add(-24 * time.Hour)})
	if err != nil {
		return err
	}
	events, err := q.ServerEvents(r.Context(), db.ServerEventsParams{ServerID: id, Since: time.Now().AddDate(0, 0, -30)})
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"people": people, "events": events})
	return nil
}

type groupView struct {
	ID       uuid.UUID  `json:"id"`
	Name     string     `json:"name"`
	Networks []string   `json:"networks"`
	Fallback *uuid.UUID `json:"fallback"`
	Others   bool       `json:"others"`
}

func (in *internal) balancing(w http.ResponseWriter, r *http.Request) error {
	q := db.New(in.svc.Pool)
	how, _, err := meetings.Balancing(r.Context(), q)
	if err != nil {
		return err
	}
	rows, err := q.ListGroups(r.Context())
	if err != nil {
		return err
	}
	out := make([]groupView, len(rows))
	for i, g := range rows {
		out[i] = groupView{ID: g.ID, Name: g.Name, Networks: []string{}, Fallback: g.Fallback, Others: g.Others}
		for _, n := range g.Networks {
			out[i].Networks = append(out[i].Networks, n.String())
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"how": how, "groups": out})
	return nil
}

func (in *internal) setBalancing(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		How string `json:"how"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if !slices.Contains([]string{media.Closest, media.Least, media.Fixed}, b.How) {
		return httpx.Invalid(map[string]string{"how": "invalid"})
	}
	if err := in.svc.SaveSetting(r.Context(), actor(r), "servers", b); err != nil {
		return err
	}
	return in.reloaded(w, r)
}

func (in *internal) reloaded(w http.ResponseWriter, r *http.Request) error {
	if err := in.reload(r.Context()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (in *internal) saveGroup(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Name     string     `json:"name"`
		Networks []string   `json:"networks"`
		Fallback *uuid.UUID `json:"fallback"`
		Others   bool       `json:"others"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	bad := map[string]string{}
	if b.Name = strings.TrimSpace(b.Name); b.Name == "" || len([]rune(b.Name)) > 60 {
		bad["name"] = "required"
	}
	nets := []netip.Prefix{}
	for _, n := range b.Networks {
		p, err := netip.ParsePrefix(strings.TrimSpace(n))
		if err != nil {
			bad["networks"] = "invalid"
			break
		}
		if p = p.Masked(); !slices.Contains(nets, p) {
			nets = append(nets, p)
		}
	}
	if len(nets) > 200 {
		bad["networks"] = "too_many"
	}
	var id uuid.UUID
	if chi.URLParam(r, "id") != "" {
		var err error
		if id, err = in.serverID(r); err != nil {
			return err
		}
		if b.Fallback != nil && *b.Fallback == id {
			bad["fallback"] = "invalid"
		}
	}
	if len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	err := pgx.BeginFunc(r.Context(), in.svc.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if b.Others { // one group at most is for everyone else
			if err := q.ClearOthers(r.Context()); err != nil {
				return err
			}
		}
		if id == uuid.Nil {
			_, err := q.CreateGroup(r.Context(), db.CreateGroupParams{Name: b.Name, Networks: nets, Fallback: b.Fallback, Others: b.Others})
			return err
		}
		rows, err := q.ListGroups(r.Context())
		if err != nil {
			return err
		}
		i := slices.IndexFunc(rows, func(g db.ServerGroup) bool { return g.ID == id })
		if i < 0 {
			return httpx.ErrNotFound
		}
		if _, err := q.UpdateGroup(r.Context(), db.UpdateGroupParams{ID: id, Name: b.Name, Networks: nets, Fallback: b.Fallback, Others: b.Others}); err != nil {
			return err
		}
		return q.RenameServersGroup(r.Context(), db.RenameServersGroupParams{OldName: rows[i].Name, NewName: b.Name})
	})
	if err != nil {
		return taken(err)
	}
	return in.reloaded(w, r)
}

// taken turns the database's refusal of a name in use, or of a group that is gone, into an answer.
func taken(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "23505":
			return httpx.Invalid(map[string]string{"name": "taken"})
		case "23503":
			return httpx.Invalid(map[string]string{"fallback": "invalid"})
		}
	}
	return err
}

func (in *internal) deleteGroup(w http.ResponseWriter, r *http.Request) error {
	id, err := in.serverID(r)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(r.Context(), in.svc.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		name, err := q.DeleteGroup(r.Context(), id)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		return q.RenameServersGroup(r.Context(), db.RenameServersGroupParams{OldName: name, NewName: ""})
	})
	if err != nil {
		return err
	}
	return in.reloaded(w, r)
}

// serverHappened notes an administrator's change of a server's state in its history.
func (in *internal) serverHappened(r *http.Request, id, name, state string) error {
	data, _ := json.Marshal(map[string]string{"state": state})
	return db.New(in.svc.Pool).AddServerEvent(r.Context(), db.AddServerEventParams{ServerID: id, ServerName: name, Kind: "state", Data: data})
}
