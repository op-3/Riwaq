package files

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/drive/internal/db"
)

// Files that another Riwaq product keeps in Drive for a person: Meet's recordings. The product acts for the person
// through the same operations a page uses (Begin, Part, Complete, Share, SetLink, Trash), so the person's access,
// the organization's limits, quotas, scanning and activity apply unchanged. Drive keeps no product's records.

// ProductFolder is the folder at the top of the person's own space with this name, made when there is none.
func (s *Service) ProductFolder(ctx context.Context, owner uuid.UUID, name string) (uuid.UUID, error) {
	name, err := cleanName(name)
	if err != nil {
		return uuid.Nil, err
	}
	space, err := s.MySpace(ctx, owner)
	if err != nil {
		return uuid.Nil, err
	}
	it, err := s.q().ItemNamed(ctx, db.ItemNamedParams{SpaceID: space, Name: name})
	switch {
	case err == nil && it.Kind == "folder":
		return it.ID, nil
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return uuid.Nil, err
	}
	// None, or a file has the name: a folder with a free name beside it.
	v, err := s.CreateFolder(ctx, owner, nil, &space, name, "rename")
	if err != nil {
		return uuid.Nil, err
	}
	return v.ID, nil
}

// ProductShare lets these people view the item, in groups of what one share allows. People the directory no longer
// knows are left out.
func (s *Service) ProductShare(ctx context.Context, owner, id uuid.UUID, viewers []uuid.UUID) error {
	var to []Principal
	for _, v := range viewers {
		if p := (Principal{Kind: "person", ID: v}); v != owner && s.known(p) {
			to = append(to, p)
		}
	}
	for len(to) > 0 {
		n := min(len(to), 50)
		if err := s.Share(ctx, owner, id, to[:n], Viewer, nil); err != nil {
			return err
		}
		to = to[n:]
	}
	return nil
}

// KeepInside makes sure the item never gets a link for people outside the organization.
func (s *Service) KeepInside(ctx context.Context, owner, id uuid.UUID) error {
	return s.tx(ctx, func(q *db.Queries) error {
		if _, _, err := s.item(ctx, q, owner, id, Manager); err != nil {
			return err
		}
		return q.KeepInside(ctx, id)
	})
}
