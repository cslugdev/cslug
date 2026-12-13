-- migrate:up
create table members (
  id uuid primary key,
  email text not null,
  locale text not null default 'en',
  created_at timestamptz not null,
  last_login_at timestamptz
);
create unique index members_email on members (lower(email));

-- migrate:down
drop table members;
