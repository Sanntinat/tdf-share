-- File catalog: what tdf-share knows about each file besides its encrypted
-- bytes. Access control lives in each TDF; this table only lists files.
CREATE TABLE files (
    id             text PRIMARY KEY,
    name           text        NOT NULL,
    content_type   text        NOT NULL,
    size           bigint      NOT NULL CHECK (size >= 0),
    owner_sub      text        NOT NULL,
    owner_username text        NOT NULL,
    level          text        NOT NULL,
    classified     text        NOT NULL,
    departments    text[]      NOT NULL DEFAULT '{}',
    categories     text[]      NOT NULL DEFAULT '{}',
    created_at     timestamptz NOT NULL,
    updated_at     timestamptz NOT NULL
);

CREATE INDEX files_created_at ON files (created_at DESC);

-- Audit log. Append only: the triggers below reject UPDATE, DELETE and
-- TRUNCATE for every role, the owner included. Someone who can drop the
-- triggers can still change rows, which is what the hash chain is for:
-- each row stores the hash of the previous row's hash and its own content,
-- so an edit or a deleted row shows up when the chain is verified.
CREATE TABLE audit_events (
    id         bigint PRIMARY KEY,
    time       timestamptz NOT NULL,
    action     text        NOT NULL,
    actor      text        NOT NULL,
    actor_id   text        NOT NULL DEFAULT '',
    file_id    text        NOT NULL DEFAULT '',
    file_name  text        NOT NULL DEFAULT '',
    file_owner text        NOT NULL DEFAULT '',
    outcome    text        NOT NULL,
    remote_ip  text        NOT NULL DEFAULT '',
    details    jsonb,
    prev_hash  text        NOT NULL,
    hash       text        NOT NULL UNIQUE
);

CREATE INDEX audit_events_time ON audit_events (time DESC);
CREATE INDEX audit_events_actor_id ON audit_events (actor_id, id DESC);
CREATE INDEX audit_events_file_owner ON audit_events (file_owner, id DESC);
CREATE INDEX audit_events_file_id ON audit_events (file_id, id DESC);

CREATE FUNCTION audit_events_append_only() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit_events is append only (% refused)', TG_OP
        USING ERRCODE = 'insufficient_privilege';
END;
$$;

CREATE TRIGGER audit_events_no_update_delete
    BEFORE UPDATE OR DELETE ON audit_events
    FOR EACH ROW EXECUTE FUNCTION audit_events_append_only();

CREATE TRIGGER audit_events_no_truncate
    BEFORE TRUNCATE ON audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION audit_events_append_only();
