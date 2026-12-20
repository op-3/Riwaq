package directory

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

// A permission review looks at every role assignment that existed when it started. Each one is kept or removed.
// On the due date Riwaq finishes the review itself, and what nobody decided is removed, as the review announces.
// The last super administrator is never removed, by nobody and by no review.

// unusedAfter is how long a role must have allowed nothing before the review suggests removing it.
const unusedAfter = 90 * 24 * time.Hour

type ReviewItem struct {
	db.ReviewItemsRow
	// Suggestion is "remove_inactive" (the account is suspended or deleted), "remove_unused" or "keep".
	Suggestion string `json:"suggestion"`
}

type Review struct {
	ID        uuid.UUID    `json:"id"`
	Due       string       `json:"due"` // a day, in the organization's time zone
	StartedAt time.Time    `json:"startedAt"`
	Overdue   bool         `json:"overdue"`
	Decided   int          `json:"decided"`
	Items     []ReviewItem `json:"items"`
}

type ReviewState struct {
	Open *Review           `json:"open"`
	Last *db.LastReviewRow `json:"last"`
	// Before this moment Riwaq did not record when a role was used.
	MeasuredSince time.Time `json:"measuredSince"`
}

var (
	errReviewOpen = httpx.E(http.StatusConflict, "review_open", "A review is already open.")
	errUndecided  = httpx.E(http.StatusConflict, "review_undecided", "Decide every line first, or wait for the due date.")
)

func reviewer(a *authz.Actor, action authz.Action) error {
	r, err := a.Can("roles", action)
	if err == nil && !r.All {
		return httpx.ErrForbidden
	}
	return err
}

func suggest(i db.ReviewItemsRow, since, now time.Time) string {
	if i.UserID != nil && i.HolderStatus != "active" && i.HolderStatus != "invited" {
		return "remove_inactive"
	}
	last := since // nothing is known before measuring began
	if i.AssignedAt != nil && i.AssignedAt.After(last) {
		last = *i.AssignedAt
	}
	if i.LastUsedAt != nil {
		last = *i.LastUsedAt
	}
	if now.Sub(last) > unusedAfter {
		return "remove_unused"
	}
	return "keep"
}

func (s *Service) review(ctx context.Context, q *db.Queries) (ReviewState, error) {
	var out ReviewState
	var err error
	if out.MeasuredSince, err = q.MeasuredSince(ctx); err != nil {
		return out, err
	}
	if last, err := q.LastReview(ctx); err == nil {
		out.Last = &last
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	open, err := q.OpenReview(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	} else if err != nil {
		return out, err
	}
	rows, err := q.ReviewItems(ctx, open.ID)
	if err != nil {
		return out, err
	}
	r := &Review{ID: open.ID, Due: open.Due, StartedAt: open.StartedAt, Overdue: open.Overdue, Items: make([]ReviewItem, len(rows))}
	now := time.Now()
	for i, row := range rows {
		r.Items[i] = ReviewItem{row, suggest(row, out.MeasuredSince, now)}
		if row.Decision != nil {
			r.Decided++
		}
	}
	out.Open = r
	return out, nil
}

func (s *Service) Review(ctx context.Context, a *authz.Actor) (ReviewState, error) {
	if err := reviewer(a, authz.View); err != nil {
		return ReviewState{}, err
	}
	return s.review(ctx, s.q)
}

// StartReview opens a review of everything that is assigned now. Due is a day such as 2026-12-31.
func (s *Service) StartReview(ctx context.Context, a *authz.Actor, due string) (ReviewState, error) {
	var out ReviewState
	if err := reviewer(a, authz.Change); err != nil {
		return out, err
	}
	day, err := time.Parse(time.DateOnly, due)
	if err != nil {
		return out, httpx.Invalid(map[string]string{"due": "unknown"})
	}
	// At least a week to decide, so nothing is removed before people can have looked; at most a year.
	if today := time.Now().UTC().Truncate(24 * time.Hour); day.Before(today.AddDate(0, 0, 7)) || day.After(today.AddDate(1, 0, 0)) {
		return out, httpx.Invalid(map[string]string{"due": "review_range"})
	}
	err = s.tx(ctx, func(q *db.Queries) error {
		if _, err := q.OpenReview(ctx); err == nil {
			return errReviewOpen
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		id, err := q.StartReview(ctx, db.StartReviewParams{Due: due, StartedBy: &a.ID})
		if err != nil {
			return err
		}
		n, err := q.SnapshotReview(ctx, id)
		if err != nil {
			return err
		}
		if err := audit.Write(ctx, q, a, audit.Event{Action: "review.start", Type: "review", ResourceID: id.String(), After: map[string]any{"due": due, "lines": n}}); err != nil {
			return err
		}
		out, err = s.review(ctx, q)
		return err
	})
	return out, err
}

// Decide records "keep", "remove" or, with nil, takes a decision back. Nothing changes until the review is finished.
func (s *Service) Decide(ctx context.Context, a *authz.Actor, review, assignment uuid.UUID, decision *string) error {
	if err := reviewer(a, authz.Change); err != nil {
		return err
	}
	if decision != nil && *decision != "keep" && *decision != "remove" {
		return httpx.Invalid(map[string]string{"decision": "unknown"})
	}
	return s.tx(ctx, func(q *db.Queries) error {
		open, err := q.OpenReview(ctx)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && open.ID != review) {
			return httpx.ErrNotFound
		} else if err != nil {
			return err
		}
		item, err := q.ReviewItem(ctx, db.ReviewItemParams{ReviewID: review, AssignmentID: assignment})
		if err != nil {
			return missing(err)
		}
		n, err := q.DecideReviewItem(ctx, db.DecideReviewItemParams{Decision: decision, DecidedBy: &a.ID, ReviewID: review, AssignmentID: assignment})
		if err != nil || n == 0 {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "review.decide", Type: "review", ResourceID: review.String(), Resource: item.Holder + ", " + item.RoleName,
			Before: map[string]any{"decision": item.Decision}, After: map[string]any{"decision": decision}})
	})
}

// FinishReview applies the decisions. Before the due date every line must be decided.
func (s *Service) FinishReview(ctx context.Context, a *authz.Actor, review uuid.UUID) (ReviewState, error) {
	var out ReviewState
	if err := reviewer(a, authz.Change); err != nil {
		return out, err
	}
	err := s.finish(ctx, a, &review)
	if err == nil {
		out, err = s.review(ctx, s.q)
	}
	return out, err
}

// finish closes the open review. Without an actor it is Riwaq acting after the due date, and undecided lines are removed.
func (s *Service) finish(ctx context.Context, a *authz.Actor, review *uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.LockSuperAdmins(ctx); err != nil {
			return err
		}
		open, err := q.OpenReview(ctx)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && review != nil && open.ID != *review) {
			if a == nil {
				return nil
			}
			return httpx.ErrNotFound
		} else if err != nil {
			return err
		}
		if a == nil && !open.Overdue {
			return nil
		}
		items, err := q.ReviewItems(ctx, open.ID)
		if err != nil {
			return err
		}
		counts := map[string]int{}
		for _, i := range items {
			if i.Decision == nil && !open.Overdue {
				return errUndecided
			}
			outcome := "kept"
			switch {
			case !i.Assigned:
				outcome = "gone" // someone removed it while the review was open
			case i.Decision == nil || *i.Decision == "remove":
				outcome = "removed"
				// Each removal stands alone: one that must be refused does not undo the others.
				err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
					q := s.q.WithTx(sp)
					old, err := q.GetAssignment(ctx, i.AssignmentID)
					if err != nil {
						return err
					}
					if a != nil {
						role, err := loadRole(ctx, q, old.RoleID)
						if err != nil {
							return err
						}
						if err := a.CanGrant(role.permissions(), old.DepartmentID); err != nil {
							return err
						}
					}
					if err := q.DeleteAssignment(ctx, i.AssignmentID); err != nil {
						return err
					}
					if err := authz.KeepSuperAdmin(ctx, q); err != nil {
						return err
					}
					return audit.Write(ctx, q, a, audit.Event{Action: "role.unassign", Type: "role", ResourceID: i.RoleID.String(), Resource: i.RoleName, Before: old,
						Context: map[string]any{"review": open.ID, "holder": i.Holder, "undecided": i.Decision == nil}})
				})
				var refused *httpx.Error
				if errors.Is(err, authz.ErrLastSuperAdmin) || errors.As(err, &refused) {
					outcome = "refused"
				} else if err != nil {
					return err
				}
			}
			counts[outcome]++
			if err := q.SetReviewOutcome(ctx, db.SetReviewOutcomeParams{Outcome: &outcome, ReviewID: open.ID, AssignmentID: i.AssignmentID}); err != nil {
				return err
			}
		}
		var by *uuid.UUID
		if a != nil {
			by = &a.ID
		}
		if err := q.FinishReview(ctx, db.FinishReviewParams{ID: open.ID, FinishedBy: by}); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "review.finish", Type: "review", ResourceID: open.ID.String(),
			Context: map[string]any{"kept": counts["kept"], "removed": counts["removed"], "refused": counts["refused"], "gone": counts["gone"], "afterDueDate": a == nil}})
	})
}

// RunReviews finishes a review whose due date has passed. It looks once an hour, so the day can change in any time zone.
func (s *Service) RunReviews(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if err := s.FinishDue(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "the permission review was not finished", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// FinishDue does once what RunReviews does every hour.
func (s *Service) FinishDue(ctx context.Context) error { return s.finish(ctx, nil, nil) }
