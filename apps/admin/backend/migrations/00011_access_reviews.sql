-- +goose Up
-- A permission review: every role assignment is looked at and kept or removed by a date.
CREATE TABLE access_reviews (
  id          uuid PRIMARY KEY DEFAULT uuidv7(),
  due         date NOT NULL, -- in the organization's time zone; after it, what is undecided is removed
  started_by  uuid REFERENCES users ON DELETE SET NULL,
  started_at  timestamptz NOT NULL DEFAULT now(),
  finished_by uuid REFERENCES users ON DELETE SET NULL, -- empty when Riwaq finished it after the date
  finished_at timestamptz
);
CREATE UNIQUE INDEX access_reviews_open ON access_reviews ((true)) WHERE finished_at IS NULL; -- one at a time

-- What was assigned when the review started. Kept as text too, so a finished review still reads after roles and people are gone.
CREATE TABLE access_review_items (
  review_id     uuid NOT NULL REFERENCES access_reviews ON DELETE CASCADE,
  assignment_id uuid NOT NULL,
  role_id       uuid NOT NULL,
  role_key      text,
  role_name     text NOT NULL,
  user_id       uuid,
  group_id      uuid,
  holder        text NOT NULL,
  department_id uuid,
  decision      text CHECK (decision IN ('keep','remove')),
  decided_by    uuid REFERENCES users ON DELETE SET NULL,
  decided_at    timestamptz,
  outcome       text CHECK (outcome IN ('kept','removed','gone','refused')), -- set when the review is finished
  PRIMARY KEY (review_id, assignment_id)
);
GRANT SELECT, INSERT, UPDATE ON access_reviews, access_review_items TO riwaq_admin_app;

-- "Last used" of a role is measured from now on. Before this moment nothing is known, and the review says so.
INSERT INTO settings (key, value) VALUES ('reviews.measured_since', jsonb_build_object('at', now())) ON CONFLICT DO NOTHING;

-- +goose Down
DROP TABLE access_review_items, access_reviews;
DELETE FROM settings WHERE key = 'reviews.measured_since';
