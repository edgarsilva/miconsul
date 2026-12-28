CREATE TABLE goose_db_version (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		version_id INTEGER NOT NULL,
		is_applied INTEGER NOT NULL,
		tstamp TIMESTAMP DEFAULT (datetime('now'))
	);
CREATE TABLE sqlite_sequence(name,seq);
CREATE TABLE users (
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
, locale TEXT NOT NULL DEFAULT '');
CREATE INDEX idx_users_role ON users(role);
CREATE INDEX idx_users_ext_id ON users(ext_id);
CREATE UNIQUE INDEX idx_users_ext_id_unique ON users(ext_id) WHERE ext_id != '';
CREATE TABLE clinics (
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
CREATE INDEX idx_clinics_user_id ON clinics(user_id);
CREATE TABLE patients (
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
  updated_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00', via_sms NUMERIC NOT NULL DEFAULT 0,
  FOREIGN KEY(user_id) REFERENCES users(id)
);
CREATE INDEX idx_patients_user_id ON patients(user_id);
CREATE TABLE appointments (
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
  viewed_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  confirmed_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  done_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  canceled_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  pending_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  rescheduled_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  deleted_at DATETIME,
  created_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  updated_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00', via_sms NUMERIC NOT NULL DEFAULT 0,
  FOREIGN KEY(user_id) REFERENCES users(id),
  FOREIGN KEY(clinic_id) REFERENCES clinics(id),
  FOREIGN KEY(patient_id) REFERENCES patients(id)
);
CREATE INDEX idx_appointments_user_id ON appointments(user_id);
CREATE INDEX idx_appointments_status ON appointments(status);
CREATE INDEX idx_appointments_clinic_id ON appointments(clinic_id);
CREATE INDEX idx_appointments_patient_id ON appointments(patient_id);
CREATE INDEX idx_appointments_booked_at ON appointments(booked_at);
CREATE TABLE "notifications" (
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
  notifiable_id TEXT NOT NULL DEFAULT '',
  notifiable_type TEXT NOT NULL DEFAULT '',
  created_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  updated_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00'
);
CREATE INDEX poly_fevnt_idx ON "notifications"(notifiable_id, notifiable_type);
CREATE INDEX idx_alerts_status ON "notifications"(status);
CREATE INDEX idx_alerts_name ON "notifications"(name);
CREATE INDEX idx_alerts_medium ON "notifications"(medium);
CREATE TABLE feed_events (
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
, ext_id TEXT NOT NULL DEFAULT '', actor TEXT NOT NULL DEFAULT '', actor_id TEXT NOT NULL DEFAULT '', actor_url TEXT NOT NULL DEFAULT '');
CREATE INDEX fe_target_idx ON feed_events(target, target_id);
CREATE INDEX idx_feed_events_ocurred_at ON feed_events(ocurred_at);
CREATE INDEX fe_poly_idx ON feed_events(feed_eventable_id, feed_eventable_type);
CREATE INDEX idx_feed_events_name ON feed_events(name);
CREATE INDEX fe_subject_idx ON feed_events(subject_id, subject_type);
CREATE INDEX idx_feed_events_action ON feed_events(action);
CREATE INDEX `idx_patients_user_id_created_at` ON `patients`(`user_id`, `created_at` DESC);
CREATE INDEX clinics_idx_user_id_favorite_created_at ON clinics(user_id, favorite, created_at);
CREATE INDEX patients_idx_user_id_deleted_at ON patients(user_id, deleted_at);
CREATE INDEX idx_feed_events_ext_id ON feed_events(ext_id);
CREATE INDEX idx_notifications_status ON notifications(status);
CREATE INDEX idx_notifications_name ON notifications(name);
CREATE INDEX idx_notifications_medium ON notifications(medium);
CREATE UNIQUE INDEX idx_appointments_token ON appointments(token) WHERE token IS NOT NULL AND token != '';
CREATE TABLE global_search_docs (
  id INTEGER PRIMARY KEY,
  gid TEXT NOT NULL UNIQUE,
  kind TEXT NOT NULL,
  "primary" TEXT NOT NULL DEFAULT '',
  "secondary" TEXT NOT NULL DEFAULT '',
  "tertiary" TEXT NOT NULL DEFAULT ''
);
CREATE VIRTUAL TABLE global_fts USING fts5(
  "primary", "secondary", "tertiary",
  content='global_search_docs', content_rowid='id'
);
/* global_fts("primary",secondary,tertiary) */
CREATE TABLE 'global_fts_data'(id INTEGER PRIMARY KEY, block BLOB);
CREATE TABLE 'global_fts_idx'(segid, term, pgno, PRIMARY KEY(segid, term)) WITHOUT ROWID;
CREATE TABLE 'global_fts_docsize'(id INTEGER PRIMARY KEY, sz BLOB);
CREATE TABLE 'global_fts_config'(k PRIMARY KEY, v) WITHOUT ROWID;
CREATE TRIGGER trgr_insert_global_search_docs_on_gfts
  AFTER INSERT ON global_search_docs
BEGIN
  INSERT INTO global_fts (rowid, "primary", "secondary", "tertiary")
  VALUES (NEW.id, NEW."primary", NEW."secondary", NEW."tertiary");
END;
CREATE TRIGGER trgr_update_global_search_docs_on_gfts
  AFTER UPDATE ON global_search_docs
BEGIN
  INSERT INTO global_fts (global_fts, rowid, "primary", "secondary", "tertiary")
  VALUES ('delete', OLD.id, OLD."primary", OLD."secondary", OLD."tertiary");
  INSERT INTO global_fts (rowid, "primary", "secondary", "tertiary")
  VALUES (NEW.id, NEW."primary", NEW."secondary", NEW."tertiary");
END;
CREATE TRIGGER trgr_delete_global_search_docs_on_gfts
  AFTER DELETE ON global_search_docs
BEGIN
  INSERT INTO global_fts (global_fts, rowid, "primary", "secondary", "tertiary")
  VALUES ('delete', OLD.id, OLD."primary", OLD."secondary", OLD."tertiary");
END;
CREATE TRIGGER trgr_insert_clinics_on_gfts
  AFTER INSERT ON clinics
BEGIN
  INSERT INTO global_search_docs (gid, kind, "primary", "secondary", "tertiary")
  VALUES (
      NEW.uid,
      'clinics',
      NEW.name,
      NEW.phone || ' ' || ifnull(NEW.email, ''),
      ifnull(NEW.ext_id, '')
  );
END;
CREATE TRIGGER trgr_update_clinics_on_gfts
  AFTER UPDATE OF uid, name, phone, email, ext_id ON clinics
BEGIN
  UPDATE global_search_docs
  SET
      gid = NEW.uid,
      "primary" = NEW.name,
      "secondary" = NEW.phone || ' ' || ifnull(NEW.email, ''),
      "tertiary" = ifnull(NEW.ext_id, '')
  WHERE gid = OLD.uid;
END;
CREATE TRIGGER trgr_delete_clinics_on_gfts
  AFTER DELETE ON clinics
BEGIN
  DELETE FROM global_search_docs
  WHERE gid = OLD.uid;
END;
CREATE TRIGGER trgr_insert_patients_on_gfts
  AFTER INSERT ON patients
BEGIN
  INSERT INTO global_search_docs (gid, kind, "primary", "secondary", "tertiary")
  VALUES (
      NEW.uid,
      'patients',
      NEW.name,
      ifnull(NEW.email, '') || ' ' || NEW.phone,
      ifnull(NEW.ocupation, '') || ' ' || ifnull(NEW.family_history, '') || ' ' || ifnull(NEW.medical_background, '') || ' ' || ifnull(NEW.notes, '')
  );
END;
CREATE TRIGGER trgr_update_patients_on_gfts
  AFTER UPDATE OF uid, name, email, phone, ocupation, family_history, medical_background, notes ON patients
BEGIN
  UPDATE global_search_docs
  SET
      gid = NEW.uid,
      "primary" = NEW.name,
      "secondary" = ifnull(NEW.email, '') || ' ' || NEW.phone,
      "tertiary" = ifnull(NEW.ocupation, '') || ' ' || ifnull(NEW.family_history, '') || ' ' || ifnull(NEW.medical_background, '') || ' ' || ifnull(NEW.notes, '')
  WHERE gid = OLD.uid;
END;
CREATE TRIGGER trgr_delete_patients_on_gfts
  AFTER DELETE ON patients
BEGIN
  DELETE FROM global_search_docs
  WHERE gid = OLD.uid;
END;
CREATE TABLE assets (
  id INTEGER PRIMARY KEY,
  uid TEXT NOT NULL,
  key TEXT NOT NULL,
  content_type TEXT NOT NULL,
  size INTEGER NOT NULL DEFAULT 0,
  width INTEGER NOT NULL DEFAULT 0,
  height INTEGER NOT NULL DEFAULT 0,
  owner_type TEXT NOT NULL,
  owner_id INTEGER NOT NULL,
  created_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  updated_at DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00'
);
CREATE UNIQUE INDEX idx_assets_uid ON assets (uid);
CREATE UNIQUE INDEX idx_assets_key ON assets (key);
CREATE INDEX idx_assets_owner ON assets (owner_type, owner_id);
