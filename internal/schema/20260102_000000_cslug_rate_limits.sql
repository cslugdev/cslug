-- migrate:up
-- unlogged: counters need no crash safety and are written on every hit
create unlogged table cslug_rate_limits (
  key text primary key,
  hits integer not null,
  reset_at timestamptz not null
);
create index cslug_rate_limits_reset_at on cslug_rate_limits (reset_at);

-- migrate:down
drop table cslug_rate_limits;
