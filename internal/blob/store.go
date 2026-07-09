// Package blob implements content-addressed local blob storage with a
// stage/commit lifecycle, as specified in DESIGN.md.
//
// A blob's identity is the SHA-256 of its *plaintext* content, which makes
// every transfer, retry, and duplicate upload idempotent — and keeps dedup
// working regardless of per-node encryption. Blobs are written to a staging
// area first (not visible), fsync'd and checksum-verified before a node
// acknowledges durability, and only promoted to the committed area once the
// corresponding metadata entry is committed through Raft.
//
// When a cluster key is configured, blobs are encrypted at rest with
// AES-256-CTR (random IV per blob). This provides confidentiality on disk;
// integrity is provided by the content-hash verification performed on
// replication and repair. Blobs travel between nodes as plaintext (put them
// behind TLS on an untrusted network).
package blob

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// ErrNotFound is returned when a blob is present in neither area.
var ErrNotFound = errors.New("blob not found")

// Store is a node's local blob storage rooted at a directory.
type Store struct {
	stagingDir   string
	committedDir string
	key          []byte // AES-256 key, or nil for plaintext-at-rest
}

// StagedEntry describes a staged blob and when it was written.
type StagedEntry struct {
	Hash    string
	ModTime time.Time
}

// NewStore creates the staging and committed directories under root. If key is
// non-nil it must be 32 bytes (AES-256) and blobs are encrypted at rest.
func NewStore(root string, key []byte) (*Store, error) {
	if key != nil && len(key) != 32 {
		return nil, fmt.Errorf("encryption key must be 32 bytes, got %d", len(key))
	}
	s := &Store{
		stagingDir:   filepath.Join(root, "staging"),
		committedDir: filepath.Join(root, "committed"),
		key:          key,
	}
	for _, d := range []string{s.stagingDir, s.committedDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) committedPath(hash string) string {
	return filepath.Join(s.committedDir, hash[:2], hash)
}

func (s *Store) stagingPath(hash string) string {
	return filepath.Join(s.stagingDir, hash)
}

// StageComputingHash reads r, computes its SHA-256, and writes it durably to
// the staging area. Used by the leader on upload: the leader does not trust a
// client-supplied hash, it derives it. Returns the plaintext hash and size.
func (s *Store) StageComputingHash(r io.Reader) (hash string, size int64, err error) {
	return s.stage(r, "")
}

// StageVerifying reads r into staging and requires its SHA-256 to equal
// expected. Used by a follower receiving a replicated blob: on mismatch it
// stores nothing and returns an error. A successful return is the durable ACK.
// Idempotent (content-addressed).
func (s *Store) StageVerifying(expected string, r io.Reader) (size int64, err error) {
	if s.Has(expected) || s.HasStaged(expected) {
		return s.Size(expected), nil
	}
	_, size, err = s.stage(r, expected)
	return size, err
}

// stage streams r to a temp file (encrypting if a key is set) while hashing the
// plaintext, fsyncs it, and atomically renames it to staging/<hash>.
func (s *Store) stage(r io.Reader, expected string) (string, int64, error) {
	tmp, err := os.CreateTemp(s.stagingDir, "tmp-*")
	if err != nil {
		return "", 0, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op once renamed away

	var dst io.Writer = tmp
	if s.key != nil {
		iv := make([]byte, aes.BlockSize)
		if _, err := rand.Read(iv); err != nil {
			tmp.Close()
			return "", 0, err
		}
		if _, err := tmp.Write(iv); err != nil { // IV prefix, stored in the clear
			tmp.Close()
			return "", 0, err
		}
		block, err := aes.NewCipher(s.key)
		if err != nil {
			tmp.Close()
			return "", 0, err
		}
		dst = &cipher.StreamWriter{S: cipher.NewCTR(block, iv), W: tmp}
	}

	// Hash the plaintext, write ciphertext (or plaintext) to disk, in one pass.
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(h, dst), r)
	if err != nil {
		tmp.Close()
		return "", 0, err
	}
	// fsync: durability MUST precede the ACK (see DESIGN.md).
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return "", 0, err
	}
	if err := tmp.Close(); err != nil {
		return "", 0, err
	}

	hash := hex.EncodeToString(h.Sum(nil))
	if expected != "" && hash != expected {
		return "", 0, fmt.Errorf("blob checksum mismatch: got %s want %s", hash, expected)
	}
	if err := os.Rename(tmpName, s.stagingPath(hash)); err != nil {
		return "", 0, err
	}
	return hash, n, syncDir(s.stagingDir)
}

// Commit promotes a staged blob to committed. Idempotent; a no-op if the blob
// isn't staged locally (this node wasn't in the write quorum — Replica Repair
// will fetch it later).
func (s *Store) Commit(hash string) error {
	if hash == "" || s.Has(hash) {
		return nil
	}
	staged := s.stagingPath(hash)
	if _, err := os.Stat(staged); err != nil {
		return nil
	}
	dst := s.committedPath(hash)
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	if err := os.Rename(staged, dst); err != nil {
		return err
	}
	return syncDir(filepath.Dir(dst))
}

// Has reports whether the blob is committed locally.
func (s *Store) Has(hash string) bool {
	if hash == "" {
		return false
	}
	_, err := os.Stat(s.committedPath(hash))
	return err == nil
}

// HasStaged reports whether the blob is staged locally.
func (s *Store) HasStaged(hash string) bool {
	if hash == "" {
		return false
	}
	_, err := os.Stat(s.stagingPath(hash))
	return err == nil
}

// Size returns the on-disk size of the blob from whichever area holds it.
func (s *Store) Size(hash string) int64 {
	if fi, err := os.Stat(s.committedPath(hash)); err == nil {
		return fi.Size()
	}
	if fi, err := os.Stat(s.stagingPath(hash)); err == nil {
		return fi.Size()
	}
	return 0
}

// Open returns a reader for the blob (decrypting if a key is set), preferring
// the committed copy.
func (s *Store) Open(hash string) (io.ReadCloser, error) {
	for _, p := range []string{s.committedPath(hash), s.stagingPath(hash)} {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		if s.key == nil {
			return f, nil
		}
		iv := make([]byte, aes.BlockSize)
		if _, err := io.ReadFull(f, iv); err != nil {
			f.Close()
			return nil, err
		}
		block, err := aes.NewCipher(s.key)
		if err != nil {
			f.Close()
			return nil, err
		}
		return &decReadCloser{
			r: cipher.StreamReader{S: cipher.NewCTR(block, iv), R: f},
			c: f,
		}, nil
	}
	return nil, ErrNotFound
}

// ListStaged returns staged blobs with their modification times (for GC).
func (s *Store) ListStaged() ([]StagedEntry, error) {
	entries, err := os.ReadDir(s.stagingDir)
	if err != nil {
		return nil, err
	}
	var out []StagedEntry
	for _, e := range entries {
		if e.IsDir() || len(e.Name()) != 64 { // skip tmp-* and dirs; hashes are 64 hex chars
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, StagedEntry{Hash: e.Name(), ModTime: info.ModTime()})
	}
	return out, nil
}

// ListCommitted returns the hashes of all committed blobs.
func (s *Store) ListCommitted() ([]string, error) {
	var out []string
	shards, err := os.ReadDir(s.committedDir)
	if err != nil {
		return nil, err
	}
	for _, shard := range shards {
		if !shard.IsDir() {
			continue
		}
		blobs, err := os.ReadDir(filepath.Join(s.committedDir, shard.Name()))
		if err != nil {
			continue
		}
		for _, b := range blobs {
			if len(b.Name()) == 64 {
				out = append(out, b.Name())
			}
		}
	}
	return out, nil
}

// RemoveStaged deletes a staged blob (GC of orphans).
func (s *Store) RemoveStaged(hash string) error {
	err := os.Remove(s.stagingPath(hash))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// RemoveCommitted deletes a committed blob (GC of unreferenced content).
func (s *Store) RemoveCommitted(hash string) error {
	err := os.Remove(s.committedPath(hash))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// decReadCloser pairs a decrypting stream reader with the file to close.
type decReadCloser struct {
	r cipher.StreamReader
	c io.Closer
}

func (d *decReadCloser) Read(p []byte) (int, error) { return d.r.Read(p) }
func (d *decReadCloser) Close() error               { return d.c.Close() }

// syncDir fsyncs a directory so a rename into it is durable.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
