package fsm

import (
	"encoding/json"

	"github.com/hashicorp/raft"
)

// snapshot is a serializable, point-in-time copy of the FSM state (file
// metadata + node registry). Raft persists it so the log can be truncated
// (compacted): instead of replaying every operation since genesis on restart,
// a node loads the snapshot plus the few log entries recorded after it.
type snapshot struct {
	data snapshotData
}

// Persist writes the snapshot to the sink (a file on disk, managed by Raft).
func (s *snapshot) Persist(sink raft.SnapshotSink) error {
	err := func() error {
		b, err := json.Marshal(s.data)
		if err != nil {
			return err
		}
		if _, err := sink.Write(b); err != nil {
			return err
		}
		return sink.Close()
	}()
	if err != nil {
		_ = sink.Cancel()
	}
	return err
}

// Release is called when Raft is finished with the snapshot. Nothing to free.
func (s *snapshot) Release() {}
