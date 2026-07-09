package fsm

import (
	"encoding/json"
	"testing"

	"github.com/hashicorp/raft"
)

func apply(t *testing.T, s *Store, cmd Command) interface{} {
	t.Helper()
	data, err := json.Marshal(cmd)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return s.Apply(&raft.Log{Data: data})
}

func TestApplyPutAndGet(t *testing.T) {
	s := New(nil)
	apply(t, s, Command{Op: OpPut, Meta: FileMeta{Key: "a.txt", Hash: "h1", Size: 10}})

	got, ok := s.Get("a.txt")
	if !ok {
		t.Fatal("expected key to exist")
	}
	if got.Hash != "h1" || got.Size != 10 || got.Version != 1 {
		t.Fatalf("unexpected meta: %+v", got)
	}
}

func TestVersionBumpsOnRewrite(t *testing.T) {
	s := New(nil)
	apply(t, s, Command{Op: OpPut, Meta: FileMeta{Key: "a.txt", Hash: "h1"}})
	apply(t, s, Command{Op: OpPut, Meta: FileMeta{Key: "a.txt", Hash: "h2"}})

	got, _ := s.Get("a.txt")
	if got.Version != 2 || got.Hash != "h2" {
		t.Fatalf("expected version 2 with h2, got %+v", got)
	}
}

func TestDeleteTombstones(t *testing.T) {
	s := New(nil)
	apply(t, s, Command{Op: OpPut, Meta: FileMeta{Key: "a.txt", Hash: "h1"}})
	apply(t, s, Command{Op: OpDelete, Key: "a.txt"})

	if _, ok := s.Get("a.txt"); ok {
		t.Fatal("deleted key should not be visible via Get")
	}
	if len(s.List()) != 0 {
		t.Fatal("deleted key should not appear in List")
	}
}

// A snapshot followed by a restore must reproduce identical state — this is
// what lets a node recover without replaying the whole log.
func TestSnapshotRestoreRoundTrip(t *testing.T) {
	s := New(nil)
	apply(t, s, Command{Op: OpPut, Meta: FileMeta{Key: "a.txt", Hash: "h1"}})
	apply(t, s, Command{Op: OpPut, Meta: FileMeta{Key: "b.txt", Hash: "h2"}})

	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	sink := newFakeSink()
	if err := snap.Persist(sink); err != nil {
		t.Fatalf("persist: %v", err)
	}

	restored := New(nil)
	if err := restored.Restore(sink.readCloser()); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if len(restored.List()) != 2 {
		t.Fatalf("expected 2 records after restore, got %d", len(restored.List()))
	}
	if m, ok := restored.Get("b.txt"); !ok || m.Hash != "h2" {
		t.Fatalf("restored state mismatch: %+v", m)
	}
}
