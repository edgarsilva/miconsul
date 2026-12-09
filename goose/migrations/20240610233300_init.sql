-- +goose Up
-- +goose StatementBegin
CREATE TABLE IF NOT EXISTS users (
  id INTEGER PRIMARY KEY,
  uid TEXT NOT NULL UNIQUE,
  ext_id TEXT NOT NULL DEFAULT '',
  profile_pic TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL DEFAULT '',
  email TEXT NOT NULL UNIQUE,
  password TEXT NOT NULL DEFAULT '',
  theme TEXT NOT NULL DEFAULT '',
  reset_token TEXT NOT NULL DEFAULT '',
  confirm_email_token TEXT NOT NULL DEFAULT '',
  confirm_email_expires_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  reset_token_expires_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  phone TEXT NOT NULL DEFAULT '',
  timezone TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL,
  created_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  updated_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00'
);
CREATE INDEX IF NOT EXISTS idx_users_role ON users(role);
CREATE INDEX IF NOT EXISTS idx_users_ext_id ON users(ext_id);

CREATE TABLE IF NOT EXISTS clinics (
  id INTEGER PRIMARY KEY,
  uid TEXT NOT NULL UNIQUE,
  ext_id TEXT NOT NULL DEFAULT '',
  user_id INTEGER NOT NULL,
  cover_pic TEXT NOT NULL DEFAULT '',
  profile_pic TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL,
  email TEXT NOT NULL DEFAULT '',
  phone TEXT NOT NULL,
  line1 TEXT NOT NULL DEFAULT '',
  line2 TEXT NOT NULL DEFAULT '',
  city TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL DEFAULT '',
  country TEXT NOT NULL DEFAULT '',
  zip TEXT NOT NULL DEFAULT '',
  whatsapp TEXT NOT NULL DEFAULT '',
  telegram TEXT NOT NULL DEFAULT '',
  messenger TEXT NOT NULL DEFAULT '',
  instagram TEXT NOT NULL DEFAULT '',
  facebook TEXT NOT NULL DEFAULT '',
  favorite NUMERIC NOT NULL DEFAULT 0,
  price INTEGER NOT NULL DEFAULT 0,
  deleted_at DATETIME,
  created_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  updated_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  FOREIGN KEY(user_id) REFERENCES users(id)
);
CREATE INDEX IF NOT EXISTS idx_clinics_user_id ON clinics(user_id);

CREATE TABLE IF NOT EXISTS patients (
  id INTEGER PRIMARY KEY,
  uid TEXT NOT NULL UNIQUE,
  ext_id TEXT NOT NULL DEFAULT '',
  user_id INTEGER NOT NULL,
  email TEXT NOT NULL DEFAULT '',
  phone TEXT NOT NULL,
  ocupation TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL,
  profile_pic TEXT NOT NULL DEFAULT '',
  family_history TEXT NOT NULL DEFAULT '',
  medical_background TEXT NOT NULL DEFAULT '',
  notes TEXT NOT NULL DEFAULT '',
  line1 TEXT NOT NULL DEFAULT '',
  line2 TEXT NOT NULL DEFAULT '',
  city TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL DEFAULT '',
  country TEXT NOT NULL DEFAULT '',
  zip TEXT NOT NULL DEFAULT '',
  whatsapp TEXT NOT NULL DEFAULT '',
  telegram TEXT NOT NULL DEFAULT '',
  messenger TEXT NOT NULL DEFAULT '',
  instagram TEXT NOT NULL DEFAULT '',
  facebook TEXT NOT NULL DEFAULT '',
  age INTEGER NOT NULL DEFAULT 0,
  enable_notifications NUMERIC NOT NULL DEFAULT 0,
  via_email NUMERIC NOT NULL DEFAULT 0,
  via_whatsapp NUMERIC NOT NULL DEFAULT 0,
  via_messenger NUMERIC NOT NULL DEFAULT 0,
  via_telegram NUMERIC NOT NULL DEFAULT 0,
  deleted_at DATETIME,
  created_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  updated_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  FOREIGN KEY(user_id) REFERENCES users(id)
);
CREATE INDEX IF NOT EXISTS idx_patients_user_id ON patients(user_id);

CREATE TABLE IF NOT EXISTS appointments (
  id INTEGER PRIMARY KEY,
  uid TEXT NOT NULL UNIQUE,
  ext_id TEXT NOT NULL DEFAULT '',
  token TEXT NOT NULL DEFAULT '',
  summary TEXT NOT NULL DEFAULT '',
  observations TEXT NOT NULL DEFAULT '',
  conclusions TEXT NOT NULL DEFAULT '',
  notes TEXT NOT NULL DEFAULT '',
  hashtags TEXT NOT NULL DEFAULT '',
  timezone TEXT NOT NULL DEFAULT '',
  user_id INTEGER NOT NULL,
  clinic_id INTEGER NOT NULL,
  patient_id INTEGER NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending',
  duration INTEGER NOT NULL DEFAULT 0,
  price INTEGER NOT NULL DEFAULT 0,
  booked_year INTEGER NOT NULL DEFAULT 0,
  booked_month INTEGER NOT NULL DEFAULT 0,
  booked_day INTEGER NOT NULL DEFAULT 0,
  booked_hour INTEGER NOT NULL DEFAULT 0,
  booked_minute INTEGER NOT NULL DEFAULT 0,
  no_show NUMERIC NOT NULL DEFAULT 0,
  enable_notifications NUMERIC NOT NULL DEFAULT 0,
  via_email NUMERIC NOT NULL DEFAULT 0,
  via_whatsapp NUMERIC NOT NULL DEFAULT 0,
  via_messenger NUMERIC NOT NULL DEFAULT 0,
  via_telegram NUMERIC NOT NULL DEFAULT 0,
  booked_at DATETIME NOT NULL,
  old_booked_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  booked_alert_sent_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  reminder_alert_sent_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  viewed_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  confirmed_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  done_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  canceled_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  pending_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  rescheduled_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  deleted_at DATETIME,
  created_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  updated_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  FOREIGN KEY(user_id) REFERENCES users(id),
  FOREIGN KEY(clinic_id) REFERENCES clinics(id),
  FOREIGN KEY(patient_id) REFERENCES patients(id)
);
CREATE INDEX IF NOT EXISTS idx_appointments_user_id ON appointments(user_id);
CREATE INDEX IF NOT EXISTS idx_appointments_status ON appointments(status);
CREATE INDEX IF NOT EXISTS idx_appointments_clinic_id ON appointments(clinic_id);
CREATE INDEX IF NOT EXISTS idx_appointments_patient_id ON appointments(patient_id);
CREATE INDEX IF NOT EXISTS idx_appointments_booked_at ON appointments(booked_at);
CREATE INDEX IF NOT EXISTS idx_appointments_old_booked_at ON appointments(old_booked_at);

CREATE TABLE IF NOT EXISTS alerts (
  id INTEGER PRIMARY KEY,
  uid TEXT NOT NULL UNIQUE,
  medium TEXT NOT NULL,
  name TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  sub TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL DEFAULT '',
  "from" TEXT NOT NULL DEFAULT '',
  "to" TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'pending',
  alertable_id TEXT NOT NULL DEFAULT '',
  alertable_type TEXT NOT NULL DEFAULT '',
  created_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  updated_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00'
);
CREATE INDEX IF NOT EXISTS poly_fevnt_idx ON alerts(alertable_id, alertable_type);
CREATE INDEX IF NOT EXISTS idx_alerts_status ON alerts(status);
CREATE INDEX IF NOT EXISTS idx_alerts_name ON alerts(name);
CREATE INDEX IF NOT EXISTS idx_alerts_medium ON alerts(medium);

CREATE TABLE IF NOT EXISTS feed_events (
  id INTEGER PRIMARY KEY,
  uid TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL DEFAULT '',
  subject TEXT NOT NULL DEFAULT '',
  subject_id TEXT NOT NULL DEFAULT '',
  subject_type TEXT NOT NULL DEFAULT '',
  subject_url TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL DEFAULT '',
  target TEXT NOT NULL DEFAULT '',
  target_id TEXT NOT NULL DEFAULT '',
  target_type TEXT NOT NULL DEFAULT '',
  target_url TEXT NOT NULL DEFAULT '',
  ocurred_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  extra1 TEXT NOT NULL DEFAULT '',
  extra2 TEXT NOT NULL DEFAULT '',
  extra3 TEXT NOT NULL DEFAULT '',
  feed_eventable_id TEXT NOT NULL DEFAULT '',
  feed_eventable_type TEXT NOT NULL DEFAULT '',
  created_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  updated_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00'
);
CREATE INDEX IF NOT EXISTS fe_target_idx ON feed_events(target, target_id);
CREATE INDEX IF NOT EXISTS idx_feed_events_ocurred_at ON feed_events(ocurred_at);
CREATE INDEX IF NOT EXISTS fe_poly_idx ON feed_events(feed_eventable_id, feed_eventable_type);
CREATE INDEX IF NOT EXISTS idx_feed_events_name ON feed_events(name);
CREATE INDEX IF NOT EXISTS fe_subject_idx ON feed_events(subject_id, subject_type);
CREATE INDEX IF NOT EXISTS idx_feed_events_action ON feed_events(action);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
SELECT 'No goose down action for initial migration.';
-- +goose StatementEnd
