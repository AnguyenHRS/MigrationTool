package store

// Schema version 2 adds the structure of the original tool's data.db (analysed 2026-10-23), so the
// same questions can be asked of both databases, without its content (hard rule 2):
//   - Profile, Reservation, Allotment: views over jobs with the original column names;
//   - RawFile: one row per XML file a post read, with its SHA-256 instead of its content;
//   - HttpRequest: one row per OHIP call (each try), metadata only: no bodies, no query strings,
//     no headers; the problem text of a failed call is masked.
// jobs stays the source of truth (resume, waits, no blind retries).

// migrationV2 turns a version 1 store into version 2; it keeps every job and run.
const migrationV2 = `
ALTER TABLE jobs ADD COLUMN created_at TEXT NOT NULL DEFAULT '';
UPDATE jobs SET created_at = updated_at;
ALTER TABLE jobs ADD COLUMN dst_confirmation TEXT NOT NULL DEFAULT '';

CREATE TABLE RawFile (
	Id                   TEXT PRIMARY KEY,
	Filename             TEXT NOT NULL,
	Version              TEXT NOT NULL DEFAULT '',
	FileSize             INTEGER NOT NULL DEFAULT 0,
	LastWriteTime        TEXT NOT NULL DEFAULT '',
	ContentHash          TEXT NOT NULL,
	FileType             TEXT NOT NULL DEFAULT '',
	Operation            TEXT NOT NULL DEFAULT 'Create',
	FileProcessingStatus TEXT NOT NULL DEFAULT 'Pending',
	CreateDateTime       TEXT NOT NULL,
	UpdateDateTime       TEXT NOT NULL,
	UNIQUE (Filename, ContentHash)
);
CREATE INDEX RawFile_Filename ON RawFile (Filename);

CREATE TABLE HttpRequest (
	Id               TEXT PRIMARY KEY,
	RunId            TEXT NOT NULL DEFAULT '',
	ProfileSrcId     TEXT,
	ReservationSrcId TEXT,
	BlockSrcId       TEXT,
	Step             TEXT NOT NULL DEFAULT '',
	CreateDateTime   TEXT NOT NULL,
	RequestMethod    TEXT NOT NULL,
	EndPoint         TEXT NOT NULL,
	HttpResponseCode INTEGER NOT NULL DEFAULT 0,
	DurationMs       INTEGER NOT NULL DEFAULT 0,
	StateDescription TEXT NOT NULL DEFAULT ''
);
CREATE INDEX HttpRequest_Profile ON HttpRequest (ProfileSrcId);
CREATE INDEX HttpRequest_Reservation ON HttpRequest (ReservationSrcId);
CREATE INDEX HttpRequest_Block ON HttpRequest (BlockSrcId);
CREATE INDEX HttpRequest_Run ON HttpRequest (RunId);
` + entityViews

// laterSteps is the worst status of a record's steps after the create (NULL when it has none):
// Failed, then Unknown, Waiting, Pending; Success when all are done.
const laterSteps = `(SELECT CASE WHEN COUNT(*) = 0 THEN NULL
		WHEN SUM(u.status = 'failed') > 0 THEN 'Failed'
		WHEN SUM(u.status = 'inflight') > 0 THEN 'Unknown'
		WHEN SUM(u.status = 'waiting') > 0 THEN 'Waiting'
		WHEN SUM(u.status = 'pending') > 0 THEN 'Pending'
		ELSE 'Success' END
	FROM jobs u WHERE u.entity = j.entity AND u.src_id = j.src_id AND u.step <> 'create')`

const entityColumns = `j.src_id AS SrcId,
	CASE WHEN j.status = 'done' THEN j.dst_id END AS DstId,
	j.created_at AS CreateDateTime,
	(SELECT MAX(u.updated_at) FROM jobs u WHERE u.entity = j.entity AND u.src_id = j.src_id) AS UpdateDateTime,
	` + `CASE j.status WHEN 'done' THEN 'Success' WHEN 'failed' THEN 'Failed' WHEN 'pending' THEN 'Pending'
		WHEN 'waiting' THEN 'Waiting' ELSE 'Unknown' END AS CreateStatus,
	` + laterSteps + ` AS UpdateStatus,
	(SELECT r.Id FROM RawFile r WHERE r.Filename = j.file AND r.ContentHash = j.file_hash) AS RawFileId`

const entityViews = `
CREATE VIEW Profile AS SELECT ` + entityColumns + `
	FROM jobs j WHERE j.entity = 'profile' AND j.step = 'create';
CREATE VIEW Allotment AS SELECT ` + entityColumns + `
	FROM jobs j WHERE j.entity = 'block' AND j.step = 'create';
` + reservationView

// reservationView: the share columns as the original tool fills them (phase 18a, decisions.md
// 2026-11-17), 1 or NULL, never 0.
const reservationView = `CREATE VIEW Reservation AS ` + reservationSelect + `;
`

// reservationSelect is also read directly by LegacyRows, so a read-only store of an older
// version exports the current flags without an upgrade (withShareLegs).
//   - IsShared: every leg of a V5 share (share_legs), combined or not.
//   - HasRateAmountShare: the leg that carries a rate amount.
//   - CompleteCombineShare: a joining leg whose combineShare job is done; a main leg once every
//     leg it names that has a combine job is done into it (at least one). A job put back to
//     pending after a share break no longer counts, nor a leg V5 no longer shares.
//
// SrcCombineShares is not a column of the original tool: the leg's V5 partners, for its
// CombineShares rows.
const reservationSelect = `SELECT ` + entityColumns + `,
	NULLIF(j.dst_confirmation, '') AS DstConfirmationId,
	CASE WHEN l.src_id IS NOT NULL THEN 1 END AS IsShared,
	CASE WHEN l.src_id IS NOT NULL AND (
		EXISTS (SELECT 1 FROM jobs s WHERE s.entity = 'reservation' AND s.step = 'combineShare'
			AND s.src_id = j.src_id AND s.status = 'done' AND s.dst_id <> '')
		OR (j.status = 'done' AND j.dst_id <> ''
			AND EXISTS (SELECT 1 FROM jobs s WHERE s.entity = 'reservation' AND s.step = 'combineShare'
				AND s.status = 'done' AND s.dst_id = j.dst_id)
			AND NOT EXISTS (SELECT 1 FROM jobs s WHERE s.entity = 'reservation' AND s.step = 'combineShare'
				AND instr(',' || l.partners || ',', ',' || s.src_id || ',') > 0
				AND NOT (s.status = 'done' AND s.dst_id = j.dst_id)))) THEN 1 END AS CompleteCombineShare,
	CASE WHEN l.rated THEN 1 END AS HasRateAmountShare,
	l.partners AS SrcCombineShares
	FROM jobs j LEFT JOIN share_legs l ON l.src_id = j.src_id
	WHERE j.entity = 'reservation' AND j.step = 'create'`

// migrationV4 marked the main leg of a share as shared too (phase 18a); version 10 replaced the
// view again (migrationV10).
const migrationV4 = `DROP VIEW Reservation;
` + reservationView

// migrationV3 adds the Stay view: V5 stay history posted as stay records (phase 12). The
// original tool had no stays.
const migrationV3 = `
CREATE VIEW Stay AS SELECT ` + entityColumns + `
	FROM jobs j WHERE j.entity = 'stay' AND j.step = 'create';
`
