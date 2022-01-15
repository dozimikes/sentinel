/*!
Hash-chain state for the edge ingest service.

Each frame produces a chain link:
  H_n = SHA256(seq(8BE) || H_{n-1}(32) || capturedAt_ns(8BE) || payloadHash(32))

The chain state (last_seq, last_hash, entry_count) is persisted to the
SQLite queue database after every batch commit so it survives restarts.
*/

use sha2::{Digest, Sha256};
use crate::queue::SqliteQueue;

/// SHA-256 genesis hash seeded from the device ID.
fn genesis_hash(device_id: &str) -> [u8; 32] {
    let mut h = Sha256::new();
    h.update(b"SENTINEL-GENESIS:");
    h.update(device_id.as_bytes());
    h.finalize().into()
}

#[derive(Debug, Clone)]
pub struct ChainLink {
    pub seq:          u64,
    pub hash:         [u8; 32],
    pub prev_hash:    [u8; 32],
    pub captured_ns:  i64,
    pub payload_hash: [u8; 32],
}

pub struct HashChain {
    device_id:   String,
    last_seq:    u64,
    last_hash:   [u8; 32],
    entry_count: u64,
}

impl HashChain {
    /// Restore persisted chain state from the queue DB, or start fresh.
    pub async fn restore_or_new(device_id: &str, queue: &SqliteQueue) -> anyhow::Result<Self> {
        if let Some((seq, hash_bytes, count)) = queue.load_chain_state(device_id)? {
            let mut hash = [0u8; 32];
            let len = hash_bytes.len().min(32);
            hash[..len].copy_from_slice(&hash_bytes[..len]);
            Ok(HashChain { device_id: device_id.to_string(), last_seq: seq, last_hash: hash, entry_count: count })
        } else {
            Ok(HashChain {
                device_id:   device_id.to_string(),
                last_seq:    0,
                last_hash:   genesis_hash(device_id),
                entry_count: 0,
            })
        }
    }

    pub fn last_seq(&self) -> u64 { self.last_seq }
    pub fn last_hash(&self) -> &[u8; 32] { &self.last_hash }
    pub fn entry_count(&self) -> u64 { self.entry_count }

    /// Advance the chain by one frame and return the new link.
    pub fn advance(&mut self, captured_ns: i64, payload_hash: [u8; 32]) -> ChainLink {
        let next_seq = self.last_seq + 1;
        let prev_hash = self.last_hash;

        // H_n = SHA256(seq || prevHash || capturedAt_ns || payloadHash)
        let mut h = Sha256::new();
        h.update(&next_seq.to_be_bytes());
        h.update(&prev_hash);
        h.update(&captured_ns.to_be_bytes());
        h.update(&payload_hash);
        let next_hash: [u8; 32] = h.finalize().into();

        self.last_seq = next_seq;
        self.last_hash = next_hash;
        self.entry_count += 1;

        ChainLink { seq: next_seq, hash: next_hash, prev_hash, captured_ns, payload_hash }
    }
}
