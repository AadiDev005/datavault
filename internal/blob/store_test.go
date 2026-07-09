package blob

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"strings"
	"testing"
)

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestStageComputeCommitOpen(t *testing.T) {
	s, err := NewStore(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	content := "hello distributed world"

	hash, size, err := s.StageComputingHash(strings.NewReader(content))
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	if hash != hashOf(content) {
		t.Fatalf("hash mismatch: got %s want %s", hash, hashOf(content))
	}
	if size != int64(len(content)) {
		t.Fatalf("size mismatch: got %d want %d", size, len(content))
	}

	// Staged, not yet committed.
	if !s.HasStaged(hash) || s.Has(hash) {
		t.Fatal("expected staged and not committed")
	}
	if err := s.Commit(hash); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if !s.Has(hash) {
		t.Fatal("expected committed after Commit")
	}

	rc, err := s.Open(hash)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Fatalf("content mismatch: got %q", string(got))
	}
}

func TestStageVerifyingRejectsMismatch(t *testing.T) {
	s, err := NewStore(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Claim a hash that does not match the bytes: must be rejected and stored.
	wrong := hashOf("something else entirely")
	if _, err := s.StageVerifying(wrong, strings.NewReader("actual bytes")); err == nil {
		t.Fatal("expected checksum mismatch error")
	}
	if s.HasStaged(wrong) {
		t.Fatal("mismatched blob must not be stored")
	}
}

func TestStageVerifyingAcceptsAndIsIdempotent(t *testing.T) {
	s, err := NewStore(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	content := "replicated blob"
	h := hashOf(content)

	if _, err := s.StageVerifying(h, strings.NewReader(content)); err != nil {
		t.Fatalf("verify stage: %v", err)
	}
	if !s.HasStaged(h) {
		t.Fatal("expected staged")
	}
	// Second call is a no-op success (content-addressed idempotency).
	if _, err := s.StageVerifying(h, strings.NewReader(content)); err != nil {
		t.Fatalf("idempotent stage: %v", err)
	}
}

func TestEncryptedAtRestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	s, err := NewStore(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	content := "secret payload that must not appear on disk in the clear"

	hash, _, err := s.StageComputingHash(strings.NewReader(content))
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	// Hash is over PLAINTEXT: identical to a plaintext store's hash.
	if hash != hashOf(content) {
		t.Fatalf("hash must be over plaintext: got %s want %s", hash, hashOf(content))
	}
	if err := s.Commit(hash); err != nil {
		t.Fatal(err)
	}

	// On-disk bytes must NOT contain the plaintext.
	onDisk, err := os.ReadFile(s.committedPath(hash))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(onDisk), content) {
		t.Fatal("plaintext found on disk — encryption at rest failed")
	}

	// Reading back through Open must decrypt to the original.
	rc, err := s.Open(hash)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Fatalf("decrypted mismatch: got %q", string(got))
	}
}

func TestCommitNoopWhenNotStaged(t *testing.T) {
	s, err := NewStore(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Committing a hash we don't hold must not error (a node outside the write
	// quorum simply has nothing to promote).
	if err := s.Commit(hashOf("absent")); err != nil {
		t.Fatalf("expected no-op, got %v", err)
	}
}
