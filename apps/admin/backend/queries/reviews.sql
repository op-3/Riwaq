-- name: OpenReview :one
SELECT r.id, r.due::text AS due, r.started_at, r.started_by,
  (r.due < (now() AT TIME ZONE coalesce((SELECT time_zone FROM organization), 'UTC'))::date)::boolean AS overdue
FROM access_reviews r WHERE r.finished_at IS NULL FOR UPDATE;

-- name: LastReview :one
SELECT r.id, r.due::text AS due, r.started_at, r.finished_at, r.finished_by,
  (SELECT count(*) FROM access_review_items i WHERE i.review_id = r.id AND i.outcome = 'kept')::int AS kept,
  (SELECT count(*) FROM access_review_items i WHERE i.review_id = r.id AND i.outcome = 'removed')::int AS removed,
  (SELECT count(*) FROM access_review_items i WHERE i.review_id = r.id AND i.outcome = 'refused')::int AS refused,
  (SELECT count(*) FROM access_review_items i WHERE i.review_id = r.id AND i.outcome = 'gone')::int AS gone
FROM access_reviews r WHERE r.finished_at IS NOT NULL ORDER BY r.finished_at DESC LIMIT 1;

-- name: StartReview :one
INSERT INTO access_reviews (due, started_by) VALUES (to_date(@due::text, 'YYYY-MM-DD'), @started_by) RETURNING id;

-- name: SnapshotReview :execrows
INSERT INTO access_review_items (review_id, assignment_id, role_id, role_key, role_name, user_id, group_id, holder, department_id)
SELECT @review_id, ra.id, r.id, r.key, r.name, ra.user_id, ra.group_id,
  coalesce(g.name, nullif(trim(u.first_name || ' ' || u.last_name), ''), u.email), ra.department_id
FROM role_assignments ra JOIN roles r ON r.id = ra.role_id LEFT JOIN users u ON u.id = ra.user_id LEFT JOIN groups g ON g.id = ra.group_id
WHERE ra.ends_at IS NULL OR ra.ends_at > now();

-- name: ReviewItems :many
SELECT i.assignment_id, i.role_id, i.role_key, i.role_name, i.user_id, i.group_id, i.department_id, i.decision, i.outcome,
  coalesce(g.name, nullif(trim(u.first_name || ' ' || u.last_name), ''), u.email, i.holder)::text AS holder,
  coalesce(u.status, '')::text AS holder_status, u.department_id AS holder_department,
  (ra.id IS NOT NULL)::boolean AS assigned, ra.last_used_at, ra.created_at AS assigned_at
FROM access_review_items i
LEFT JOIN role_assignments ra ON ra.id = i.assignment_id
LEFT JOIN users u ON u.id = i.user_id LEFT JOIN groups g ON g.id = i.group_id
WHERE i.review_id = $1 ORDER BY (i.decision IS NOT NULL), i.holder, i.role_name, i.assignment_id;

-- name: DecideReviewItem :execrows
UPDATE access_review_items SET decision = sqlc.narg(decision), decided_by = @decided_by, decided_at = now()
WHERE review_id = @review_id AND assignment_id = @assignment_id AND decision IS DISTINCT FROM sqlc.narg(decision);

-- name: ReviewItem :one
SELECT * FROM access_review_items WHERE review_id = $1 AND assignment_id = $2;

-- name: SetReviewOutcome :exec
UPDATE access_review_items SET outcome = @outcome WHERE review_id = @review_id AND assignment_id = @assignment_id;

-- name: FinishReview :exec
UPDATE access_reviews SET finished_at = now(), finished_by = @finished_by WHERE id = @id;

-- name: MeasuredSince :one
SELECT coalesce((SELECT (value->>'at')::timestamptz FROM settings WHERE key = 'reviews.measured_since'), now())::timestamptz;
