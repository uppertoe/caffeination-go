-- The schema the Python app (uppertoe/caffeination) creates, exactly, so the
-- Go app opens a production database in place and changes nothing in it.
-- Every statement is IF NOT EXISTS for that reason. Once this file has run
-- anywhere, never edit it: add 0002_<what>.sql instead.
--
-- Times are SQLAlchemy's naive UTC text ("2006-01-02 15:04:05.000000") and
-- booleans are 0 and 1, as Python writes them (see store/times.go).

CREATE TABLE IF NOT EXISTS user (
	id VARCHAR NOT NULL,
	display_name VARCHAR,
	created_at DATETIME NOT NULL,
	created_by VARCHAR,
	one_off BOOLEAN NOT NULL,
	last_active_at DATETIME,
	PRIMARY KEY (id),
	FOREIGN KEY(created_by) REFERENCES user (id)
);

CREATE TABLE IF NOT EXISTS placename (
	"key" VARCHAR NOT NULL,
	name VARCHAR NOT NULL,
	uses INTEGER NOT NULL,
	last_used_at DATETIME NOT NULL,
	PRIMARY KEY ("key")
);

CREATE TABLE IF NOT EXISTS round (
	id INTEGER NOT NULL,
	placed_at DATETIME NOT NULL,
	drink_count INTEGER NOT NULL,
	owner_id VARCHAR,
	PRIMARY KEY (id)
);

CREATE TABLE IF NOT EXISTS drinkchange (
	id INTEGER NOT NULL,
	user_id VARCHAR NOT NULL,
	changed_at DATETIME NOT NULL,
	changed_by VARCHAR,
	base_id VARCHAR NOT NULL,
	"temp" VARCHAR NOT NULL,
	size VARCHAR,
	milk VARCHAR,
	strength VARCHAR NOT NULL,
	sweetener VARCHAR NOT NULL,
	length VARCHAR,
	shots INTEGER,
	own_cup BOOLEAN NOT NULL,
	drink_name VARCHAR,
	PRIMARY KEY (id)
);
CREATE INDEX IF NOT EXISTS ix_drinkchange_user_id ON drinkchange (user_id);

CREATE TABLE IF NOT EXISTS saveddrink (
	user_id VARCHAR NOT NULL,
	base_id VARCHAR NOT NULL,
	"temp" VARCHAR NOT NULL,
	size VARCHAR,
	milk VARCHAR,
	strength VARCHAR NOT NULL,
	sweetener VARCHAR NOT NULL,
	length VARCHAR,
	shots INTEGER,
	own_cup BOOLEAN NOT NULL,
	notes VARCHAR,
	drink_name VARCHAR,
	updated_at DATETIME NOT NULL,
	PRIMARY KEY (user_id),
	FOREIGN KEY(user_id) REFERENCES user (id)
);

CREATE TABLE IF NOT EXISTS grouporder (
	id INTEGER NOT NULL,
	owner_id VARCHAR NOT NULL,
	kind VARCHAR NOT NULL,
	status VARCHAR NOT NULL,
	owner_excluded_at DATETIME,
	created_at DATETIME NOT NULL,
	closed_at DATETIME,
	code VARCHAR,
	previous_code VARCHAR,
	joins_close_at DATETIME,
	max_drinks INTEGER NOT NULL,
	name VARCHAR,
	location VARCHAR,
	status_message VARCHAR,
	status_at DATETIME,
	PRIMARY KEY (id),
	FOREIGN KEY(owner_id) REFERENCES user (id)
);

CREATE TABLE IF NOT EXISTS rounddrink (
	id INTEGER NOT NULL,
	round_id INTEGER NOT NULL,
	user_id VARCHAR,
	base_id VARCHAR NOT NULL,
	"temp" VARCHAR NOT NULL,
	size VARCHAR,
	milk VARCHAR,
	strength VARCHAR NOT NULL,
	sweetener VARCHAR NOT NULL,
	length VARCHAR,
	shots INTEGER,
	own_cup BOOLEAN NOT NULL,
	has_notes BOOLEAN NOT NULL,
	guest BOOLEAN NOT NULL,
	PRIMARY KEY (id),
	FOREIGN KEY(round_id) REFERENCES round (id)
);
CREATE INDEX IF NOT EXISTS ix_rounddrink_round_id ON rounddrink (round_id);

CREATE TABLE IF NOT EXISTS orderitem (
	order_id INTEGER NOT NULL,
	target_user_id VARCHAR NOT NULL,
	added_at DATETIME NOT NULL,
	location VARCHAR,
	joined_by VARCHAR,
	base_id VARCHAR,
	"temp" VARCHAR,
	size VARCHAR,
	milk VARCHAR,
	strength VARCHAR,
	sweetener VARCHAR,
	length VARCHAR,
	shots INTEGER,
	own_cup BOOLEAN,
	notes VARCHAR,
	drink_name VARCHAR,
	drink_fixed BOOLEAN NOT NULL,
	PRIMARY KEY (order_id, target_user_id),
	FOREIGN KEY(order_id) REFERENCES grouporder (id),
	FOREIGN KEY(target_user_id) REFERENCES user (id)
);

CREATE INDEX IF NOT EXISTS ix_user_roster ON user (one_off, display_name);
CREATE INDEX IF NOT EXISTS ix_user_created_by ON user (created_by);
CREATE INDEX IF NOT EXISTS ix_orderitem_target ON orderitem (target_user_id);
CREATE INDEX IF NOT EXISTS ix_rounddrink_user ON rounddrink (user_id);
CREATE INDEX IF NOT EXISTS ix_grouporder_owner ON grouporder (owner_id, status);
CREATE UNIQUE INDEX IF NOT EXISTS ix_grouporder_one_live_everyday ON grouporder (owner_id) WHERE kind = 'everyday' AND status IN ('open', 'ordered', 'on_the_way');
CREATE UNIQUE INDEX IF NOT EXISTS ix_grouporder_live_code ON grouporder (code) WHERE code IS NOT NULL AND status IN ('open', 'ordered', 'on_the_way');
