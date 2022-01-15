package storage

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// RecordingMeta holds metadata for a single recording file.
type RecordingMeta struct {
	CameraID  string
	FilePath  string
	StartedAt time.Time
	EndedAt   time.Time
	SizeBytes int64
}

// recordingWriter holds an open file and its own mutex so WriteFrame can
// operate concurrently with bookkeeping under the store-level lock without
// a TOCTOU window.
type recordingWriter struct {
	mu      sync.Mutex // protects file writes and the written counter
	meta    RecordingMeta
	file    *os.File
	written int64
}

// RecordingStore manages on-disk recording files and their metadata.
type RecordingStore struct {
	baseDir   string
	maxDiskGB int
	db        *DB
	log       *zap.Logger

	mu      sync.Mutex
	writers map[string]*recordingWriter // key: camera ID
}

// NewRecordingStore creates a RecordingStore, creating baseDir if absent.
func NewRecordingStore(baseDir string, maxDiskGB int, db *DB) (*RecordingStore, error) {
	if err := os.MkdirAll(baseDir, 0750); err != nil {
		return nil, fmt.Errorf("recordings: create base dir %s: %w", baseDir, err)
	}
	return &RecordingStore{
		baseDir:   baseDir,
		maxDiskGB: maxDiskGB,
		db:        db,
		log:       utils.Named("storage.recordings"),
		writers:   make(map[string]*recordingWriter),
	}, nil
}

// StartRecording opens a new recording file for the given camera.
func (r *RecordingStore) StartRecording(cameraID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.writers[cameraID]; exists {
		return fmt.Errorf("recordings: camera %s already recording", cameraID)
	}

	dir := filepath.Join(r.baseDir, cameraID)
	if err := os.MkdirAll(dir, 0750); err != nil {
		return fmt.Errorf("recordings: mkdir %s: %w", dir, err)
	}

	ts := time.Now().UTC()
	path := filepath.Join(dir, fmt.Sprintf("%s.h264", ts.Format("20060102_150405")))

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0640)
	if err != nil {
		return fmt.Errorf("recordings: create file %s: %w", path, err)
	}

	r.writers[cameraID] = &recordingWriter{
		meta: RecordingMeta{
			CameraID:  cameraID,
			FilePath:  path,
			StartedAt: ts,
		},
		file: f,
	}
	r.log.Info("recording started",
		zap.String("camera_id", cameraID),
		zap.String("path", path),
	)
	return nil
}

// WriteFrame appends Annex-B H.264 data to the active recording for cameraID.
//
// Locking: the store-level mu is held only to look up the writer pointer.
// The actual file write is performed under the writer's own mu, which
// eliminates the TOCTOU window where StopRecording could close the file
// between the lookup and the write.
func (r *RecordingStore) WriteFrame(cameraID string, annexB []byte) error {
	r.mu.Lock()
	w, ok := r.writers[cameraID]
	r.mu.Unlock()

	if !ok {
		return fmt.Errorf("recordings: no active recording for camera %s", cameraID)
	}

	// Hold the writer's mutex for the entire write+counter-update.
	w.mu.Lock()
	defer w.mu.Unlock()

	// Guard against a concurrent StopRecording that already closed the file.
	if w.file == nil {
		return fmt.Errorf("recordings: writer for camera %s already closed", cameraID)
	}

	n, err := w.file.Write(annexB)
	if err != nil {
		return fmt.Errorf("recordings: write frame: %w", err)
	}
	w.written += int64(n)
	return nil
}

// StopRecording closes the active recording and persists metadata to the DB.
func (r *RecordingStore) StopRecording(ctx context.Context, cameraID string) (*RecordingMeta, error) {
	// Remove from map under store lock so no new WriteFrame calls can arrive.
	r.mu.Lock()
	w, ok := r.writers[cameraID]
	if ok {
		delete(r.writers, cameraID)
	}
	r.mu.Unlock()

	if !ok {
		return nil, fmt.Errorf("recordings: no active recording for camera %s", cameraID)
	}

	// Acquire writer lock to safely close the file after any in-flight write.
	w.mu.Lock()
	if w.file != nil {
		_ = w.file.Sync()
		_ = w.file.Close()
		w.file = nil
	}
	written := w.written
	w.mu.Unlock()

	w.meta.EndedAt = time.Now().UTC()
	w.meta.SizeBytes = written

	if r.db != nil {
		const q = `INSERT INTO recordings (camera_id, file_path, started_at, ended_at, size_bytes)
		           VALUES ($1, $2, $3, $4, $5)`
		if _, err := r.db.db.ExecContext(ctx, q,
			w.meta.CameraID, w.meta.FilePath, w.meta.StartedAt, w.meta.EndedAt, w.meta.SizeBytes,
		); err != nil {
			r.log.Warn("recordings: db insert failed", zap.Error(err))
		}
	}

	r.log.Info("recording stopped",
		zap.String("camera_id", cameraID),
		zap.String("path", w.meta.FilePath),
		zap.Int64("bytes", written),
	)

	go r.enforceGlobalQuota()
	return &w.meta, nil
}

// ListRecordings returns all recording files for a camera, newest first.
func (r *RecordingStore) ListRecordings(cameraID string) ([]RecordingMeta, error) {
	dir := filepath.Join(r.baseDir, cameraID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var metas []RecordingMeta
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".h264") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		metas = append(metas, RecordingMeta{
			CameraID:  cameraID,
			FilePath:  filepath.Join(dir, e.Name()),
			SizeBytes: info.Size(),
		})
	}
	sort.Slice(metas, func(i, j int) bool {
		return metas[i].FilePath > metas[j].FilePath
	})
	return metas, nil
}

// OpenRecording returns a read-only io.ReadCloser for the recording at path.
// Returns an error if the path escapes the base directory.
func (r *RecordingStore) OpenRecording(path string) (io.ReadCloser, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	baseAbs, err := filepath.Abs(r.baseDir)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(abs, baseAbs+string(os.PathSeparator)) {
		return nil, fmt.Errorf("recordings: path %q escapes base dir", path)
	}
	return os.Open(abs)
}

// ---------------------------------------------------------------------------
// Quota enforcement — global across all cameras
// ---------------------------------------------------------------------------

// enforceGlobalQuota walks the entire recordings directory and removes the
// oldest files across ALL cameras until total disk usage is within maxDiskGB.
// This replaces the previous per-camera quota which could allow aggregate
// over-use on large fleets.
func (r *RecordingStore) enforceGlobalQuota() {
	type fileEntry struct {
		path string
		size int64
		name string // used for sort (filename encodes timestamp)
	}

	var files []fileEntry
	var totalBytes int64

	_ = filepath.WalkDir(r.baseDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".h264") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		files = append(files, fileEntry{path: path, size: info.Size(), name: d.Name()})
		totalBytes += info.Size()
		return nil
	})

	maxBytes := int64(r.maxDiskGB) * 1024 * 1024 * 1024
	if totalBytes <= maxBytes {
		return
	}

	// Sort oldest first (filenames start with timestamp "20060102_150405").
	sort.Slice(files, func(i, j int) bool {
		return files[i].name < files[j].name
	})

	for _, f := range files {
		if totalBytes <= maxBytes {
			break
		}
		if err := os.Remove(f.path); err != nil {
			r.log.Warn("quota: remove failed", zap.String("path", f.path), zap.Error(err))
			continue
		}
		r.log.Info("quota: removed old recording",
			zap.String("path", f.path),
			zap.Int64("freed_bytes", f.size),
		)
		totalBytes -= f.size
	}
}
