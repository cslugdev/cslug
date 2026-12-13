-- migrate:up
create table messages (
  id uuid primary key,
  body text not null,
  created_at timestamptz not null
);

-- migrate:down
drop table messages;
