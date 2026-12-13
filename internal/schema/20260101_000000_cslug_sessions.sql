-- migrate:up
create table cslug_sessions (
  id text primary key,
  data jsonb not null,
  expires_at timestamptz not null
);
create index cslug_sessions_expires_at on cslug_sessions (expires_at);

-- migrate:down
drop table cslug_sessions;
