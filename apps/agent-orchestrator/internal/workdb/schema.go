package workdb

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// schemaLock keeps two processes from changing the schema at once.
const schemaLock = 7_301_955_112

// schema is the changes of the schema, in their order. A step that was released is never edited: add
// another one. They are not .sql files because the image is built from Go files only.
var schema = []string{`
CREATE TABLE control (
	only_row      boolean PRIMARY KEY DEFAULT true CHECK (only_row),
	paused        boolean NOT NULL DEFAULT false,
	pause_reason  text    NOT NULL DEFAULT '',
	-- Work that failed since the last that succeeded.
	failures      integer NOT NULL DEFAULT 0
);
INSERT INTO control DEFAULT VALUES;

CREATE TABLE works (
	id               text PRIMARY KEY,
	state            text NOT NULL CHECK (state IN ('queued', 'running', 'waiting', 'succeeded', 'failed', 'canceled')),
	issue            text NOT NULL,
	requested_by     text NOT NULL,
	error            text NOT NULL DEFAULT '',
	failure_code     text NOT NULL DEFAULT '',
	pull_request_url text NOT NULL DEFAULT '',
	base_branch      text NOT NULL DEFAULT '',
	base_commit      text NOT NULL DEFAULT '',
	publication      jsonb,
	attempts         integer NOT NULL DEFAULT 0,
	-- Runs that an outage ended.
	outages          integer NOT NULL DEFAULT 0,
	steps            bigint NOT NULL DEFAULT 0,
	tokens           bigint NOT NULL DEFAULT 0,
	cancel_requested boolean NOT NULL DEFAULT false,
	not_before       timestamptz,
	create_time      timestamptz NOT NULL DEFAULT now(),
	start_time       timestamptz,
	end_time         timestamptz
);
CREATE INDEX works_open ON works (create_time) WHERE state IN ('queued', 'waiting');

CREATE TABLE runs (
	id          text PRIMARY KEY,
	work_id     text NOT NULL REFERENCES works ON DELETE CASCADE,
	-- lost: the lease ran out.
	state       text NOT NULL CHECK (state IN ('running', 'ended', 'lost')),
	lease_until timestamptz NOT NULL,
	error       text NOT NULL DEFAULT '',
	steps       bigint NOT NULL DEFAULT 0,
	tokens      bigint NOT NULL DEFAULT 0,
	start_time  timestamptz NOT NULL DEFAULT now(),
	end_time    timestamptz
);
CREATE INDEX runs_work ON runs (work_id);
-- One at a time, whatever the code does.
CREATE UNIQUE INDEX runs_one_at_a_time ON runs (state) WHERE state = 'running';

-- What the runs made on the platform and have not removed.
CREATE TABLE places (
	run_id       text NOT NULL REFERENCES runs ON DELETE CASCADE,
	task_id      text NOT NULL,
	workspace_id text NOT NULL,
	create_time  timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (run_id, task_id)
);

-- What came in, and from whom. Pausing and resuming belong to no work.
CREATE TABLE events (
	id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	work_id      text REFERENCES works ON DELETE CASCADE,
	kind         text NOT NULL,
	key          text UNIQUE,
	requested_by text NOT NULL,
	create_time  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX events_work ON events (work_id);

-- The sums of a day in UTC. They are kept longer than the work.
CREATE TABLE days (
	day       date PRIMARY KEY,
	started   integer NOT NULL DEFAULT 0,
	succeeded integer NOT NULL DEFAULT 0,
	failed    integer NOT NULL DEFAULT 0,
	canceled  integer NOT NULL DEFAULT 0,
	steps     bigint  NOT NULL DEFAULT 0,
	tokens    bigint  NOT NULL DEFAULT 0
);
`, `
ALTER TABLE works
	ADD COLUMN waiting_for text NOT NULL DEFAULT '' CHECK (waiting_for IN ('', 'external', 'human')),
	-- When the work last began to wait for its turn.
	ADD COLUMN queued_time timestamptz NOT NULL DEFAULT now(),
	-- What the run that asked the last question leaves to the next one.
	ADD COLUMN kept_commit text NOT NULL DEFAULT '',
	ADD COLUMN progress    text NOT NULL DEFAULT '';
UPDATE works SET queued_time = create_time, waiting_for = CASE state WHEN 'waiting' THEN 'external' ELSE '' END;
ALTER TABLE works ADD CHECK ((state = 'waiting') = (waiting_for <> ''));

CREATE TABLE questions (
	work_id     text NOT NULL REFERENCES works ON DELETE CASCADE,
	number      integer NOT NULL,
	question    text NOT NULL,
	ask_time    timestamptz NOT NULL DEFAULT now(),
	answer      text NOT NULL DEFAULT '',
	answered_by text NOT NULL DEFAULT '',
	answer_time timestamptz,
	PRIMARY KEY (work_id, number)
);

-- What is to happen to work later. A timer is deleted when it fires or is not needed any more.
CREATE TABLE timers (
	work_id  text NOT NULL REFERENCES works ON DELETE CASCADE,
	kind     text NOT NULL,
	due_time timestamptz NOT NULL,
	PRIMARY KEY (work_id, kind)
);
CREATE INDEX timers_due ON timers (due_time);
`, `
ALTER TABLE works
	DROP CONSTRAINT works_waiting_for_check,
	ADD CONSTRAINT works_waiting_for_check CHECK (waiting_for IN ('', 'external', 'human', 'ci')),
	ADD COLUMN ci text NOT NULL DEFAULT '',
	-- When publication was stored.
	ADD COLUMN published_time timestamptz;
`, `
ALTER TABLE works
	DROP CONSTRAINT works_waiting_for_check,
	ADD CONSTRAINT works_waiting_for_check CHECK (waiting_for IN ('', 'external', 'human', 'ci', 'dependency')),
	-- Empty means that nobody gave one.
	ADD COLUMN priority text NOT NULL DEFAULT '' CHECK (priority IN ('', 'high', 'medium', 'low')),
	-- When the pull request was found to be merged.
	ADD COLUMN merge_time timestamptz;

-- Work may only depend on work that was there before it, so there are no cycles.
CREATE TABLE dependencies (
	work_id    text NOT NULL REFERENCES works ON DELETE CASCADE,
	depends_on text NOT NULL REFERENCES works ON DELETE CASCADE,
	PRIMARY KEY (work_id, depends_on)
);
CREATE INDEX dependencies_depends_on ON dependencies (depends_on);
`, `
ALTER TABLE control
	-- What stopped new work: the kind of the notice about it. Empty if a person did, or nothing.
	ADD COLUMN pause_notice     text NOT NULL DEFAULT '',
	-- When new work was last seen to be held back, by a stop or by the limits of the day.
	ADD COLUMN held_time        timestamptz,
	-- Where the notices go on the hosting service, 0 if that is not known, and what it is found by.
	ADD COLUMN notice_thread    integer NOT NULL DEFAULT 0,
	ADD COLUMN notice_thread_id uuid NOT NULL DEFAULT gen_random_uuid();

-- What a person has to be told, each kind once a day in UTC.
CREATE TABLE notices (
	kind        text NOT NULL,
	day         date NOT NULL,
	id          uuid NOT NULL DEFAULT gen_random_uuid(),
	-- It was given to be sent more than once, so it may have been sent without that being known.
	again       boolean NOT NULL DEFAULT false,
	create_time timestamptz NOT NULL DEFAULT now(),
	sent_time   timestamptz,
	PRIMARY KEY (kind, day)
);
`, `
-- The issue on the hosting service that the work is for, 0 if it came in another way.
ALTER TABLE works
	ADD COLUMN issue_number integer NOT NULL DEFAULT 0,
	ADD COLUMN issue_mark   text    NOT NULL DEFAULT '';
CREATE INDEX works_issue_number ON works (issue_number) WHERE issue_number <> 0;

-- Every mark on an issue that is used up. They are never deleted, also not with the work: the issue may stay
-- open and marked, and would begin again.
CREATE TABLE marks (
	mark         text PRIMARY KEY,
	issue_number integer NOT NULL,
	create_time  timestamptz NOT NULL DEFAULT now()
);
`, `
-- The comments on the issues that work is for. The id is not derived from anything: it is in the comment, and
-- whoever could guess it could have the comment be taken for written.
CREATE TABLE deliveries (
	id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	work_id        text NOT NULL REFERENCES works ON DELETE CASCADE,
	kind           text NOT NULL CHECK (kind IN ('question', 'result')),
	-- The question's number, 0 for a result.
	number         integer NOT NULL,
	-- How often it was handed out to be written, and when first. It may be there after any of them.
	tries          integer NOT NULL DEFAULT 0,
	first_try_time timestamptz,
	next_try_time  timestamptz NOT NULL DEFAULT now(),
	create_time    timestamptz NOT NULL DEFAULT now(),
	-- When it was known to be written, or given up because the issue is gone. Then comment_id is 0.
	sent_time      timestamptz,
	comment_id     bigint NOT NULL DEFAULT 0,
	-- When the question was last seen to have no reply.
	heard_time     timestamptz,
	UNIQUE (work_id, kind, number)
);
CREATE INDEX deliveries_due ON deliveries (next_try_time) WHERE sent_time IS NULL;
`, `
-- The schedule that began the work, empty if none did.
ALTER TABLE works ADD COLUMN schedule text NOT NULL DEFAULT '';
CREATE INDEX works_schedule ON works (schedule, create_time) WHERE schedule <> '';

-- The schedules of the repository, as they were read last.
CREATE TABLE schedules (
	name      text PRIMARY KEY,
	at        text NOT NULL,
	-- The latest of its times that is done with.
	last_time timestamptz NOT NULL
);
`, `
ALTER TABLE works
	-- Until when the pull request of ended work is looked at for reviews, NULL if it is not.
	ADD COLUMN review_until  timestamptz,
	-- What was used until the last revision was requested.
	ADD COLUMN steps_before  bigint NOT NULL DEFAULT 0,
	ADD COLUMN tokens_before bigint NOT NULL DEFAULT 0;
CREATE INDEX works_review_until ON works (review_until) WHERE review_until IS NOT NULL;

-- The changes that people requested in reviews of the pull request.
CREATE TABLE revisions (
	work_id      text NOT NULL REFERENCES works ON DELETE CASCADE,
	number       integer NOT NULL,
	request      text NOT NULL,
	requested_by text NOT NULL,
	pull_request integer NOT NULL,
	-- The reviews it is made of. Their ids are not in the order in which they were submitted.
	reviews      bigint[] NOT NULL,
	request_time timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (work_id, number)
);

ALTER TABLE deliveries
	DROP CONSTRAINT deliveries_kind_check,
	ADD CONSTRAINT deliveries_kind_check CHECK (kind IN ('question', 'result', 'limit'));
`, `
ALTER TABLE works
	-- Why the pull request was not merged by the application, empty if nothing says so.
	ADD COLUMN merge_note      text    NOT NULL DEFAULT '',
	-- The commit that the application's merge made, empty if it did not merge. watching says that its CI is
	-- still to be looked at.
	ADD COLUMN merged_commit   text    NOT NULL DEFAULT '',
	ADD COLUMN watching        boolean NOT NULL DEFAULT false,
	ADD COLUMN revert_url      text    NOT NULL DEFAULT '',
	-- A person added to the pull request before it was merged.
	ADD COLUMN edited          boolean NOT NULL DEFAULT false;
CREATE INDEX works_watching ON works (merge_time) WHERE watching;

ALTER TABLE control
	-- Why no pull request is merged by the application, empty if they are.
	ADD COLUMN merging_stopped text NOT NULL DEFAULT '';
`, `
-- What the work is for: empty for work that somebody asked for, plan or defect.
ALTER TABLE works ADD COLUMN kind text NOT NULL DEFAULT '';

-- The parts of the repository that were looked at for defects, and what they held then.
CREATE TABLE plan_areas (
	path       text PRIMARY KEY,
	digest     text NOT NULL,
	look_order bigserial
);

-- The defects that plans found. They are kept longer than their work, so that none is proposed again.
CREATE TABLE proposals (
	id          text PRIMARY KEY,
	area        text NOT NULL,
	file        text NOT NULL,
	title       text NOT NULL,
	work_id     text NOT NULL UNIQUE,
	-- Empty while it is open.
	outcome     text NOT NULL DEFAULT '',
	create_time timestamptz NOT NULL DEFAULT now(),
	settle_time timestamptz
);

ALTER TABLE control
	ADD COLUMN planning_stopped text NOT NULL DEFAULT '',
	-- Decisions before this time do not count towards stopping the planning.
	ADD COLUMN planning_resumed timestamptz NOT NULL DEFAULT '-infinity',
	ADD COLUMN plan_failures    integer NOT NULL DEFAULT 0;
`, `
ALTER TABLE works
	DROP CONSTRAINT works_waiting_for_check,
	ADD CONSTRAINT works_waiting_for_check CHECK (waiting_for IN ('', 'external', 'human', 'ci', 'dependency', 'children')),
	ADD COLUMN triaged        boolean NOT NULL DEFAULT false,
	ADD COLUMN model_priority text    NOT NULL DEFAULT '' CHECK (model_priority IN ('', 'high', 'medium', 'low')),
	ADD COLUMN model_reason   text    NOT NULL DEFAULT '',
	-- The work that this one is a part of, empty if it is none.
	ADD COLUMN parent         text    NOT NULL DEFAULT '',
	-- How often parts were added after the work was split.
	ADD COLUMN rounds         integer NOT NULL DEFAULT 0,
	-- A person closed its pull request: it is not made again.
	ADD COLUMN dropped        boolean NOT NULL DEFAULT false;
CREATE INDEX works_parent ON works (parent) WHERE parent <> '';

-- A triage named it, and no person did: the work does not end if it is never merged.
ALTER TABLE dependencies ADD COLUMN guessed boolean NOT NULL DEFAULT false;

ALTER TABLE control
	-- Whether the repository asks for tasks to be triaged.
	ADD COLUMN triage boolean NOT NULL DEFAULT false;
`, `
-- Several runs may be in progress, but never two of one work, whatever the code does.
DROP INDEX runs_one_at_a_time;
CREATE UNIQUE INDEX runs_one_per_work ON runs (work_id) WHERE state = 'running';
`, `
-- The workspaces that runs have at once, over all processes. Those of a run that is over do not count.
CREATE TABLE slots (
	id     text PRIMARY KEY,
	run_id text NOT NULL REFERENCES runs ON DELETE CASCADE
);
CREATE INDEX slots_run ON slots (run_id);
`}

// Migrate implements work.Store. Each step is one transaction, so an update that is cut off goes on
// where it stopped.
func (s *Store) Migrate(ctx context.Context) error { return s.migrate(ctx, schema) }

func (s *Store) migrate(ctx context.Context, steps []string) error {
	for done := false; !done; {
		if err := s.transaction(ctx, func(tx pgx.Tx) (err error) {
			done, err = migrateOnce(ctx, tx, steps)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// migrateOnce does the next step, or returns true if there is none.
func migrateOnce(ctx context.Context, tx pgx.Tx, steps []string) (bool, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(schemaLock)); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_steps (step integer PRIMARY KEY)`); err != nil {
		return false, err
	}
	var done int
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(step), 0) FROM schema_steps`).Scan(&done); err != nil {
		return false, err
	}
	switch {
	case done > len(steps):
		return false, fmt.Errorf("the database is at step %d, and this version knows only %d", done, len(steps))
	case done == len(steps):
		return true, nil
	}
	if _, err := tx.Exec(ctx, steps[done]); err != nil {
		return false, fmt.Errorf("schema step %d: %w", done+1, err)
	}
	_, err := tx.Exec(ctx, `INSERT INTO schema_steps VALUES ($1)`, done+1)
	return false, err
}
