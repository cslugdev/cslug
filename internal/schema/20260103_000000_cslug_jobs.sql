-- migrate:up
create table cslug_jobs (
  id bigint generated always as identity primary key,
  queue text not null default 'default',
  kind text not null,
  payload jsonb not null,
  attempts integer not null default 0,
  max_attempts integer not null default 3,
  timeout_seconds integer not null default 60,
  run_at timestamptz not null,
  reserved_until timestamptz,
  last_error text,
  created_at timestamptz not null
);
-- the workers' query: due, unreserved jobs of some queues, oldest first
create index cslug_jobs_due on cslug_jobs (queue, run_at, id);

create table cslug_failed_jobs (
  id bigint generated always as identity primary key,
  queue text not null,
  kind text not null,
  payload jsonb not null,
  attempts integer not null,
  error text not null,
  failed_at timestamptz not null
);

-- migrate:down
drop table cslug_failed_jobs;
drop table cslug_jobs;
