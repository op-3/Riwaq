package people

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/common/httpx"
)

// MostAtOnce is how many accounts one bulk action may name.
const MostAtOnce = 100

type BulkFailure struct {
	ID   uuid.UUID `json:"id"`
	Code string    `json:"code"`
}

// BulkResult says what happened to each account: an action on many is not all or nothing.
type BulkResult struct {
	Done   int           `json:"done"`
	Failed []BulkFailure `json:"failed"`
}

// MoveMany suspends or reactivates several accounts. Each one is decided, changed and recorded on its own, exactly
// as if it had been done alone, so one refusal does not undo the others.
func (s *Service) MoveMany(ctx context.Context, a *authz.Actor, ids []uuid.UUID, verb, reason string) (BulkResult, error) {
	out := BulkResult{Failed: []BulkFailure{}}
	if verb != "suspend" && verb != "reactivate" {
		return out, httpx.ErrNotFound
	}
	if _, err := a.Can(area, authz.Change); err != nil { // refused once, not once per account
		return out, err
	}
	if len(ids) == 0 {
		return out, httpx.Invalid(map[string]string{"ids": "required"})
	} else if len(ids) > MostAtOnce {
		return out, httpx.Invalid(map[string]string{"ids": "too_many"})
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		err := s.Move(ctx, a, id, verb, reason)
		var refused *httpx.Error
		switch {
		case err == nil:
			out.Done++
		case errors.As(err, &refused) && refused.Code == "invalid":
			return out, err // the reason is missing: nothing was changed, and nothing would be
		case errors.As(err, &refused):
			out.Failed = append(out.Failed, BulkFailure{id, refused.Code})
		default:
			return out, err
		}
	}
	return out, nil
}
