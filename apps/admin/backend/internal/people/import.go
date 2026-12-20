package people

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

// ImportRow is one line of a file, as the administrator matched its columns. Row is its line number in the file.
type ImportRow struct {
	Row        int    `json:"row"`
	Email      string `json:"email"`
	FirstName  string `json:"firstName"`
	LastName   string `json:"lastName"`
	JobTitle   string `json:"jobTitle"`
	Department string `json:"department"` // by name, in either language
}

type ImportIn struct {
	Rows   []ImportRow `json:"rows"`
	Commit bool        `json:"commit"` // false only checks
	Invite bool        `json:"invite"` // email each new person a link to set their password
}

type ImportChecked struct {
	Row      int               `json:"row"`
	Problems map[string]string `json:"problems"` // field to reason; empty when the row is ready
}

type ImportOut struct {
	Rows     []ImportChecked `json:"rows"`
	Ready    int             `json:"ready"`
	Imported int             `json:"imported"`
}

const (
	importMost = 1000
	importDays = 7 // how long an invitation from an import is valid, as for a single invitation
)

// Import checks every row and, when asked to commit, adds the people whose rows are ready. Rows that need fixing
// are reported and left out; they never stop the others. A check and a commit apply exactly the same rules.
func (s *Service) Import(ctx context.Context, a *authz.Actor, in ImportIn) (ImportOut, error) {
	out := ImportOut{Rows: make([]ImportChecked, len(in.Rows))}
	if _, err := a.Can(area, authz.Create); err != nil {
		return out, err
	}
	if len(in.Rows) == 0 || len(in.Rows) > importMost {
		return out, httpx.Invalid(map[string]string{"rows": "count"})
	}
	inputs := make([]Input, len(in.Rows))
	var emails, names []string
	seen := map[string]bool{}
	for i, r := range in.Rows {
		p := map[string]string{}
		out.Rows[i] = ImportChecked{Row: r.Row, Problems: p}
		inputs[i] = Input{Email: r.Email, FirstName: r.FirstName, LastName: r.LastName, JobTitle: r.JobTitle}
		var bad *httpx.Error
		if err := inputs[i].clean(true); errors.As(err, &bad) {
			for field, code := range bad.Fields {
				p[field] = code
			}
		}
		if strings.TrimSpace(r.Email) == "" {
			p["email"] = "required"
		} else if _, wrong := p["email"]; !wrong {
			if seen[inputs[i].Email] {
				p["email"] = "duplicate"
			}
			seen[inputs[i].Email] = true
			emails = append(emails, inputs[i].Email)
		}
		if name := strings.Join(strings.Fields(r.Department), " "); name != "" {
			names = append(names, name)
		}
	}
	err := s.tx(ctx, func(q *db.Queries) error {
		if in.Commit {
			if err := q.LockSuperAdmins(ctx); err != nil {
				return err
			}
			if in.Invite {
				if err := needMail(ctx, q); err != nil {
					return err
				}
			}
		}
		taken, err := q.EmailsInUse(ctx, emails)
		if err != nil {
			return err
		}
		inUse := map[string]bool{}
		for _, e := range taken {
			inUse[e] = true
		}
		matches, err := q.MatchDepartments(ctx, names)
		if err != nil {
			return err
		}
		found := map[string][]uuid.UUID{}
		for _, m := range matches {
			found[m.Name] = append(found[m.Name], m.ID)
		}
		allowed := map[uuid.UUID]error{} // whether this administrator may put someone into the department
		out.Ready, out.Imported = 0, 0
		for i, r := range in.Rows {
			p := out.Rows[i].Problems
			if _, wrong := p["email"]; !wrong && inUse[inputs[i].Email] {
				p["email"] = "taken"
			}
			var dept *uuid.UUID
			if name := strings.Join(strings.Fields(r.Department), " "); name != "" {
				switch ids := found[name]; len(ids) {
				case 0:
					p["department"] = "unknown"
				case 1:
					dept = &ids[0]
				default:
					p["department"] = "ambiguous"
				}
			}
			if _, wrong := p["department"]; !wrong {
				key := uuid.Nil
				if dept != nil {
					key = *dept
				}
				verdict, known := allowed[key]
				if !known {
					if verdict = a.CanIn(area, authz.Create, dept); verdict == nil {
						verdict = a.CanMoveBetween(ctx, q, dept)
					}
					allowed[key] = verdict
				}
				if verdict != nil {
					var he *httpx.Error
					if !errors.As(verdict, &he) {
						return verdict
					}
					p["department"] = "outside_your_area"
				}
			}
			if len(p) > 0 {
				continue
			}
			out.Ready++
			if !in.Commit {
				continue
			}
			inputs[i].DepartmentID = dept
			u, err := q.InsertUser(ctx, db.InsertUserParams{Email: inputs[i].Email, FirstName: inputs[i].FirstName, LastName: inputs[i].LastName,
				JobTitle: inputs[i].JobTitle, DepartmentID: dept, Status: "invited"})
			if err != nil {
				return err
			}
			if err := q.AddIdentityJob(ctx, db.AddIdentityJobParams{Kind: "sync_user", UserID: u.ID}); err != nil {
				return err
			}
			if err := audit.Write(ctx, q, a, audit.Event{Action: "user.create", Type: "user", ResourceID: u.ID.String(), Resource: u.Name(), After: inputs[i],
				Context: map[string]any{"import": true}}); err != nil {
				return err
			}
			if in.Invite {
				if err := send(ctx, q, a, u, importDays); err != nil {
					return err
				}
			}
			out.Imported++
		}
		if !in.Commit {
			return nil
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "user.import", Type: "user",
			Context: map[string]any{"imported": out.Imported, "leftOut": len(in.Rows) - out.Imported, "invited": in.Invite}})
	})
	return out, err
}
