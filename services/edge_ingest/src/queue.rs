/*!
SQLite store-and-forward queue.

Schema
------
frames (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    device_id    TEXT    NOT NULL,
    seq          INTEGER NOT NULL,
    captured_ns  INTEGER NOT NULL,
    prev_hash    BLOB    NOT NULL,
    chain_hash   BLOB    NOT NULL,
    payload_hash BLOB    NOT NULL,
    signature    BLOB    NOT NULL,
    payload_type TEXT    NOT NULL,
    payload      BLOB    NOT NULL,
    forwarded    INTEGER NOT NULL DEFAULT 0,   -- 0=pending, 1=acked
    enqueued_at  INTEGER NOT NULL              -- unix ms
)

chain_state (
    device_id    TEXT PRIMARY KEY,
    last_seq     INTEGER NOT NULL,
    last_hash    BLOB    NOT NULL,
    entry_count  INTEGER NOT NULL
)

The queue is append-only.  Frames are marked forwarded=1 after the upstream
gRPC service returns a successful ACK, then periodically compacted.
*/

use rusqlite::{Connection, params};
use std::sync::Mutex;

/// A queued frame ready for forwarding.
#[derive(Debug, Clone)]
pub struct QueuedFrame {
    pub row_id:       i64,
    pub device_id:    String,
    pub seq:          u64,
    pub captured_ns:  i64,
    pub prev_hash:    Vec<u8>,
    pub chain_hash:   Vec<u8>,
    pub payload_hash: Vec<u8>,
    pub signature:    Vec<u8>,
    pub payload_type: String,
    pub payload:      Vec<u8>,
}

pub struct SqliteQueue {
    conn: Mutex<Connection>,
}

impl SqliteQueue {
    pub fn open(path: &str) -> anyhow::Result<Self> {
        let conn = Connection::open(path)?;
        // WAL mode for concurrent readers without blocking the writer
        conn.execute_batch("PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL;")?;
        conn.execute_batch(
            r#"
            CREATE TABLE IF NOT EXISTS frames (
                id           INTEGER PRIMARY KEY AUTOINCREMENT,
                device_id    TEXT    NOT NULL,
                seq          INTEGER NOT NULL,
                captured_ns  INTEGER NOT NULL,
                prev_hash    BLOB    NOT NULL,
                chain_hash   BLOB    NOT NULL,
                payload_hash BLOB    NOT NULL,
                signature    BLOB    NOT NULL,
                payload_type TEXT    NOT NULL,
                payload      BLOB    NOT NULL,
                forwarded    INTEGER NOT NULL DEFAULT 0,
                enqueued_at  INTEGER NOT NULL
            );
            CREATE INDEX IF NOT EXISTS idx_frames_pending
                ON frames(device_id, forwarded, seq);

            CREATE TABLE IF NOT EXISTS chain_state (
                device_id    TEXT PRIMARY KEY,
                last_seq     INTEGER NOT NULL,
                last_hash    BLOB    NOT NULL,
                entry_count  INTEGER NOT NULL
            );
            "#,
        )?;
        Ok(SqliteQueue { conn: Mutex::new(conn) })
    }

    /// Enqueue a signed frame.  Returns the new row_id.
    #[allow(clippy::too_many_arguments)]
    pub fn enqueue(
        &self,
        device_id:    &str,
        seq:          u64,
        captured_ns:  i64,
        prev_hash:    &[u8],
        chain_hash:   &[u8],
        payload_hash: &[u8],
        signature:    &[u8],
        payload_type: &str,
        payload:      &[u8],
    ) -> anyhow::Result<i64> {
        let now_ms = chrono::Utc::now().timestamp_millis();
        let conn = self.conn.lock().unwrap();
        conn.execute(
            r#"INSERT INTO frames
               (device_id, seq, captured_ns, prev_hash, chain_hash, payload_hash,
                signature, payload_type, payload, forwarded, enqueued_at)
               VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,0,?10)"#,
            params![
                device_id, seq as i64, captured_ns,
                prev_hash, chain_hash, payload_hash,
                signature, payload_type, payload, now_ms
            ],
        )?;
        Ok(conn.last_insert_rowid())
    }

    /// Persist chain state atomically with frame enqueue (called from processor).
    pub fn save_chain_state(&self, device_id: &str, last_seq: u64, last_hash: &[u8], entry_count: u64) -> anyhow::Result<()> {
        let conn = self.conn.lock().unwrap();
        conn.execute(
            r#"INSERT INTO chain_state (device_id, last_seq, last_hash, entry_count)
               VALUES (?1,?2,?3,?4)
               ON CONFLICT(device_id) DO UPDATE SET
                   last_seq=excluded.last_seq,
                   last_hash=excluded.last_hash,
                   entry_count=excluded.entry_count"#,
            params![device_id, last_seq as i64, last_hash, entry_count as i64],
        )?;
        Ok(())
    }

    /// Load persisted chain state on startup.
    pub fn load_chain_state(&self, device_id: &str) -> anyhow::Result<Option<(u64, Vec<u8>, u64)>> {
        let conn = self.conn.lock().unwrap();
        let mut stmt = conn.prepare(
            "SELECT last_seq, last_hash, entry_count FROM chain_state WHERE device_id = ?1",
        )?;
        let mut rows = stmt.query(params![device_id])?;
        if let Some(row) = rows.next()? {
            let seq: i64 = row.get(0)?;
            let hash: Vec<u8> = row.get(1)?;
            let count: i64 = row.get(2)?;
            Ok(Some((seq as u64, hash, count as u64)))
        } else {
            Ok(None)
        }
    }

    /// Fetch the next batch of pending (forwarded=0) frames in sequence order.
    pub fn pending_batch(&self, device_id: &str, limit: usize) -> anyhow::Result<Vec<QueuedFrame>> {
        let conn = self.conn.lock().unwrap();
        let mut stmt = conn.prepare(
            r#"SELECT id, device_id, seq, captured_ns, prev_hash, chain_hash,
                      payload_hash, signature, payload_type, payload
               FROM frames
               WHERE device_id = ?1 AND forwarded = 0
               ORDER BY seq ASC
               LIMIT ?2"#,
        )?;
        let rows = stmt.query_map(params![device_id, limit as i64], |row| {
            Ok(QueuedFrame {
                row_id:       row.get(0)?,
                device_id:    row.get(1)?,
                seq:          row.get::<_, i64>(2)? as u64,
                captured_ns:  row.get(3)?,
                prev_hash:    row.get(4)?,
                chain_hash:   row.get(5)?,
                payload_hash: row.get(6)?,
                signature:    row.get(7)?,
                payload_type: row.get(8)?,
                payload:      row.get(9)?,
            })
        })?;
        let mut frames = Vec::new();
        for r in rows {
            frames.push(r?);
        }
        Ok(frames)
    }

    /// Mark a batch of row_ids as forwarded=1 (upstream ACK received).
    pub fn mark_forwarded(&self, row_ids: &[i64]) -> anyhow::Result<()> {
        if row_ids.is_empty() {
            return Ok(());
        }
        let conn = self.conn.lock().unwrap();
        let placeholders: String = row_ids.iter().enumerate()
            .map(|(i, _)| format!("?{}", i + 1))
            .collect::<Vec<_>>()
            .join(",");
        let sql = format!("UPDATE frames SET forwarded=1 WHERE id IN ({})", placeholders);
        let mut stmt = conn.prepare(&sql)?;
        // Build params dynamically
        use rusqlite::ToSql;
        let params: Vec<&dyn ToSql> = row_ids.iter().map(|id| id as &dyn ToSql).collect();
        stmt.execute(params.as_slice())?;
        Ok(())
    }

    /// Return the count of pending frames.
    pub fn pending_count(&self, device_id: &str) -> anyhow::Result<u64> {
        let conn = self.conn.lock().unwrap();
        let count: i64 = conn.query_row(
            "SELECT COUNT(*) FROM frames WHERE device_id=?1 AND forwarded=0",
            params![device_id],
            |row| row.get(0),
        )?;
        Ok(count as u64)
    }

    /// Compact: delete rows that have been forwarded and are older than retention_ms.
    pub fn compact(&self, retention_ms: i64) -> anyhow::Result<u64> {
        let cutoff = chrono::Utc::now().timestamp_millis() - retention_ms;
        let conn = self.conn.lock().unwrap();
        let deleted = conn.execute(
            "DELETE FROM frames WHERE forwarded=1 AND enqueued_at < ?1",
            params![cutoff],
        )?;
        Ok(deleted as u64)
    }

    /// Probe writability: run "BEGIN IMMEDIATE; ROLLBACK" to verify the
    /// SQLite file is not locked or on a read-only filesystem.
    /// Called by the /readyz health endpoint.
    pub fn probe_write(&self) -> anyhow::Result<()> {
        let conn = self.conn.lock().unwrap();
        conn.execute_batch("BEGIN IMMEDIATE; ROLLBACK;")?;
        Ok(())
    }
}
