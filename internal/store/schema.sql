-- sully's own index: metadata, embeddings and derived rows. Never body text, quoted replies,
-- attachment contents or snippets. Times are Unix seconds (UTC). Booleans are 0 or 1.

CREATE TABLE IF NOT EXISTS meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS account (
  id                 INTEGER PRIMARY KEY,
  provider           TEXT NOT NULL,              -- gmail | outlook | other
  email              TEXT NOT NULL COLLATE NOCASE,
  name               TEXT NOT NULL DEFAULT '',
  client             TEXT NOT NULL,              -- applemail | thunderbird
  client_account_ref TEXT NOT NULL,
  enabled            INTEGER NOT NULL DEFAULT 1, -- the person chose to use this account
  sync_cursor        TEXT NOT NULL DEFAULT '',   -- bridge cursor: everything before it is recorded
  UNIQUE (client, client_account_ref)
);

CREATE TABLE IF NOT EXISTS folder (
  id         INTEGER PRIMARY KEY,
  account_id INTEGER NOT NULL REFERENCES account(id) ON DELETE CASCADE,
  path       TEXT NOT NULL,                      -- "INBOX", "2026/12"
  client_ref TEXT NOT NULL DEFAULT '',
  role       TEXT NOT NULL DEFAULT 'other',      -- inbox|sent|drafts|trash|junk|archive|all|year_month|other
  UNIQUE (account_id, path)
);
CREATE INDEX IF NOT EXISTS folder_client_ref ON folder(account_id, client_ref);

CREATE TABLE IF NOT EXISTS thread (
  id                 INTEGER PRIMARY KEY,
  account_id         INTEGER NOT NULL REFERENCES account(id) ON DELETE CASCADE,
  provider_thread_id TEXT NOT NULL DEFAULT '',
  root_message_id    TEXT NOT NULL DEFAULT '',   -- Message-ID header of the first message
  subject_norm       TEXT NOT NULL DEFAULT '',   -- subject without Re:/Fwd:, lowercase
  first_at           INTEGER NOT NULL DEFAULT 0,
  last_at            INTEGER NOT NULL DEFAULT 0,
  message_count      INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS thread_provider ON thread(account_id, provider_thread_id) WHERE provider_thread_id <> '';
CREATE INDEX IF NOT EXISTS thread_root ON thread(account_id, root_message_id);
CREATE INDEX IF NOT EXISTS thread_subject ON thread(account_id, subject_norm) WHERE subject_norm <> '';

CREATE TABLE IF NOT EXISTS address (
  id           INTEGER PRIMARY KEY,
  email        TEXT NOT NULL UNIQUE COLLATE NOCASE,
  display_name TEXT NOT NULL DEFAULT '',
  domain       TEXT NOT NULL DEFAULT '',
  is_me        INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS address_domain ON address(domain);

CREATE TABLE IF NOT EXISTS message (
  id                    INTEGER PRIMARY KEY,
  account_id            INTEGER NOT NULL REFERENCES account(id) ON DELETE CASCADE,
  folder_id             INTEGER NOT NULL REFERENCES folder(id),
  client_ref            TEXT NOT NULL DEFAULT '',
  thread_id             INTEGER REFERENCES thread(id),
  message_id_hdr        TEXT NOT NULL,           -- without angle brackets; "noid:<client_ref>" when the mail has none
  provider_msg_id       TEXT NOT NULL DEFAULT '',
  in_reply_to           TEXT NOT NULL DEFAULT '',
  date_hdr              INTEGER NOT NULL DEFAULT 0,
  received_at           INTEGER NOT NULL DEFAULT 0,
  subject               TEXT NOT NULL DEFAULT '',
  from_address_id       INTEGER REFERENCES address(id),
  size_bytes            INTEGER NOT NULL DEFAULT 0,
  seen                  INTEGER NOT NULL DEFAULT 0,
  answered              INTEGER NOT NULL DEFAULT 0,
  flagged               INTEGER NOT NULL DEFAULT 0,
  list_id               TEXT NOT NULL DEFAULT '',
  list_unsubscribe      TEXT NOT NULL DEFAULT '',
  list_unsubscribe_post INTEGER NOT NULL DEFAULT 0,
  precedence            TEXT NOT NULL DEFAULT '',
  auto_submitted        TEXT NOT NULL DEFAULT '',
  attachment_count      INTEGER NOT NULL DEFAULT 0,
  web_link              TEXT NOT NULL DEFAULT '',
  client_link           TEXT NOT NULL DEFAULT '',
  first_seen_at         INTEGER NOT NULL DEFAULT 0, -- when sully first recorded it; the filing delay counts from here
  embedded_at           INTEGER NOT NULL DEFAULT 0,
  embed_model           TEXT NOT NULL DEFAULT '',
  extracted_at          INTEGER NOT NULL DEFAULT 0, -- purchase extraction ran (0 = not yet)
  listing_hash          TEXT NOT NULL DEFAULT '',   -- fingerprint of the listing last recorded; see listingHash
  UNIQUE (account_id, message_id_hdr)
);
CREATE INDEX IF NOT EXISTS message_folder ON message(folder_id, received_at);
CREATE INDEX IF NOT EXISTS message_thread ON message(thread_id, received_at);
CREATE INDEX IF NOT EXISTS message_from ON message(from_address_id, received_at);
CREATE INDEX IF NOT EXISTS message_received ON message(received_at);
CREATE INDEX IF NOT EXISTS message_client_ref ON message(account_id, client_ref);

CREATE TABLE IF NOT EXISTS message_recipient (
  message_id INTEGER NOT NULL REFERENCES message(id) ON DELETE CASCADE,
  address_id INTEGER NOT NULL REFERENCES address(id),
  role       TEXT NOT NULL,                      -- to|cc|bcc|reply_to|sender
  PRIMARY KEY (message_id, address_id, role)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS recipient_address ON message_recipient(address_id);

CREATE TABLE IF NOT EXISTS label (
  id         INTEGER PRIMARY KEY,
  account_id INTEGER NOT NULL REFERENCES account(id) ON DELETE CASCADE,
  name       TEXT NOT NULL,
  kind       TEXT NOT NULL DEFAULT 'gmail_label', -- gmail_label|outlook_category|folder
  UNIQUE (account_id, name, kind)
);

CREATE TABLE IF NOT EXISTS message_label (
  message_id INTEGER NOT NULL REFERENCES message(id) ON DELETE CASCADE,
  label_id   INTEGER NOT NULL REFERENCES label(id) ON DELETE CASCADE,
  PRIMARY KEY (message_id, label_id)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS attachment (
  id         INTEGER PRIMARY KEY,
  message_id INTEGER NOT NULL REFERENCES message(id) ON DELETE CASCADE,
  part       TEXT NOT NULL DEFAULT '',
  filename   TEXT NOT NULL DEFAULT '',
  mime_type  TEXT NOT NULL DEFAULT '',
  size_bytes INTEGER NOT NULL DEFAULT 0,
  is_inline  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS attachment_message ON attachment(message_id);

CREATE TABLE IF NOT EXISTS message_reference (
  message_id         INTEGER NOT NULL REFERENCES message(id) ON DELETE CASCADE,
  ref_message_id_hdr TEXT NOT NULL,
  kind               TEXT NOT NULL,              -- in_reply_to|references
  PRIMARY KEY (message_id, ref_message_id_hdr, kind)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS reference_hdr ON message_reference(ref_message_id_hdr);

-- Keyword search over metadata only. rowid = message.id. The store keeps it in step with message.
CREATE VIRTUAL TABLE IF NOT EXISTS message_fts USING fts5(
  subject, from_name, from_email, recipients, attachment_names, list_id,
  tokenize = 'unicode61 remove_diacritics 2'
);
-- Deleting a message removes its words from the search index at once, instead of leaving them behind
-- with a "deleted" marker until the next merge. `sully forget` relies on this.
INSERT INTO message_fts(message_fts, rank) VALUES ('secure-delete', 1);

CREATE TABLE IF NOT EXISTS embedding (
  message_id INTEGER PRIMARY KEY REFERENCES message(id) ON DELETE CASCADE,
  model      TEXT NOT NULL,
  dims       INTEGER NOT NULL,
  vector     BLOB NOT NULL,                      -- int8, one byte per dimension, of the L2-normalised vector
  norm       REAL NOT NULL,                      -- L2 norm of the int8 vector, for cosine similarity
  subject_only INTEGER NOT NULL DEFAULT 0        -- 1: made from the subject alone, the text was not on this computer
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS filing_log (
  id           INTEGER PRIMARY KEY,
  message_id   INTEGER NOT NULL REFERENCES message(id) ON DELETE CASCADE,
  from_folder  TEXT NOT NULL,                    -- folder path
  to_folder    TEXT NOT NULL,                    -- folder path
  requested_at INTEGER NOT NULL,
  confirmed_at INTEGER NOT NULL DEFAULT 0,
  undone_at    INTEGER NOT NULL DEFAULT 0,
  error        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS filing_message ON filing_log(message_id);
CREATE INDEX IF NOT EXISTS filing_requested ON filing_log(requested_at);

-- Mail the person took back out of a month folder, and that `sully forget` then deleted from this index.
-- One keyed hash (HMAC-SHA-256) of the account and the Message-ID per message, and nothing else: no
-- address, no subject, no date. It keeps sully from filing that mail a second time when it reads it anew.
CREATE TABLE IF NOT EXISTS held_back (
  mark BLOB PRIMARY KEY
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS brief (
  id           INTEGER PRIMARY KEY,
  recipe       TEXT NOT NULL DEFAULT '',         -- the recipe used, as JSON
  window_start INTEGER NOT NULL,
  window_end   INTEGER NOT NULL,
  engine       TEXT NOT NULL DEFAULT '',
  model        TEXT NOT NULL DEFAULT '',
  path         TEXT NOT NULL DEFAULT '',
  created_at   INTEGER NOT NULL,
  scheduled    INTEGER NOT NULL DEFAULT 0,       -- 1 = written on the schedule, 0 = asked for by hand
  rhythm       TEXT NOT NULL DEFAULT ''          -- '' = the main brief; weekly, monthly or yearly
);

-- Rebuilt nightly from message.
CREATE TABLE IF NOT EXISTS sender_stats (
  address_id      INTEGER PRIMARY KEY REFERENCES address(id) ON DELETE CASCADE,
  first_seen      INTEGER NOT NULL DEFAULT 0,
  last_seen       INTEGER NOT NULL DEFAULT 0,
  count           INTEGER NOT NULL DEFAULT 0,
  median_gap_days REAL NOT NULL DEFAULT 0,
  seen_count      INTEGER NOT NULL DEFAULT 0,    -- how many of them were opened
  bulk            INTEGER NOT NULL DEFAULT 0,    -- list mail or automated
  you_replied     INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;

-- One row per purchase, refund, subscription charge or booking found in a receipt-like mail.
-- Derived data, not a body. Never a card number, not even the last four digits.
CREATE TABLE IF NOT EXISTS purchase (
  id           INTEGER PRIMARY KEY,
  message_id   INTEGER NOT NULL REFERENCES message(id) ON DELETE CASCADE,
  kind         TEXT NOT NULL DEFAULT 'purchase', -- purchase|refund|subscription|booking
  occurred_at  INTEGER NOT NULL,
  merchant     TEXT NOT NULL DEFAULT '',
  amount_minor INTEGER NOT NULL DEFAULT 0,       -- in the currency's smallest unit (cents)
  currency     TEXT NOT NULL DEFAULT '',         -- ISO 4217
  category     TEXT NOT NULL DEFAULT 'Other',
  order_number TEXT NOT NULL DEFAULT '',
  description  TEXT NOT NULL DEFAULT '',
  dup_of       INTEGER REFERENCES purchase(id) ON DELETE SET NULL, -- same order seen in another mail
  model        TEXT NOT NULL DEFAULT '',
  extracted_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS purchase_when ON purchase(occurred_at);
CREATE INDEX IF NOT EXISTS purchase_message ON purchase(message_id);
