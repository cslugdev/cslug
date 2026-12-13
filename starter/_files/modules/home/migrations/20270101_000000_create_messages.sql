-- cslug:up
create table messages (
  id uuid primary key,
  body text not null,
  created_at timestamptz not null
);

-- cslug:down
drop table messages;
