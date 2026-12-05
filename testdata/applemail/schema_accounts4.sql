-- A made-up macOS "Accounts4.sqlite" for tests.
--
-- Table and column NAMES follow the queries in kenn-io/msgvault (internal/applemail/accounts.go,
-- MIT) and dayler/mailquery (src/mailquery/accounts.py, MIT). The real file is a Core Data store
-- with many more columns; only the ones sully reads are here. Declared TYPES are sully's guess.
-- No real account was used to make this file.

CREATE TABLE ZACCOUNTTYPE (
  Z_PK INTEGER PRIMARY KEY,
  ZACCOUNTTYPEDESCRIPTION TEXT,
  ZIDENTIFIER TEXT
);

CREATE TABLE ZACCOUNT (
  Z_PK INTEGER PRIMARY KEY,
  ZACCOUNTTYPE INTEGER,
  ZPARENTACCOUNT INTEGER,
  ZIDENTIFIER TEXT,
  ZUSERNAME TEXT,
  ZACCOUNTDESCRIPTION TEXT
);
