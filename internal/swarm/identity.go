package swarm

import "fmt"

// Identity is the state of a member's checkout when it reported: read by
// Wash from git, never taken from the member's text. A result's claims are
// about some code; this says which. Hashes typed from memory, verification
// on the wrong tree and stale snapshots were the switch-fw run's commonest
// bookkeeping failures (November 2026).
type Identity struct {
	Dir    string `json:"dir"`
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`
	Tree   string `json:"tree,omitempty"`
	// Dirty is uncommitted changes to tracked files; Untracked is files git
	// does not track yet (a new test never added shows here).
	Dirty     bool `json:"dirty,omitempty"`
	Untracked bool `json:"untracked,omitempty"`
	// Unavailable says why nothing was read: not a repository, git missing,
	// or too slow. A report is never held up for it.
	Unavailable string `json:"unavailable,omitempty"`
	ReadAt      int64  `json:"read_at"`
}

// Short is the identity as one line: "main at 1a2b3c4d, dirty".
func (id Identity) Short() string {
	if id.Unavailable != "" {
		return "no git identity: " + id.Unavailable
	}
	commit := id.Commit
	if len(commit) > 12 {
		commit = commit[:12]
	}
	state := "clean"
	switch {
	case id.Dirty && id.Untracked:
		state = "dirty, untracked files"
	case id.Dirty:
		state = "dirty"
	case id.Untracked:
		state = "untracked files"
	}
	return fmt.Sprintf("%s at %s, %s", id.Branch, commit, state)
}

// StampIdentity records id on assignment and on the result it just sent:
// the result message carries it to the assigner, and the assignment keeps
// it for acceptance and audit. Only the assignee's own result is stamped.
func (s *Store) StampIdentity(session, assignment string, id Identity) error {
	return s.Mutate(session, false, func(w *Workspace, m *Member) error {
		for i := range w.Assignments {
			a := &w.Assignments[i]
			if a.ID != assignment || a.Member != m.ID {
				continue
			}
			v := id
			a.Identity = &v
			for j := len(w.Messages) - 1; j >= 0; j-- {
				msg := &w.Messages[j]
				if msg.Sender == m.ID && msg.Type == "result" && msg.Assignment == assignment {
					msg.Identity = &v
					break
				}
			}
			return nil
		}
		return fmt.Errorf("unknown assignment %s", assignment)
	})
}
