-- migrate:up
-- one-time tokens (sign-in links) that were used: a second use finds its row
create table cslug_used_tokens (
  hash text primary key,
  expires_at timestamptz not null
);
create index cslug_used_tokens_expires_at on cslug_used_tokens (expires_at);

-- migrate:down
drop table cslug_used_tokens;
