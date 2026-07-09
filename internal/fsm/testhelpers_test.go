package fsm

import (
	"bytes"
	"io"
)

// fakeSink implements raft.SnapshotSink for tests: it captures written bytes
// in a buffer and can hand them back as an io.ReadCloser for Restore.
type fakeSink struct {
	buf bytes.Buffer
}

func newFakeSink() *fakeSink { return &fakeSink{} }

func (f *fakeSink) Write(p []byte) (int, error) { return f.buf.Write(p) }
func (f *fakeSink) Close() error                { return nil }
func (f *fakeSink) ID() string                  { return "test-snapshot" }
func (f *fakeSink) Cancel() error               { return nil }

func (f *fakeSink) readCloser() io.ReadCloser {
	return io.NopCloser(bytes.NewReader(f.buf.Bytes()))
}
