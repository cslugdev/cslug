-- migrate:up
create table staff (
  id uuid primary key,
  email text not null,
  name text not null,
  password_hash text not null,
  totp_secret text,                          -- encrypted with APP_KEY; null until set up
  totp_last_step bigint not null default 0,  -- the last code's time step: a code works once
  backup_codes text[] not null default '{}', -- SHA-256 of the unused codes
  created_at timestamptz not null
);
create unique index staff_email on staff (lower(email));

-- migrate:down
drop table staff;
