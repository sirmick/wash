package swarm

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Identity is the state of a member's checkout when it reported: read by
// Wash from git, never taken from the member's text. A result's claims are
// about some code; this says which. Hashes typed from memory, verification
// on the wrong tree and stale snapshots were the switch-fw run's commonest
// bookkeeping failures (November 2026).
type Identity struct {
	Base   string `json:"base,omitempty"`
	Ahead  int    `json:"ahead,omitempty"`
	Behind int    `json:"behind,omitempty"`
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

// Verdict is a reviewer's verdict on a node, as it stated it, with the
// checkout it reviewed. A reviewer that renewed its verdict by message was
// still cited at its old one, since acceptance read the first line of its
// latest result (Redoubt, WASH-R23); a verdict is now its own record, and
// the newest per reviewer and node is the one that counts.
type Verdict struct {
	Member   string    `json:"member_id"`
	Node     string    `json:"node"`
	Text     string    `json:"text"`
	Identity *Identity `json:"identity,omitempty"`
	At       int64     `json:"at"`
}

// SetVerdict records m's verdict on node (m's own when empty).
func SetVerdict(w *Workspace, m *Member, node, text string, id *Identity) error {
	if m.Role != "reviewer" {
		return errors.New("a verdict is a reviewer's")
	}
	if node == "" {
		node = m.Node
	}
	if PlanNode(w, node) == nil {
		return fmt.Errorf("a verdict is on a plan node: %q is not one", node)
	}
	if !ValidText(text, 200) || strings.ContainsAny(text, "\n\r") {
		return errors.New("a verdict is one line of at most 200 bytes, e.g. \"OK\" or \"BLOCK: the bounds check in cfg_load\"")
	}
	v := Verdict{Member: m.ID, Node: node, Text: strings.TrimSpace(text), At: time.Now().UnixMilli()}
	if id != nil {
		c := *id
		v.Identity = &c
	}
	w.Verdicts = append(w.Verdicts, v)
	return nil
}

// LatestVerdict is r's newest verdict on node or anything inside it.
func LatestVerdict(w *Workspace, member, node string) *Verdict {
	for i := len(w.Verdicts) - 1; i >= 0; i-- {
		if v := &w.Verdicts[i]; v.Member == member && Within(w, v.Node, node) {
			return v
		}
	}
	return nil
}

// CommitRef is one commit in a member's recorded range: its hash, its
// stable patch id (the same change keeps it across a rebase) and subject.
type CommitRef struct {
	SHA     string `json:"sha"`
	PatchID string `json:"patch_id,omitempty"`
	Subject string `json:"subject,omitempty"`
}

// LastCommit is the newest commit Wash recorded for a member: its latest
// stamped result, else the checkout it launched on. The next report's
// range starts there.
func LastCommit(w *Workspace, member string) string {
	for i := len(w.Assignments) - 1; i >= 0; i-- {
		a := w.Assignments[i]
		if a.Member == member && a.Identity != nil && a.Identity.Commit != "" {
			return a.Identity.Commit
		}
	}
	if m := GetMember(w, member); m != nil && m.LaunchIdentity != nil {
		return m.LaunchIdentity.Commit
	}
	return ""
}

// StampCommits records on assignment the commits its assignee made since
// its previous report (or its launch): the provenance an audit joins git
// blame to, keyed by patch id so a rebase keeps it.
func (s *Store) StampCommits(session, assignment, since string, commits []CommitRef, truncated bool) error {
	return s.Mutate(session, false, func(w *Workspace, m *Member) error {
		for i := range w.Assignments {
			if a := &w.Assignments[i]; a.ID == assignment && a.Member == m.ID {
				a.Since, a.Commits, a.CommitsTruncated = since, commits, truncated
				return nil
			}
		}
		return fmt.Errorf("unknown assignment %s", assignment)
	})
}
