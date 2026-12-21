-- +goose Up
-- riwaq:reversible
-- Chat said during a session: kept with the meeting for the people who were in it (and those running it), and
-- deleted with the session.
CREATE TABLE chat_messages (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  session_id uuid NOT NULL REFERENCES sessions ON DELETE CASCADE,
  user_id uuid,
  guest_id uuid REFERENCES guests ON DELETE SET NULL,
  name text NOT NULL,
  text text NOT NULL CHECK (length(text) BETWEEN 1 AND 2000),
  sent_at timestamptz NOT NULL
);
CREATE INDEX chat_messages_session ON chat_messages (session_id, sent_at);
GRANT SELECT, INSERT, DELETE ON chat_messages TO riwaq_meet_app;

-- +goose Down
DROP TABLE chat_messages;
