-- A made-up Apple Mail "Envelope Index" for tests: the macOS 15 shape.
--
-- The one difference sully cares about: message_global_data has NO message_id_header column, so the
-- Message-ID must be read from each message's .emlx file. That is from the device check written up
-- in elfensky/macos-apps-mcp (.planning/research/mail-index-schema-sequoia.md, MIT; macOS 15.6.1
-- and 15.7.9). The rest of the column names are assumed to match macOS 26 (mgcrea/cupertino's
-- probe, MIT): no source lists every macOS 15 column. Declared TYPES and indexes are sully's guess.
-- No real mail was used to make this file.

CREATE TABLE messages (
  ROWID INTEGER PRIMARY KEY AUTOINCREMENT,
  message_id INTEGER NOT NULL DEFAULT 0,
  global_message_id INTEGER NOT NULL,
  remote_id INTEGER,
  document_id TEXT,
  sender INTEGER,
  subject_prefix TEXT,
  subject INTEGER NOT NULL,
  summary INTEGER,
  date_sent INTEGER,
  date_received INTEGER,
  mailbox INTEGER NOT NULL,
  remote_mailbox INTEGER,
  flags INTEGER NOT NULL DEFAULT 0,
  read INTEGER NOT NULL DEFAULT 0,
  flagged INTEGER NOT NULL DEFAULT 0,
  deleted INTEGER NOT NULL DEFAULT 0,
  size INTEGER NOT NULL DEFAULT 0,
  conversation_id INTEGER NOT NULL DEFAULT 0,
  date_last_viewed INTEGER,
  list_id_hash INTEGER,
  unsubscribe_type INTEGER,
  searchable_message INTEGER,
  brand_indicator INTEGER,
  display_date INTEGER,
  flag_color INTEGER,
  is_urgent INTEGER NOT NULL DEFAULT 0,
  color TEXT,
  type INTEGER,
  fuzzy_ancestor INTEGER,
  automated_conversation INTEGER DEFAULT 0,
  root_status INTEGER DEFAULT -1
);
CREATE INDEX messages_date_received_index ON messages(date_received);
CREATE INDEX messages_mailbox_date_received_index ON messages(mailbox, date_received);

CREATE TABLE message_global_data (
  ROWID INTEGER PRIMARY KEY AUTOINCREMENT,
  message_id INTEGER,
  follow_up_start_date INTEGER,
  follow_up_end_date INTEGER,
  follow_up_jsonstringformodelevaluationforsuggestions TEXT,
  download_state INTEGER NOT NULL DEFAULT 0,
  read_later_date INTEGER,
  send_later_date INTEGER,
  validation_state INTEGER NOT NULL DEFAULT 0,
  model_category INTEGER,
  model_subcategory INTEGER,
  category_model_version INTEGER,
  category_is_temporary INTEGER,
  model_analytics TEXT,
  model_high_impact INTEGER NOT NULL DEFAULT 0,
  generated_summary INTEGER,
  urgent INTEGER
);

CREATE TABLE mailboxes (
  ROWID INTEGER PRIMARY KEY AUTOINCREMENT,
  url TEXT NOT NULL UNIQUE,
  total_count INTEGER NOT NULL DEFAULT 0,
  unread_count INTEGER NOT NULL DEFAULT 0,
  deleted_count INTEGER NOT NULL DEFAULT 0,
  unseen_count INTEGER NOT NULL DEFAULT 0,
  unread_count_adjusted_for_duplicates INTEGER NOT NULL DEFAULT 0,
  change_identifier TEXT,
  source INTEGER,
  alleged_change_identifier TEXT
);

CREATE TABLE subjects (
  ROWID INTEGER PRIMARY KEY,
  subject TEXT NOT NULL UNIQUE
);

CREATE TABLE addresses (
  ROWID INTEGER PRIMARY KEY,
  address TEXT NOT NULL,
  comment TEXT NOT NULL DEFAULT ''
);

CREATE TABLE recipients (
  ROWID INTEGER PRIMARY KEY,
  message INTEGER NOT NULL,
  address INTEGER NOT NULL,
  type INTEGER,
  position INTEGER
);
CREATE INDEX recipients_message_index ON recipients(message, position);

CREATE TABLE attachments (
  ROWID INTEGER PRIMARY KEY,
  message INTEGER NOT NULL,
  attachment_id TEXT,
  name TEXT
);

CREATE TABLE labels (
  message_id INTEGER NOT NULL,
  mailbox_id INTEGER NOT NULL,
  PRIMARY KEY (message_id, mailbox_id)
) WITHOUT ROWID;

-- Tables sully does not read.
CREATE TABLE summaries (
  ROWID INTEGER PRIMARY KEY,
  summary TEXT NOT NULL
);
CREATE TABLE properties (
  ROWID INTEGER PRIMARY KEY,
  key TEXT NOT NULL,
  value TEXT
);
