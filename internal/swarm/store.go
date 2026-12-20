// Package swarm owns durable workspace state. No provider or GUI code lives here.
// Mutations run against a copy and become visible only after atomic persistence.
package swarm

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sirmick/wash/internal/agentpolicy"
)

// AgentProfile describes launch settings and an optional enforced capability profile.
type AgentProfile struct {
	LaunchOptions map[string]string `json:"launch_options,omitempty"`
	Capability    string            `json:"capability,omitempty"`
	// Approval "auto" launches the member with host auto-approval on; ""
	// and "ask" leave every unmatched tool call to the human.
	Approval string `json:"approval,omitempty"`
	Provider string `json:"provider"`
	// Connection names how the provider is reached ("opencode@openrouter");
	// empty is the provider direct. agentd owns the list and checks it.
	Connection string `json:"connection,omitempty"`
	Model      string `json:"model,omitempty"`
	Effort     string `json:"effort,omitempty"`
	// ShowThinking opens the model's thinking in the transcript by default.
	// A property of the model, like Effort: some adapters stream a short
	// summary worth reading as it goes, others a raw stream that buries the
	// reply. Display only; the session can be switched either way later.
	ShowThinking bool              `json:"show_thinking,omitempty"`
	Configs      map[string]string `json:"configs,omitempty"`
	// Subagents "deny" removes the provider's own subagent tool, so the
	// member's work stays in its transcript and the workspace's accounting.
	// "" and "allow" leave it available.
	Subagents string `json:"subagents,omitempty"`
	// Enforcement is what capability:"reviewer" requires of the adapter.
	// "" ("advisory" too) launches on any provider and records in
	// Member.Applied how far the read-only restriction actually held;
	// "adapter" refuses to launch unless the adapter enforces it at a
	// version Wash has verified. Wash is agnostic to the provider, so the
	// advisory default is the rule and the strict value the exception.
	Enforcement string `json:"enforcement,omitempty"`
}

// Applied is what a launch did with a member's advisory settings: the
// provider decides what it can enforce, Wash records the outcome instead of
// refusing. Read beside LaunchSettings, which is what was asked.
type Applied struct {
	// Enforcement of capability "reviewer": "adapter" (the adapter's own
	// tool allowlist, verified, plus Wash's host guards), "unverified"
	// (the same allowlist on an adapter version Wash has not verified), or
	// "host" (Wash's guards only: file writes and terminals refused through
	// its ACP layer, edit/execute permissions denied, coordination tools
	// scoped; the adapter's own tools unrestricted).
	Enforcement string `json:"enforcement,omitempty"`
	// Subagents is how subagents "deny" held: "denied" (the adapter's
	// subagent tool removed) or "instructed" (the adapter has no such
	// control; the member is told not to).
	Subagents string `json:"subagents,omitempty"`
	// Notes are launch settings the adapter did not offer or did not keep,
	// one line each, e.g. a model id not in its list; the session runs on
	// what the adapter chose instead.
	Notes []string `json:"notes,omitempty"`
}

type Usage struct {
	Used int64 `json:"used"`
	Size int64 `json:"size"`
}

// Checkout is reserved before launch and survives a failed adapter or restart.
type Checkout struct {
	Base    string `json:"base"`
	Branch  string `json:"branch"`
	Port    int    `json:"port_base"`
	Runtime string `json:"runtime"`
}

type Member struct {
	Checkout        *Checkout `json:"checkout,omitempty"`
	ReviewOf        string    `json:"review_of,omitempty"`
	Base            string    `json:"base,omitempty"`
	Predecessor     string    `json:"predecessor,omitempty"`
	Successor       string    `json:"successor,omitempty"`
	HandoffIdentity *Identity `json:"handoff_identity,omitempty"`
	HandoffText     string    `json:"handoff_text,omitempty"`
	Key             string    `json:"key,omitempty"`
	// Node is the plan node the member works on; empty is the team (the
	// orchestrator, an Architect).
	Node         string `json:"node,omitempty"`
	Role         string `json:"role,omitempty"`
	Instructions string `json:"instructions,omitempty"`
	InitialTask  string `json:"initial_task,omitempty"`
	// InitialOverride is why the initial task starts before what its node
	// needs is done; recorded on the node when the task is assigned.
	InitialOverride string `json:"initial_override,omitempty"`
	// Handoff is the handoff a member launched with handoff_from reads in
	// its first message: what the member it replaces had done and knew.
	Handoff string `json:"handoff,omitempty"`
	// HandoffPath is where this member's own handoff is, once it has
	// written one (member_update handoff); it keeps the same path current.
	HandoffPath string `json:"handoff_path,omitempty"`
	Usage       *Usage `json:"usage,omitempty"`
	// Catalog and Model are what the member was asked to run on: the
	// catalog (the workspace's unless the member named one) and the model
	// as given, a slot name or an id. LaunchSettings is what that resolved
	// to, with the member's own settings on top, fixed when its key was
	// reserved: a later catalog change moves no running member.
	Catalog        string            `json:"catalog,omitempty"`
	Model          string            `json:"model,omitempty"`
	LaunchSettings *AgentProfile     `json:"launch_settings,omitempty"`
	InitialConfigs map[string]string `json:"initial_configs,omitempty"`
	// Applied is what the launch made of the advisory settings (reviewer
	// enforcement, subagents, settings the adapter did not take).
	Applied *Applied `json:"applied,omitempty"`
	// Adjusted are settings the orchestrator changed on the live member
	// (member_control configure), applied over LaunchSettings on every
	// resume. Kept apart so the keyed launch definition stays as declared.
	Adjusted map[string]string `json:"adjusted_configs,omitempty"`
	// AutoApprove is whether host auto-approval is on for this member now:
	// set from Approval at launch, and by the human's toggle afterwards.
	// Kept here, not on the session, so a restart (which pauses rather
	// than ends a member) does not silently switch it off; it ends with
	// the workspace, never outliving the job it was granted for.
	AutoApprove bool   `json:"auto_approve,omitempty"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Provider    string `json:"provider"`
	Cwd         string `json:"cwd"`
	Session     string `json:"session_id"`
	Creator     string `json:"creator"`
	Lifetime    string `json:"lifetime"`
	State       string `json:"state"`
	Status      string `json:"status,omitempty"`
	Emoji       string `json:"emoji,omitempty"`
	Waiting     string `json:"waiting,omitempty"`
	WaitingFor  string `json:"waiting_for,omitempty"`
	// WaitingOn is a set of assignments this member created and is waiting
	// for as a whole: their results are held and delivered together in one
	// turn once every one has completed or failed. One wake-up per review
	// round instead of one per reviewer.
	WaitingOn []string `json:"waiting_on,omitempty"`
	// Unreported is the assignment a member ended its turn on without a
	// result, a waiting set or a handoff: the work is stalled until it
	// reports. Cleared by any of those.
	Unreported string `json:"unreported,omitempty"`
	// LaunchIdentity is the member's checkout when it launched: where its
	// first report's commit range starts.
	LaunchIdentity *Identity `json:"launch_identity,omitempty"`
	UpdatedAt      int64     `json:"status_updated_at,omitempty"`
	CanSpawn       bool      `json:"can_spawn"`
	Retire         bool      `json:"retire,omitempty"`
}
type Assignment struct {
	Body       string `json:"body,omitempty"`
	FullResult string `json:"full_result,omitempty"`
	ID         string `json:"id"`
	Assigner   string `json:"assigner"`
	Member     string `json:"member_id"`
	// Node is the plan node the work is on.
	Node   string `json:"node,omitempty"`
	Text   string `json:"text"`
	State  string `json:"state"`
	Result string `json:"result,omitempty"`
	// Identity is the assignee's checkout when it reported the result.
	Identity *Identity `json:"identity,omitempty"`
	// Commits are what the assignee committed since Since, its previous
	// recorded commit (an earlier report, or its launch), oldest first.
	Since            string      `json:"since,omitempty"`
	Commits          []CommitRef `json:"commits,omitempty"`
	CommitsTruncated bool        `json:"commits_truncated,omitempty"`
}
type Message struct {
	Thread     string `json:"thread_id,omitempty"`
	ID         string `json:"id"`
	Swarm      string `json:"swarm_id"`
	Sender     string `json:"sender"`
	Recipient  string `json:"recipient"`
	Type       string `json:"type"`
	Body       string `json:"body"`
	ReplyTo    string `json:"reply_to,omitempty"`
	Assignment string `json:"assignment_id,omitempty"`
	RequestID  string `json:"request_id,omitempty"`
	State      string `json:"delivery"`
	Created    int64  `json:"created_at"`
	// Dispatched is when the message went into a prompt; Settled when its
	// delivery state last became terminal (delivered, uncertain, cancelled,
	// superseded). With Created they are the watermarks an orchestrator
	// reads to tell "in the member's transport queue" from "in the turn it
	// is reasoning in" from "done" — the distinction two live workspaces
	// could not make and so re-sent permissions and stop requests blind.
	Dispatched int64 `json:"dispatched_at,omitempty"`
	Settled    int64 `json:"settled_at,omitempty"`
	// Priority "checkpoint" puts an instruction ahead of everything else
	// queued for its recipient, as the one ask of its next turn, and
	// supersedes the sender's earlier queued instructions to it: a stop or
	// save request must not wait its turn behind the work it is stopping.
	Priority string `json:"priority,omitempty"`
	// Task marks the instruction Assign wrote to hand its assignment over.
	// Only that one goes stale when the assignment resolves: a later
	// instruction naming the same assignment is a new ask about finished
	// work, not a duplicate of this one.
	Task bool `json:"task,omitempty"`
	// Questions is a decision_request's question set; Answers the owner's
	// answers on its decision_response.
	Questions *QuestionSet              `json:"questions,omitempty"`
	Answers   map[string]QuestionAnswer `json:"answers,omitempty"`
	// Identity is on a result: the sender's checkout when it reported.
	Identity *Identity `json:"identity,omitempty"`
	// Blocks are the plan nodes a decision_request holds: they cannot
	// start or be accepted until the owner answers. A request with none
	// holds its asker instead.
	Blocks []string `json:"blocks,omitempty"`
}

// Settle moves a message to a terminal delivery state and stamps when.
func (msg *Message) Settle(state string) {
	msg.State = state
	msg.Settled = time.Now().UnixMilli()
}

// Supersede cancels from's queued instructions to to that are older than
// keep, as "superseded": a checkpoint instruction takes their place. Returns
// how many. The handover of an assignment (Task) is not an instruction the
// sender can withdraw this way; it goes stale with its assignment.
func Supersede(w *Workspace, from, to, keep string) int {
	n := 0
	for i := range w.Messages {
		msg := &w.Messages[i]
		if msg.Sender == from && msg.Recipient == to && msg.Type == "instruction" && msg.State == "queued" && msg.ID != keep && !msg.Task {
			msg.Settle("superseded")
			n++
		}
	}
	return n
}

type Workspace struct {
	CodeRepo string `json:"code_repo,omitempty"`
	Target   string `json:"target,omitempty"`
	Pinned   string `json:"pinned,omitempty"`
	// QAAuthors names the authors of threads read back from an earlier
	// workspace's files, who are not members of this one.
	QAAuthors map[string]string `json:"qa_authors,omitempty"`
	// QADir is the directory holding one file per QA thread
	// (<thread>.md), written by Wash as threads change.
	QADir string     `json:"qa_dir,omitempty"`
	QA    []QAThread `json:"qa"`
	// Approvals apply to every member of this workspace, whatever its cwd.
	// Members work in worktrees the orchestrator chooses, and those are as
	// often siblings of project_root as children of it, so a path-scoped
	// rule cannot cover a fleet. Membership is the scope instead: these
	// rules carry no Cwd, and agentpolicy's matcher is reused verbatim.
	Approvals []agentpolicy.Rule `json:"approvals,omitempty"`
	// Catalog is where members' models come from (a slot name in a
	// member's `model` resolves against it): the orchestrator's own catalog
	// at setup, changeable with workspace_configure.catalog for later
	// launches.
	Catalog string `json:"catalog,omitempty"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Root    string `json:"project_root"`
	// RepoURL is the project's web home (its git origin as https, no
	// .git), filled in on the published view, not stored: the Plan tab
	// links the commit hashes a node's body names to it.
	RepoURL string `json:"repo_url,omitempty"`
	Lead    string `json:"orchestrator"`
	State   string `json:"state"`
	// Phase is "" while the team fans out, "closing" once the milestone's
	// tail is narrow enough for one agent: new members launch only as
	// replacements (handoff_from), members without open work are asked
	// to hand off, and the dossier (workspace_get view=dossier) is the
	// handover. Set with workspace_configure phase.
	Phase      string `json:"phase,omitempty"`
	Revision   int64  `json:"revision"`
	MaxActive  int    `json:"max_active"`
	MaxMembers int    `json:"max_members"`
	// Plan is the workspace's node graph; PlanRevision counts its changes.
	Plan         []Node `json:"plan"`
	PlanRevision int64  `json:"plan_revision"`
	// PlanFile is where Wash writes the plan as it changes (TOML).
	PlanFile string `json:"plan_file,omitempty"`
	// Legend says what the orchestrator's emojis and states mean.
	Legend string `json:"legend,omitempty"`
	// Roles are instruction templates by member role, put before a new
	// member's own instructions (workspace.toml [roles.<role>]).
	Roles map[string]string `json:"roles,omitempty"`
	// ContextWarn is the share of its context window at which a member's
	// use is reported to the orchestrator, once; 0 is the default.
	ContextWarn float64 `json:"context_warn,omitempty"`
	// Supervisor tunes the stall watchdog.
	Supervisor Supervisor `json:"supervisor,omitzero"`
	// Digest holds the orchestrator's routine mail (progress, notes,
	// lifecycle) for this long, or until something that needs it arrives
	// (a result, a question, an answer, an owner's decision), and delivers
	// it in one turn. "" delivers as it comes. With twenty members every
	// progress report was a turn of the owner's own session (Redoubt, R11).
	Digest string `json:"digest,omitempty"`
	// Archive is the file an ended workspace's full record moved to; set,
	// this entry is a stub (archive.go).
	Archive string `json:"archive,omitempty"`
	// Nudged are the lifecycle nudges already sent, so each goes once.
	Nudged []string `json:"nudged,omitempty"`
	// Verdicts are reviewers' verdicts as stated, latest last; acceptance
	// cites each reviewer's newest on the node.
	Verdicts    []Verdict    `json:"verdicts,omitempty"`
	Members     []Member     `json:"members"`
	Assignments []Assignment `json:"assignments"`
	Messages    []Message    `json:"messages"`
}
type State struct {
	Receipts   []Receipt   `json:"receipts,omitempty"`
	Version    int         `json:"version"`
	Workspaces []Workspace `json:"workspaces"`
}
type Store struct {
	mu   sync.Mutex
	path string
	// state is never changed in place: change() builds the next state on a
	// copy and installs it whole. So the installed state can be read without
	// a copy (Shared) and without the lock once its pointer is taken.
	state *State
	write func(string, []byte) error
}

func ID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// clones counts deep copies, so a test can hold a read path to none.
var clones atomic.Int64

// Clones is how many deep copies the store has made in this process.
func Clones() int64 { return clones.Load() }

func clone[T any](v T) T {
	clones.Add(1)
	b, _ := json.Marshal(v)
	var out T
	_ = json.Unmarshal(b, &out)
	return out
}
func Open(path string) (*Store, error) {
	s := &Store{path: path, state: &State{Version: 1}, write: atomicWrite}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, s.state); err != nil {
		return nil, err
	}
	if s.state.Version != 1 {
		return nil, errors.New("unsupported workspace store version")
	}
	// Crash recovery is explicit: preserve identities, never replay uncertain work.
	err = s.change(func(st *State) error {
		for i := range st.Workspaces {
			w := &st.Workspaces[i]
			if w.State == "ended" {
				continue
			}
			w.State = "paused"
			for j := range w.Members {
				m := &w.Members[j]
				if m.State != "ended" {
					m.State = "paused"
					m.Waiting = "Interrupted: resume explicitly"
				}
			}
			for j := range w.Messages {
				if w.Messages[j].State == "dispatched" {
					w.Messages[j].Settle("uncertain")
				}
			}
		}
		return nil
	})
	return s, err
}
func atomicWrite(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".workspace-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err == nil {
		err = ce
	}
	if err != nil {
		return err
	}
	if err = os.Rename(name, path); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
func (s *Store) change(fn func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := clone(*s.state)
	if err := fn(&next); err != nil {
		return err
	}
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err = s.write(s.path, b); err != nil {
		return err
	}
	s.state = &next
	return nil
}

// Snapshot is a private deep copy of the state, for a caller that may
// change what it reads. It costs a JSON round trip of the whole state; a
// reader that only reads takes Shared instead.
func (s *Store) Snapshot() State { s.mu.Lock(); defer s.mu.Unlock(); return clone(*s.state) }

// Shared is the current state, not copied. It must not be written to,
// through any slice or map in it, and it does not change under the caller:
// a later change installs a new state rather than editing this one. The
// workspace loop reads the state several times a second; as copies, those
// reads were a full core of agentd once the state grew (8.8 MB, 45 ms each).
func (s *Store) Shared() *State { s.mu.Lock(); defer s.mu.Unlock(); return s.state }
func find(st *State, session string) (*Workspace, *Member) {
	for i := range st.Workspaces {
		w := &st.Workspaces[i]
		if w.State == "ended" {
			continue
		}
		for j := range w.Members {
			if w.Members[j].Session == session && w.Members[j].State != "ended" {
				return w, &w.Members[j]
			}
		}
	}
	return nil, nil
}

// View is a private copy of the caller's workspace, and only that one: a
// copy of every workspace to return one cost the whole state's copy.
func (s *Store) View(session string) *Workspace {
	w, _ := find(s.Shared(), session)
	if w == nil {
		return nil
	}
	c := clone(*w)
	return &c
}

// SharedView is the caller's workspace from Shared: not copied, not to be
// written to.
func (s *Store) SharedView(session string) *Workspace {
	w, _ := find(s.Shared(), session)
	return w
}
func (s *Store) Mutate(session string, lead bool, fn func(*Workspace, *Member) error) error {
	return s.change(func(st *State) error {
		w, m := find(st, session)
		if w == nil {
			return errors.New("no active workspace; call workspace_configure")
		}
		if lead && m.ID != w.Lead {
			return errors.New("orchestrator operation")
		}
		return fn(w, m)
	})
}
func ValidText(s string, max int) bool { return strings.TrimSpace(s) != "" && len(s) <= max }

// OrchestratorKey is the orchestrator's key, reserved for it: members
// address it by this rather than by its random ID.
const OrchestratorKey = "orchestrator"

func (s *Store) Setup(session, provider, cwd, name, root string) (*Workspace, error) {
	if !ValidText(name, 160) {
		return nil, errors.New("name must contain 1–160 bytes")
	}
	if root == "" {
		root = cwd
	}
	if !filepath.IsAbs(root) {
		return nil, errors.New("project_root must be absolute")
	}
	err := s.change(func(st *State) error {
		if w, _ := find(st, session); w != nil {
			if w.Name == name && w.Root == root {
				return nil
			}
			return errors.New("teardown current workspace first")
		}
		lead := Member{ID: ID(), Key: OrchestratorKey, Name: "Orchestrator", Provider: provider, Cwd: cwd, Session: session, Lifetime: "resident", State: "available", CanSpawn: true}
		w := Workspace{ID: ID(), Name: name, Root: root, Lead: lead.ID, State: "active", Revision: 1, PlanRevision: 1, MaxActive: 4, MaxMembers: 16, Plan: []Node{}, Members: []Member{lead}, Assignments: []Assignment{}, Messages: []Message{}, QA: []QAThread{}}
		st.Workspaces = append(st.Workspaces, w)
		return nil
	})
	return s.View(session), err
}
func GetMember(w *Workspace, id string) *Member {
	if w == nil {
		return nil
	}
	for i := range w.Members {
		if w.Members[i].ID == id || w.Members[i].Key != "" && w.Members[i].Key == id {
			return &w.Members[i]
		}
	}
	return nil
}

// ReportLimit bounds a result, and a member's message to the orchestrator.
// Either stays in the receiver's context and is re-read on every later turn,
// and the orchestrator's context is the workspace's largest cost: like a
// subagent's summary, a report says what happened and points at the detail.
const ReportLimit = 2000

func AddMessage(w *Workspace, from, to, kind, body, reply, assignment, request string) (*Message, error) {
	if !ValidText(body, 32768) {
		return nil, errors.New("message body must contain 1–32768 bytes")
	}
	if len(body) > ReportLimit && (kind == "result" || to == w.Lead && from != w.Lead && GetMember(w, from) != nil) {
		return nil, fmt.Errorf("a %s to the orchestrator or assigner is at most %d bytes (got %d): it is re-read on every later turn; summarize, and put the detail in the QA thread or a file it can open", kind, ReportLimit, len(body))
	}
	if len(w.Messages) >= 10000 {
		return nil, errors.New("workspace message limit reached")
	}
	if to != "human" {
		m := GetMember(w, to)
		if m == nil || m.State == "ended" {
			return nil, errors.New("recipient is not an active workspace member")
		}
	}
	if reply != "" {
		found := false
		for _, m := range w.Messages {
			if m.ID == reply {
				found = true
				break
			}
		}
		if !found {
			return nil, errors.New("unknown reply_to")
		}
	}
	if assignment != "" {
		found := false
		for _, a := range w.Assignments {
			if a.ID == assignment {
				found = true
				break
			}
		}
		if !found {
			return nil, errors.New("unknown assignment")
		}
	}
	if request != "" {
		for i := range w.Messages {
			m := &w.Messages[i]
			if m.Sender == from && m.RequestID == request {
				if m.Recipient != to || m.Type != kind || m.Body != body || m.ReplyTo != reply || m.Assignment != assignment {
					return nil, errors.New("request_id reused with different message")
				}
				return m, nil
			}
		}
	}
	state := "queued"
	if kind == "progress" || kind == "flash" || to == "human" {
		state = "recorded"
	}
	w.Messages = append(w.Messages, Message{ID: ID(), Swarm: w.ID, Sender: from, Recipient: to, Type: kind, Body: body, ReplyTo: reply, Assignment: assignment, RequestID: request, State: state, Created: time.Now().UnixMilli()})
	return &w.Messages[len(w.Messages)-1], nil
}

// DeliverLastReport wakes the orchestrator with m's latest undelivered progress
// report when m goes idle. Progress is an FYI while the sender works on; the
// last one before it waits is a report someone has to act on. Sent as progress
// with no assignment to complete, finished work sat unread while both sides
// waited (observed in Redoubt: two implementers "done and reported").
// Earlier check-ins stay in the inbox history.
func DeliverLastReport(w *Workspace, m *Member) {
	if m.ID == w.Lead {
		return
	}
	for i := len(w.Messages) - 1; i >= 0; i-- {
		v := &w.Messages[i]
		if v.Sender != m.ID || v.Recipient != w.Lead {
			continue
		}
		if v.Type == "progress" && v.State == "recorded" {
			v.State = "queued"
		}
		return
	}
}

func (s *Store) Send(session, to, kind, body, reply, assignment, request string) (Message, error) {
	var out Message
	if !slices.Contains([]string{"instruction", "question", "answer", "progress"}, kind) {
		return out, errors.New("invalid message type")
	}
	err := s.Mutate(session, false, func(w *Workspace, m *Member) error {
		v, e := AddMessage(w, m.ID, to, kind, body, reply, assignment, request)
		if e == nil {
			out = *v
		}
		return e
	})
	return out, err
}

// ErrActiveAssignment is a sentinel so a batch can say which earlier update
// the conflict was with.
var ErrActiveAssignment = errors.New("member already has an active assignment")

// Assign gives member an assignment on a plan node: node, or the member's
// own node when node is empty. The node's needs must be done unless override
// says why not.
//
// text is the assignment's one-line title, which is what the plan and the
// sidebar show; body is the instructions that go with it. Both reach the
// assignee in the instruction this writes — a title alone left a member
// guessing at its scope, or stopping to ask for the brief it was sent.
func (s *Store) Assign(session, member, node, override, text, body, request string) (Assignment, error) {
	var out Assignment
	err := s.Mutate(session, false, func(w *Workspace, m *Member) error {
		if !m.CanSpawn {
			return errors.New("assignment requires spawning authority")
		}
		target := GetMember(w, member)
		if target == nil || target.State == "ended" {
			return errors.New("unknown member")
		}
		brief := text
		if body != "" {
			brief += "\n\n" + body
		}
		if request != "" {
			for _, msg := range w.Messages {
				if msg.Sender == m.ID && msg.RequestID == request {
					for _, a := range w.Assignments {
						if a.ID == msg.Assignment && a.Text == text && a.Member == target.ID && msg.Body == brief {
							out = a
							return nil
						}
					}
					return errors.New("request_id reused with a different assignment")
				}
			}
		}
		a, err := NewAssignment(w, m, target, node, override, text)
		if err != nil {
			return err
		}
		if w.CodeRepo != "" {
			a.Body = body
		}
		out = *a
		v, err := AddMessage(w, m.ID, target.ID, "instruction", brief, "", out.ID, request)
		if err == nil {
			v.Task = true
		}
		return err
	})
	return out, err
}

// NewAssignment records an assignment for target on node (its own when
// empty), starting work there: every assignment is on a plan node, and a
// member does one assignment at a time.
//
// A resident with one open may be given one more, queued: its instruction
// is held until the open one resolves, then delivered as the member's next
// turn. Without that, a member that reported a checkpoint as progress (not
// a result) could not be given its next step except as an instruction off
// the plan, and the orchestrator had to come back when the result landed
// (Redoubt, WASH-R05). One queued at most: a third is a plan, not a queue.
// An ephemeral member retires after its assignment, so nothing queues
// behind it.
func NewAssignment(w *Workspace, by, target *Member, node, override, text string) (*Assignment, error) {
	if node == "" {
		node = target.Node
	}
	if node == "" {
		return nil, fmt.Errorf("an assignment is on a plan node: give node (member %s is on none)", target.Name)
	}
	state := "assigned"
	for _, a := range w.Assignments {
		if a.Member != target.ID || !a.Open() {
			continue
		}
		if a.State == "queued" {
			return nil, fmt.Errorf("%w, and %s queued behind it: send an instruction on the open one, or wait for a result", ErrActiveAssignment, a.ID)
		}
		if target.Lifetime == "ephemeral" {
			return nil, fmt.Errorf("%w (%s), and an ephemeral member retires after it: send an instruction on it, or launch another member", ErrActiveAssignment, a.ID)
		}
		state = "queued"
	}
	if err := startWork(w, by, node, override); err != nil {
		return nil, err
	}
	w.Assignments = append(w.Assignments, Assignment{ID: ID(), Assigner: by.ID, Member: target.ID, Node: node, Text: text, State: state})
	return &w.Assignments[len(w.Assignments)-1], nil
}

// queuedAssignment is whether id is an assignment still queued behind
// another: its instruction waits with it.
func queuedAssignment(w *Workspace, id string) bool {
	for _, a := range w.Assignments {
		if a.ID == id {
			return a.State == "queued"
		}
	}
	return false
}

// promoteQueued hands m the assignment queued behind the one that just
// resolved: it becomes assigned, and the instruction held with it goes out
// with m's next turn.
func promoteQueued(w *Workspace, m *Member) {
	for i := range w.Assignments {
		if a := &w.Assignments[i]; a.Member == m.ID && a.State == "queued" {
			a.State = "assigned"
			return
		}
	}
}
func (s *Store) Complete(session, id, body string, failed bool) error {
	return s.Mutate(session, false, func(w *Workspace, m *Member) error {
		for i := range w.Assignments {
			a := &w.Assignments[i]
			if a.ID != id {
				continue
			}
			if a.Member != m.ID {
				// Only the assignee reports a result. The one who assigned it
				// was told only "another member", even when the work was
				// already done and there was nothing left to record.
				who := a.Member
				if assignee := GetMember(w, a.Member); assignee != nil {
					who = assignee.Name
				}
				if a.Assigner == m.ID {
					return fmt.Errorf("assignment %s is %s's to complete or fail, and it is %s; accepting a result needs no call", id, who, a.State)
				}
				return fmt.Errorf("assignment %s is %s's; only its assignee completes or fails it", id, who)
			}
			state := "completed"
			if failed {
				state = "failed"
			}
			if a.State == state && a.Result == body {
				return nil
			}
			if !a.Open() {
				return errors.New("assignment already resolved")
			}
			a.State = state
			a.Result = body
			if m.Unreported == a.ID {
				m.Unreported = ""
			}
			settleWork(w, a.Node, failed)
			promoteQueued(w, m)
			PlanNudges(w)
			recipient := a.Assigner
			if assigner := GetMember(w, recipient); assigner == nil || assigner.State == "ended" {
				recipient = w.Lead
			}
			_, err := AddMessage(w, m.ID, recipient, "result", body, "", id, "")
			if err != nil {
				return err
			}
			if m.Lifetime == "ephemeral" {
				m.Retire = true
			}
			return nil
		}
		return errors.New("unknown assignment")
	})
}

// Next persists dispatch before ACP submission and returns the batch one turn
// delivers: everything queued that is not held for a waiting set. Caller must reserve the session's turn first. A
// crash between those operations is deliberately an uncertain delivery.
func (s *Store) Next(session string) ([]Message, error) {
	w, m := find(s.Shared(), session)
	if w == nil || w.State != "active" || m.State != "available" || m.Retire {
		return nil, nil
	}
	// Decide on the snapshot first: Mutate rewrites the state file, and most
	// calls here find nothing to deliver.
	if batch, stale, _ := pickDelivery(w, m); len(batch) == 0 && len(stale) == 0 {
		return nil, nil
	}
	var out []Message
	err := s.Mutate(session, false, func(w *Workspace, m *Member) error {
		if w.State != "active" || m.State != "available" || m.Retire {
			return nil
		}
		batch, stale, setDone := pickDelivery(w, m)
		// An instruction for an assignment already resolved is never sent.
		for _, i := range stale {
			w.Messages[i].Settle("cancelled")
		}
		if len(batch) == 0 {
			return nil
		}
		m.Waiting = ""
		m.WaitingFor = ""
		if setDone {
			m.WaitingOn = nil
		}
		for j := range w.Assignments {
			if w.Assignments[j].Member == m.ID && w.Assignments[j].State == "blocked" {
				w.Assignments[j].State = "active"
			}
		}
		for _, i := range batch {
			msg := &w.Messages[i]
			msg.State = "dispatched"
			msg.Dispatched = time.Now().UnixMilli()
			for j := range w.Assignments {
				if w.Assignments[j].ID == msg.Assignment && w.Assignments[j].Member == m.ID && w.Assignments[j].State == "assigned" {
					w.Assignments[j].State = "active"
				}
			}
			out = append(out, *msg)
		}
		return nil
	})
	return out, err
}

// pickDelivery chooses what m's next turn delivers, as indexes into
// w.Messages, and which queued messages are stale.
//
// Stale: an assignment's own handover instruction (Message.Task) still queued
// after the assignee already completed or failed that assignment. A member
// that reads its inbox in the turn that delivers its role finds the queued
// task there and does it; wash then used to dispatch the same task again
// ("late duplicate delivery"), one wasted turn per member. Only that
// handover goes stale: an orchestrator writing to a member about work it has
// finished is asking it something new, and dropping those left a member idle
// with mail that could never wake it, under a promise that messages wake.
//
// Held: while a WaitingOn set has not fully resolved, its results and the
// answers and progress of the members doing it. A reviewer answering a QA
// question and then reporting its result used to wake the orchestrator twice,
// and the early answer overtook other members' held results. Questions still
// wake at once. When the set resolves, everything held goes out together.
//
// Everything else queued goes out in the same turn, in order: one message
// per turn woke the orchestrator for each in turn. A member's turn stops
// before a second ask (an instruction or question): members run on cheaper
// models, which drop or blur the second of two tasks in one prompt. The
// orchestrator takes every ask at once.
func pickDelivery(w *Workspace, m *Member) (batch, stale []int, setDone bool) {
	resolved := func(id string) bool {
		for _, a := range w.Assignments {
			if a.ID == id {
				return a.State == "completed" || a.State == "failed" || a.State == "cancelled"
			}
		}
		return true
	}
	setDone = len(m.WaitingOn) > 0
	var doers []string
	for _, id := range m.WaitingOn {
		setDone = setDone && resolved(id)
		for _, a := range w.Assignments {
			if a.ID == id {
				doers = append(doers, a.Member)
			}
		}
	}
	// A member that asked the owner waits for the answer: its question
	// blocks it, and nothing else reaches it until the answer does.
	// A question that names the nodes it blocks holds those nodes, not
	// its asker: with ten members running, one owner question had stalled
	// every review (Redoubt WASH-R27). The orchestrator is never held by
	// its own question; the team waits on it otherwise.
	owner := false
	for _, msg := range w.Messages {
		owner = owner || msg.Sender == m.ID && msg.Type == "decision_request" && msg.State == "recorded" && len(msg.Blocks) == 0 && m.ID != w.Lead
	}
	asked, cut := false, false
	// A checkpoint instruction is the one ask of the next turn, whatever
	// was queued before it; the loop cuts every other ask behind it.
	priority := -1
	for i, msg := range w.Messages {
		if msg.Recipient == m.ID && msg.State == "queued" && msg.Priority == "checkpoint" && !owner {
			priority = i
			break
		}
	}
	for i, msg := range w.Messages {
		if msg.Recipient != m.ID || msg.State != "queued" {
			continue
		}
		if owner && msg.Type != "decision_response" {
			continue
		}
		if msg.Task && msg.Assignment != "" && resolved(msg.Assignment) {
			for _, a := range w.Assignments {
				if a.ID == msg.Assignment && a.Member == m.ID {
					stale = append(stale, i)
				}
			}
			continue
		}
		// A queued assignment's handover waits for the open one to resolve.
		if msg.Task && queuedAssignment(w, msg.Assignment) {
			continue
		}
		held := msg.Type == "result" && slices.Contains(m.WaitingOn, msg.Assignment) ||
			(msg.Type == "answer" || msg.Type == "progress") && slices.Contains(doers, msg.Sender)
		// The cut spares the checkpoint: it is why the others were cut.
		if held && !setDone || cut && i != priority {
			continue
		}
		if m.ID != w.Lead && (msg.Type == "instruction" || msg.Type == "question") {
			if asked || priority >= 0 && i != priority {
				cut = true
				continue
			}
			asked = true
		}
		batch = append(batch, i)
	}
	// The owner's answer leads its turn: it is what the member waited for,
	// and what it held back comes after.
	slices.SortStableFunc(batch, func(a, b int) int {
		rank := func(i int) int {
			switch {
			case w.Messages[i].Type == "decision_response":
				return 0
			case w.Messages[i].Priority == "checkpoint":
				return 1
			}
			return 2
		}
		return rank(a) - rank(b)
	})
	// The orchestrator's routine mail waits for the digest interval, or for
	// something that cannot wait to carry it. Results, questions, answers
	// and owner decisions are never held; a checkpoint is never held.
	if m.ID == w.Lead && w.Digest != "" && len(batch) > 0 {
		if d, err := time.ParseDuration(w.Digest); err == nil && d > 0 {
			routine := func(i int) bool {
				t := w.Messages[i].Type
				return t == "progress" || t == "note" || t == "lifecycle"
			}
			cutoff := time.Now().Add(-d).UnixMilli()
			urgent, due := false, false
			for _, i := range batch {
				urgent = urgent || !routine(i)
				due = due || w.Messages[i].Created <= cutoff
			}
			if !urgent && !due {
				return nil, stale, setDone
			}
		}
	}
	// A note wakes nobody busy: it goes out with the next turn something
	// else starts. It does wake a member idle in a plain wait (no waiting
	// set): an orchestrator that kept to "do not poll" and waited for a
	// member's owner question to show was otherwise never told, and sat
	// until its deadline (live shakedown, GLM-5.3, 2026-09-27); Sonnet had
	// only got through by polling.
	if (m.Waiting == "" || len(m.WaitingOn) > 0) && !slices.ContainsFunc(batch, func(i int) bool { return w.Messages[i].Type != "note" }) {
		batch = nil
	}
	return batch, stale, setDone
}

// Deliverable reports whether m's queued mail would go out if it took a turn
// now. Queued is not the same as undeliverable-and-stuck: pickDelivery holds
// results until a waiting set resolves, holds everything behind an open owner
// question, and cuts a second ask to the next turn. A watchdog that counts
// queued messages instead of asking this calls those healthy states stuck.
func Deliverable(w *Workspace, m *Member) bool {
	batch, _, _ := pickDelivery(w, m)
	return len(batch) > 0
}

func (s *Store) TurnEnded(session string, messageIDs []string, failed bool) error {
	return s.turnEnded(session, messageIDs, failed, false)
}

// TurnStopped is a turn the human stopped. For a member that is the same as
// a failure (paused, resume explicitly). For the lead it is not: the lead is
// the human's own conversation, and stopping it to redirect it must not
// halt the team. AGENT_SWARM.md pauses dispatch on orchestrator FAILURE;
// observed live, treating a stop as one made eight member launches fail
// "workspace paused" after the human interrupted to type a sentence.
func (s *Store) TurnStopped(session string, messageIDs []string) error {
	return s.turnEnded(session, messageIDs, true, true)
}

// TurnAbandoned records a turn Wash stopped waiting for: the agent did not
// end it after a cancel. Its mail is uncertain (it may never have reached
// the model); the member's state is left to whoever cancelled it.
func (s *Store) TurnAbandoned(session string, messageIDs []string) error {
	if len(messageIDs) == 0 || s.View(session) == nil {
		return nil
	}
	return s.Mutate(session, false, func(w *Workspace, _ *Member) error {
		for i := range w.Messages {
			if v := &w.Messages[i]; slices.Contains(messageIDs, v.ID) && v.State == "dispatched" {
				v.Settle("uncertain")
			}
		}
		return nil
	})
}

func (s *Store) turnEnded(session string, messageIDs []string, failed, stopped bool) error {
	// An ordinary successful turn changes no durable workspace state.
	if !failed && len(messageIDs) == 0 {
		return nil
	}
	if s.View(session) == nil {
		return nil
	}
	return s.Mutate(session, false, func(w *Workspace, m *Member) error {
		if failed && !(stopped && m.ID == w.Lead) {
			if m.State != "paused" && m.ID != w.Lead {
				// Notification failure must never prevent pausing the member.
				_, _ = AddMessage(w, m.ID, w.Lead, "lifecycle", m.Name+" stopped or failed; inspect and resume explicitly.", "", "", "")
			}
			if m.ID == w.Lead {
				w.State = "paused"
			}
			m.State = "paused"
			m.Waiting = "Turn stopped or failed; resume explicitly"
		}
		for i := range w.Messages {
			v := &w.Messages[i]
			if slices.Contains(messageIDs, v.ID) && v.State == "dispatched" {
				if failed {
					v.Settle("uncertain")
				} else {
					v.Settle("delivered")
				}
			}
		}
		if !failed {
			idleNudge(w, m)
		}
		return nil
	})
}

// idleNudge reminds a member, once per assignment, that its turn ended with
// its assignment open, no report and no waiting set: a cheap model that
// forgets to report strands the work, and everyone waits on it.
func idleNudge(w *Workspace, m *Member) {
	if m.ID == w.Lead || m.Retire {
		return
	}
	// Not when it will wake anyway (mail is queued for it), is waiting on
	// the owner, or ended its turn on a question it is waiting to hear back on.
	lastSent := ""
	for _, msg := range w.Messages {
		if msg.Recipient == m.ID && msg.State == "queued" {
			return
		}
		if msg.Sender == m.ID && msg.Type == "decision_request" && msg.State == "recorded" {
			return
		}
		if msg.Sender == m.ID {
			lastSent = msg.Type
		}
	}
	if lastSent == "question" {
		return
	}
	for _, a := range w.Assignments {
		if a.Member != m.ID || a.State != "active" {
			continue
		}
		m.Unreported = a.ID
		key := "idle:" + a.ID
		if slices.Contains(w.Nudged, key) {
			// Reminded once and still nothing: the assigner is the one who
			// can act (continue it, reassign it), so it hears now. A member
			// that forgot to report left dependent work waiting until a
			// status check found it (switch-fw, the P5-5 review).
			if again := "unreported:" + a.ID; !slices.Contains(w.Nudged, again) {
				to := a.Assigner
				if assigner := GetMember(w, to); assigner == nil || assigner.State == "ended" {
					to = w.Lead
				}
				if _, err := AddMessage(w, m.ID, to, "lifecycle", m.Name+" ended its turn again with assignment "+a.ID+" ("+a.Text+") open and no report, after a reminder. Tell it to continue or report, or reassign the work.", "", a.ID, ""); err == nil {
					w.Nudged = append(w.Nudged, again)
				}
			}
			return
		}
		if _, err := AddMessage(w, "wash", m.ID, "instruction", "Your turn ended with assignment "+a.ID+" still open and no report. Report it now with member_update assignment_results (complete or fail, a summary of at most 2000 bytes), or, if you are waiting on someone, set member_update waiting and end your turn.", "", a.ID, ""); err == nil {
			w.Nudged = append(w.Nudged, key)
		}
		return
	}
}

// Parents maps every member session, in every workspace including ended
// ones, to the session that launched it: its creator's, or the
// orchestrator's when the creator is gone.
func (s *Store) Parents() map[string]string {
	out := map[string]string{}
	for _, w := range s.Shared().Workspaces {
		lead := ""
		if m := GetMember(&w, w.Lead); m != nil {
			lead = m.Session
		}
		for _, m := range w.Members {
			if m.ID == w.Lead || m.Session == "" {
				continue
			}
			parent := lead
			if c := GetMember(&w, m.Creator); c != nil && c.Session != "" && c.Session != m.Session {
				parent = c.Session
			}
			if parent != "" {
				out[m.Session] = parent
			}
		}
	}
	return out
}

// NudgeOnce sends the orchestrator one lifecycle message per key.
func NudgeOnce(w *Workspace, key, body string) { nudge(w, key, body) }

// EndMember ends a member. notify tells the lead with a lifecycle message,
// which wakes it: right when the member ended outside the lead's control (the
// human closed its session, its adapter exited), noise when the lead ended it
// itself or an ephemeral member retired after delivering its result. Each
// needless notice cost the orchestrator a turn, and five arrived at once when
// it trimmed a team to save money.
func (s *Store) EndMember(session, id string, notify bool) error {
	return s.Mutate(session, true, func(w *Workspace, _ *Member) error {
		if id == w.Lead {
			return errors.New("use workspace_end to end the workspace")
		}
		m := GetMember(w, id)
		if m == nil {
			return errors.New("unknown member")
		}
		if m.State == "ended" {
			return nil
		}
		if m.Session == "" && m.Predecessor != "" {
			if old := GetMember(w, m.Predecessor); old != nil && old.Successor == m.ID {
				old.Successor = ""
			}
		}
		m.State = "ended"
		if notify {
			_, _ = AddMessage(w, m.ID, w.Lead, "lifecycle", m.Name+" ended.", "", "", "")
		}
		for i := range w.Messages {
			if w.Messages[i].Sender == id && w.Messages[i].Type == "decision_request" && w.Messages[i].State == "recorded" {
				WithdrawDecision(w, &w.Messages[i])
			}
			if w.Messages[i].Recipient == id && w.Messages[i].State == "dispatched" {
				w.Messages[i].Settle("uncertain")
			}
			if w.Messages[i].Recipient == id && w.Messages[i].State == "queued" {
				w.Messages[i].Settle("cancelled")
			}
		}
		for i := range w.Assignments {
			a := &w.Assignments[i]
			if a.Member == id && a.Open() {
				if m.Checkout != nil && m.HandoffText != "" {
					continue
				}
				a.State = "cancelled"
				if n := PlanNode(w, a.Node); n != nil && n.State == "active" && len(OpenOn(w, a.Node)) == 0 {
					nudge(w, "unstaffed:"+a.ID, "Node "+n.ID+" ("+n.Title+") is active with nobody on it: "+m.Name+" ended with assignment "+a.ID+" open. Assign it again, or set the node's state.")
				}
			}
		}
		return nil
	})
}
func (s *Store) String() string { return fmt.Sprintf("workspace store %s", s.path) }
