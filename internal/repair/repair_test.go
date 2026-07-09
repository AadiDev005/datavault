package repair

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/adityatiwari/datavault/internal/blob"
	"github.com/adityatiwari/datavault/internal/fsm"
)

type fakeCluster struct {
	self  string
	peers map[string]string
	files []fsm.FileMeta
}

func (f *fakeCluster) SelfID() string                    { return f.self }
func (f *fakeCluster) Peers() map[string]string          { return f.peers }
func (f *fakeCluster) PeerHTTP(id string) (string, bool) { a, ok := f.peers[id]; return a, ok }
func (f *fakeCluster) Files() []fsm.FileMeta             { return f.files }
func (f *fakeCluster) AllHashesInUse() map[string]bool {
	m := map[string]bool{}
	for _, x := range f.files {
		if x.Hash != "" && !x.Deleted {
			m[x.Hash] = true
		}
	}
	return m
}

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func newStore(t *testing.T) *blob.Store {
	t.Helper()
	s, err := blob.NewStore(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A node missing a committed blob heals it by pulling from a peer.
func TestHealFetchesFromPeer(t *testing.T) {
	content := "peer-served blob content"
	h := hashOf(content)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/blobs/"+h {
			w.Write([]byte(content))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	peerAddr := strings.TrimPrefix(srv.URL, "http://")

	store := newStore(t)
	fc := &fakeCluster{
		self:  "self",
		peers: map[string]string{"peer1": peerAddr},
		files: []fsm.FileMeta{{Key: "f", Hash: h, Replicas: []string{"peer1"}}},
	}
	r := New(fc, store, time.Hour, time.Minute)

	if store.Has(h) {
		t.Fatal("precondition: store should not have blob")
	}
	if healed := r.heal(); healed != 1 {
		t.Fatalf("expected 1 healed, got %d", healed)
	}
	if !store.Has(h) {
		t.Fatal("blob should be committed locally after heal")
	}
}

// A referenced staged blob is promoted; an unreferenced expired one is GC'd.
func TestGCPromotesReferencedAndRemovesOrphans(t *testing.T) {
	store := newStore(t)
	referenced := "kept content"
	orphan := "abandoned content"
	rh, oh := hashOf(referenced), hashOf(orphan)

	if _, err := store.StageVerifying(rh, strings.NewReader(referenced)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.StageVerifying(oh, strings.NewReader(orphan)); err != nil {
		t.Fatal(err)
	}

	fc := &fakeCluster{
		self:  "self",
		files: []fsm.FileMeta{{Key: "f", Hash: rh}}, // only rh is referenced
	}
	// Negative TTL forces the cutoff into the future so any staged blob is
	// treated as past its lease (deterministic in tests).
	r := New(fc, store, time.Hour, -time.Hour)

	collected := r.gc()
	if !store.Has(rh) {
		t.Fatal("referenced staged blob should have been promoted to committed")
	}
	if store.HasStaged(oh) {
		t.Fatal("unreferenced expired staged blob should have been collected")
	}
	if collected != 1 {
		t.Fatalf("expected 1 orphan collected, got %d", collected)
	}
}

// A committed blob no live file references is garbage-collected.
func TestGCRemovesUnreferencedCommitted(t *testing.T) {
	store := newStore(t)
	content := "deleted file content"
	h := hashOf(content)
	if _, err := store.StageVerifying(h, strings.NewReader(content)); err != nil {
		t.Fatal(err)
	}
	if err := store.Commit(h); err != nil {
		t.Fatal(err)
	}

	fc := &fakeCluster{self: "self", files: nil} // nothing references h
	r := New(fc, store, time.Hour, time.Minute)

	if collected := r.gc(); collected != 1 {
		t.Fatalf("expected 1 collected, got %d", collected)
	}
	if store.Has(h) {
		t.Fatal("unreferenced committed blob should have been removed")
	}
}
