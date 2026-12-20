package swarmgit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/sirmick/wash/internal/swarm"
)

// Roster is portable project history. Sessions, permissions, inboxes and
// request receipts belong to the local runtime only.
type Roster struct {
	Lead        string
	Members     []swarm.Member
	Verdicts    []swarm.Verdict
	Assignments []string
	Pending     []swarm.Message
	records     []swarm.Assignment
	pin         string
}

func LoadRoster(dir, code string) (*Roster, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	data, err := root.ReadFile("state/roster.toml")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r Roster
	if err = toml.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	lock, e := root.ReadFile("state/repos.lock")
	if e != nil {
		return nil, e
	}
	var pins struct{ Code string }
	if e = toml.Unmarshal(lock, &pins); e != nil || pins.Code == "" {
		return nil, errors.New("invalid state/repos.lock")
	}
	if sha, e := Resolve(code, pins.Code); e != nil || sha != pins.Code {
		return nil, fmt.Errorf("code repository lacks pinned commit %q", pins.Code)
	}
	if _, e := root.Stat("state/plan.toml"); e != nil {
		return nil, fmt.Errorf("incomplete workspace: %w", e)
	}
	r.pin = pins.Code
	for _, id := range r.Assignments {
		if !swarm.ValidProfileName(id) {
			return nil, errors.New("invalid assignment id")
		}
		b, e := root.ReadFile("state/assignments/" + id + ".toml")
		if e != nil {
			return nil, e
		}
		var a swarm.Assignment
		if e = toml.Unmarshal(b, &a); e != nil {
			return nil, e
		}
		if a.ID != id {
			return nil, errors.New("assignment id mismatch")
		}
		r.records = append(r.records, a)
	}
	for i := range r.Members {
		m := &r.Members[i]
		if !swarm.ValidProfileName(m.ID) || !swarm.ValidProfileName(m.Key) {
			return nil, errors.New("invalid roster entry")
		}
		if m.HandoffPath != "" {
			b, e := root.ReadFile("state/handoffs/" + m.Key + ".md")
			if e != nil {
				return nil, e
			}
			m.HandoffText = string(b)
		}
	}
	return &r, nil
}

// Restore imports definitions as ended history. Launch is always explicit,
// with new local authority, paths and environment.
func (r *Roster) Restore(w *swarm.Workspace) error {
	w.Pinned = r.pin
	for _, m := range r.Members {
		if m.ID == r.Lead {
			continue
		}
		if swarm.GetMember(w, m.ID) != nil || swarm.GetMember(w, m.Key) != nil {
			return errors.New("duplicate member in roster")
		}
		m.State, m.Session, m.Cwd, m.Checkout, m.Retire, m.AutoApprove = "ended", "", "", nil, false, false
		if m.HandoffPath != "" {
			m.HandoffPath = filepath.Join(w.Root, "state/handoffs", m.Key+".md")
		}
		if m.Creator == r.Lead {
			m.Creator = w.Lead
		}
		w.Members = append(w.Members, m)
	}
	for _, a := range r.records {
		if a.Assigner == r.Lead {
			a.Assigner = w.Lead
		}
		if a.Member == r.Lead {
			a.Member = w.Lead
		}
		if swarm.GetMember(w, a.Member) == nil {
			return fmt.Errorf("missing member for %s", a.ID)
		}
		w.Assignments = append(w.Assignments, a)
	}
	for _, q := range r.Pending {
		if q.Type != "decision_request" || q.State != "recorded" || q.Thread != "" {
			return errors.New("invalid pending decision")
		}
		q.Sender, q.Recipient, q.Swarm = w.Lead, "human", w.ID
		w.Messages = append(w.Messages, q)
	}
	w.Verdicts = append(w.Verdicts, r.Verdicts...)
	return nil
}

type Files map[string][]byte

func (f Files) encode(path string, value any) error {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(value); err != nil {
		return err
	}
	f[path] = buf.Bytes()
	return nil
}

// ProjectFiles deliberately excludes status, activity and ordinary messages.
func ProjectFiles(w *swarm.Workspace, plan []byte) (Files, error) {
	f := Files{"plan.toml": plan, "repos.lock": []byte("code = " + fmt.Sprintf("%q", w.Pinned) + "\n")}
	r := Roster{Lead: w.Lead, Verdicts: w.Verdicts}
	for _, m := range w.Members {
		m.Session, m.Status, m.Waiting, m.WaitingFor, m.Unreported, m.Emoji = "", "", "", "", "", ""
		m.Usage, m.WaitingOn, m.AutoApprove, m.UpdatedAt, m.Retire = nil, nil, false, 0, false
		m.Adjusted, m.InitialConfigs, m.Applied = nil, nil, nil
		m.Handoff = ""
		if m.LaunchSettings != nil {
			settings := *m.LaunchSettings
			if len(settings.Configs) == 0 {
				settings.Configs = nil
			}
			if len(settings.LaunchOptions) == 0 {
				settings.LaunchOptions = nil
			}
			m.LaunchSettings = &settings
		}
		if m.State != "ended" && m.State != "failed" && (m.LaunchIdentity != nil || m.ID == w.Lead) {
			m.State = "launched"
		}
		if m.HandoffText != "" {
			m.HandoffPath = "handoffs/" + m.Key + ".md"
			f[m.HandoffPath] = []byte(m.HandoffText)
			m.HandoffText = ""
		}
		r.Members = append(r.Members, m)
	}
	for _, a := range w.Assignments {
		r.Assignments = append(r.Assignments, a.ID)
		if err := f.encode("assignments/"+a.ID+".toml", a); err != nil {
			return nil, err
		}
	}
	for _, q := range w.QA {
		name := "qa/" + q.ID + ".md"
		var b []byte
		var err error
		if q.Archived {
			b, err = os.ReadFile(filepath.Join(w.QADir, q.ID+".md"))
		} else {
			home, _ := os.UserHomeDir()
			b, err = swarm.EncodeQAFile(swarm.QAFileFor(w, q.ID), w.Root, home)
		}
		if err != nil {
			return nil, err
		}
		f[name] = b
	}
	for _, m := range w.Messages {
		if m.Type != "decision_request" && m.Type != "decision_response" {
			continue
		}
		if m.Type == "decision_request" && m.Thread == "" && m.State == "recorded" {
			r.Pending = append(r.Pending, m)
		}
		b, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return nil, err
		}
		id := m.ID
		if m.ReplyTo != "" {
			id = m.ReplyTo
		}
		path := "decisions/" + id + ".md"
		f[path] = append(f[path], []byte("## "+m.Type+"\n\n    "+strings.ReplaceAll(string(b), "\n", "\n    ")+"\n\n")...)
	}
	return f, f.encode("roster.toml", r)
}

// Commit advances the current branch by compare-and-swap. Only explicit
// generated paths enter the private index, never an owner's staged changes.
func Commit(dir string, files Files, message string) error {
	if _, err := Root(dir); err != nil {
		return err
	}
	branch, err := git(dir, "symbolic-ref", "HEAD")
	if err != nil {
		return err
	}
	parent, err := Resolve(dir, branch)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "wash-project-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	run := func(input string, args ...string) (string, error) {
		cmd := Command(ctx, dir, args...)
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+filepath.Join(tmp, "index"), "GIT_WORK_TREE="+tmp)
		cmd.Stdin = strings.NewReader(input)
		out, e := cmd.Output()
		if e != nil {
			if x, ok := e.(*exec.ExitError); ok {
				return "", fmt.Errorf("git %s: %w: %s", args[0], e, x.Stderr)
			}
			return "", e
		}
		return strings.TrimSpace(string(out)), nil
	}
	if _, err = run("", "read-tree", parent); err != nil {
		return err
	}
	state := filepath.Join(dir, "state")
	if err = os.Mkdir(state, 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if fi, e := os.Lstat(state); e != nil || !fi.IsDir() {
		return errors.New("state must be a directory inside the project")
	}
	root, err := os.OpenRoot(state)
	if err != nil {
		return err
	}
	defer root.Close()
	paths := make([]string, 0, len(files))
	for path, b := range files {
		if !filepath.IsLocal(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\n\r*?[") {
			return errors.New("invalid workspace state path")
		}
		if err = root.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		if path != "plan.toml" && !strings.HasPrefix(path, "qa/") {
			if old, e := root.ReadFile(path); e != nil || !bytes.Equal(old, b) {
				temp := ".wash-" + swarm.ID()
				if e = root.WriteFile(temp, b, 0600); e != nil {
					return e
				}
				if e = root.Rename(temp, path); e != nil {
					_ = root.Remove(temp)
					return e
				}
			}
		}
		// Stage the snapshot itself. The plan and QA projections on disk
		// may have advanced while Git was starting.
		dest := filepath.Join(tmp, "state", path)
		if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return err
		}
		if err = os.WriteFile(dest, b, 0600); err != nil {
			return err
		}
		paths = append(paths, "state/"+path)
	}
	sort.Strings(paths)
	if _, err = run(strings.Join(paths, "\x00")+"\x00", "--literal-pathspecs", "add", "-f", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
		return err
	}
	tree, err := run("", "write-tree")
	if err != nil {
		return err
	}
	previous, err := run("", "rev-parse", parent+"^{tree}")
	if err != nil || tree == previous {
		return err
	}
	commit, err := run(message+"\n", "commit-tree", tree, "-p", parent)
	if err != nil {
		return err
	}
	_, err = run("", "update-ref", branch, commit, parent)
	return err
}

// Event describes a coalesced batch. Repeated trailers keep every changed
// assignment addressable by git log even when several arrived in one tick.
func Event(w *swarm.Workspace, old, next Files) string {
	changed := func(path string) bool { return !bytes.Equal(old[path], next[path]) }
	subject := "workspace: save project"
	var trailers strings.Builder
	if changed("plan.toml") {
		subject = "plan: update graph"
	}
	names := make([]string, 0, len(next))
	for name := range next {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !changed(name) {
			continue
		}
		switch filepath.Dir(name) {
		case "qa":
			subject = "question: update thread"
		case "decisions":
			subject = "decision: update owner questions"
		case "handoffs":
			subject = "handoff: record member progress"
			fmt.Fprintln(&trailers, "Member:", strings.TrimSuffix(filepath.Base(name), ".md"))
		}
	}
	if changed("roster.toml") {
		var prior Roster
		_ = toml.Unmarshal(old["roster.toml"], &prior)
		for i, m := range w.Members {
			if i < len(prior.Members) && prior.Members[i].ID == m.ID && prior.Members[i].State == m.State {
				continue
			}
			if m.ID == w.Lead || m.State == "available" && i < len(prior.Members) && prior.Members[i].State == "launched" {
				continue
			}
			subject = "member: update roster"
			fmt.Fprintln(&trailers, "Member:", m.Key)
		}
	}
	for _, a := range w.Assignments {
		if changed("assignments/" + a.ID + ".toml") {
			subject = "assignment: " + a.State
			fmt.Fprintf(&trailers, "Assignment: %s\nMember: %s\nNode: %s\n", a.ID, a.Member, a.Node)
		}
	}
	if w.State == "ended" {
		subject = "workspace: end project"
	}
	return subject + "\n\n" + trailers.String() + "Repos: code " + w.Pinned
}
