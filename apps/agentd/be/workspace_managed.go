package agentd

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/sirmick/wash/internal/swarm"
	"github.com/sirmick/wash/internal/swarmgit"
)

// Reserve paths and ports in the same transaction as the member key. Only
// spawn creates anything on disk, so preview and failed batches stay inert.
func reserveCheckout(w *swarm.Workspace, all []swarm.Workspace, m *swarm.Member, spec *memberSpec, base string) error {
	if w.CodeRepo == "" || m.Role == "architect" {
		return nil
	}
	if spec.HandoffFrom != "" {
		old := swarm.GetMember(w, spec.HandoffFrom)
		if old == nil || old.State != "ended" || old.Role != m.Role || old.Node != m.Node || old.Successor != "" || old.ID == m.ID {
			return errors.New("handoff requires an ended predecessor on this node and role without another successor")
		}
		m.Predecessor = old.ID
		old.Successor = m.ID
		if old.Checkout != nil {
			m.Checkout, m.Cwd, m.ReviewOf = old.Checkout, old.Cwd, old.ReviewOf
			return nil
		}
		if old.HandoffIdentity == nil || old.HandoffIdentity.Commit == "" || old.HandoffIdentity.Unavailable != "" || old.HandoffIdentity.Dirty || old.HandoffIdentity.Untracked {
			return errors.New("cannot rebuild an uncommitted handoff from a clone")
		}
		base = old.HandoffIdentity.Commit
	}
	reviewer := m.Role == "reviewer"
	if reviewer && spec.HandoffFrom == "" {
		source := swarm.GetMember(w, spec.ReviewOf)
		if source == nil || source.Role != "implementer" || source.Checkout == nil && source.LaunchIdentity == nil {
			return errors.New("review_of must name an implementer")
		}
		var result *swarm.Identity
		for i := len(w.Assignments) - 1; i >= 0; i-- {
			a := w.Assignments[i]
			if a.Member == source.ID && (a.State == "completed" || a.State == "failed") {
				result = a.Identity
				break
			}
		}
		if result == nil || result.Unavailable != "" || result.Commit == "" || result.Dirty || result.Untracked {
			return errors.New("review_of needs a clean recorded result")
		}
		base = result.Commit
	}
	if base == "" {
		return errors.New("missing checkout base")
	}
	used := map[int]bool{}
	for _, other := range append(all, *w) {
		if other.State == "ended" {
			continue
		}
		for _, v := range other.Members {
			if v.Checkout != nil {
				used[v.Checkout.Port] = true
			}
		}
	}
	port := 12000
	for used[port] {
		port += 16
	}
	if port >= 32000 {
		return errors.New("no free member port block")
	}
	local := filepath.Join(w.Root, ".wash", "local")
	m.Cwd = filepath.Join(local, "trees", m.ID)
	m.Checkout = &swarm.Checkout{Base: base, Port: port, Runtime: filepath.Join(local, "runtime", m.ID)}
	if !reviewer {
		m.Checkout.Branch = "wash/" + w.ID + "/" + m.ID
	}
	return nil
}

func transferAssignments(w *swarm.Workspace, m *swarm.Member) (string, error) {
	current := ""
	for i := range w.Assignments {
		a := &w.Assignments[i]
		if a.Member != m.Predecessor || !a.Open() {
			continue
		}
		a.Member = m.ID
		text := a.Text
		if a.Body != "" {
			text += "\n\n" + a.Body
		}
		if a.State == "queued" {
			msg, err := swarm.AddMessage(w, a.Assigner, m.ID, "instruction", text, "", a.ID, "")
			if err != nil {
				return "", err
			}
			msg.Task = true
		} else {
			current = a.ID
			m.InitialTask = text
		}
	}
	return current, nil
}

func (ws *workspaceService) endChecked(w *swarm.Workspace, m swarm.Member, notify, force bool) error {
	if m.Checkout != nil && m.State != "ended" {
		if m.State == "starting" {
			return errors.New("wait for managed launch to finish")
		}
		if child := hostedBySession(m.Session); child != nil && child.isBusy() {
			return errors.New("pause the busy member before ending it")
		}
		if err := swarmgit.Finish(w.CodeRepo, m, force); err != nil {
			if m.Retire {
				_ = ws.store.Mutate(workspaceLeadSession(*w), true, func(w *swarm.Workspace, _ *swarm.Member) error {
					v := swarm.GetMember(w, m.ID)
					v.Retire = false
					v.Status = err.Error()
					_, e := swarm.AddMessage(w, m.ID, w.Lead, "lifecycle", fmt.Sprintf("%s could not retire: %v", m.Key, err), "", "", "")
					return e
				})
			}
			return err
		}
	}
	if m.Checkout != nil && m.HandoffText != "" && m.State != "ended" {
		at := swarmgit.Record(w, &m)
		if at.Unavailable != "" {
			return errors.New(at.Unavailable)
		}
		if err := ws.store.Mutate(workspaceLeadSession(*w), true, func(w *swarm.Workspace, _ *swarm.Member) error {
			v := swarm.GetMember(w, m.ID)
			if v == nil {
				return errors.New("workspace changed")
			}
			v.HandoffIdentity = &at
			return nil
		}); err != nil {
			return err
		}
	}
	return ws.store.EndMember(workspaceLeadSession(*w), m.ID, notify)
}

// Reopening a conversation from History must check the same checkout as
// member_control resume. In particular a predecessor cannot regain a tree.
func (ws *workspaceService) checkResumeTree(session, cwd string) error {
	for _, w := range ws.store.Shared().Workspaces {
		for _, m := range w.Members {
			if m.Session != session || m.Checkout == nil {
				continue
			}
			if m.Successor != "" || m.Cwd != cwd {
				return errors.New("managed checkout has moved or been handed off")
			}
			return swarmgit.Ensure(w.CodeRepo, m, false)
		}
	}
	return nil
}
