package store

import (
	"context"
	"encoding/hex"
	"fmt"
	"sort"

	"github.com/sirmick/wash/codeindex/model"
)

func oid(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && (len(b) == 20 || len(b) == 32) && hex.EncodeToString(b) == s
}
func commitMap(cs []model.Commit) map[string]model.Commit {
	m := map[string]model.Commit{}
	for _, c := range cs {
		m[c.ObjectID] = c
	}
	return m
}
func ancestors(id string, m map[string]model.Commit, seen map[string]bool) {
	todo := []string{id}
	for len(todo) > 0 {
		id = todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[id] {
			continue
		}
		seen[id] = true
		todo = append(todo, m[id].Parents...)
	}
}
func ordered(cs []model.Commit) []model.Commit {
	m := commitMap(cs)
	children := map[string]int{}
	for _, c := range cs {
		for _, p := range c.Parents {
			children[p]++
		}
	}
	ready := []string{}
	for id := range m {
		if children[id] == 0 {
			ready = append(ready, id)
		}
	}
	out := []model.Commit{}
	for len(ready) > 0 {
		sort.Strings(ready)
		id := ready[0]
		ready = ready[1:]
		c := m[id]
		out = append(out, c)
		for _, p := range c.Parents {
			children[p]--
			if children[p] == 0 {
				if _, ok := m[p]; ok {
					ready = append(ready, p)
				}
			}
		}
	}
	return out
}
func refs(rs []model.RefTarget) ([]model.RefTarget, error) {
	out := append([]model.RefTarget{}, rs...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	for i, r := range out {
		if r.Name.Validate() != nil || !oid(r.ObjectID) || (i > 0 && out[i-1].Name == r.Name) {
			return nil, api(model.InvalidArgument, "invalid or duplicate ref")
		}
	}
	return out, nil
}
func changeKey(c model.Change) string {
	return fmt.Sprintf("%s/%d/%s", c.Commit, c.ParentOrdinal, c.Path)
}
func (s *Store) PublishHistory(ctx context.Context, root model.Root, expected model.Revision, b model.HistoryBatch) (model.Revision, error) {
	pub, e := s.Begin(ctx, root, expected)
	if e != nil {
		return "", e
	}
	p := pub.(*Publication)
	defer p.Abort(ctx)
	if p.st.Revision == "" {
		return "", api(model.NotIndexed, "history requires source index")
	}
	if !b.TraversalComplete || (b.Mode != model.HistoryMerge && b.Mode != model.HistoryReplace) {
		return "", api(model.InvalidArgument, "complete traversal and explicit history mode required")
	}
	if b.Policy == "" {
		b.Policy = "reachable-v1"
	}
	b.Coverage.Refs, e = refs(b.Coverage.Refs)
	if e != nil {
		return "", e
	}
	b.BaseRefs, e = refs(b.BaseRefs)
	if e != nil {
		return "", e
	}
	if e = loadPayload(ctx, p.tx, "history", &p.st.History); e != nil {
		return "", e
	}
	old := p.st.History
	oldRefs, _ := refs(old.Coverage.Refs)
	if b.Mode == model.HistoryMerge {
		if !same(b.BaseRefs, oldRefs) {
			return "", api(model.InvalidArgument, "history base refs mismatch; replacement required")
		}
		if len(oldRefs) > 0 {
			if b.Policy != old.Policy || len(oldRefs) != len(b.Coverage.Refs) {
				return "", api(model.InvalidArgument, "history scope changed; replacement required")
			}
			for i, r := range oldRefs {
				if r.Name != b.Coverage.Refs[i].Name {
					return "", api(model.InvalidArgument, "history refs changed; replacement required")
				}
			}
		}
	}
	incoming := map[string]model.Commit{}
	for _, c := range b.Commits {
		if !oid(c.ObjectID) {
			return "", api(model.InvalidArgument, "invalid commit")
		}
		if _, ok := incoming[c.ObjectID]; ok {
			return "", api(model.InvalidArgument, "duplicate commit")
		}
		for _, parent := range c.Parents {
			if !oid(parent) || parent == c.ObjectID {
				return "", api(model.InvalidArgument, "invalid parent")
			}
		}
		incoming[c.ObjectID] = c
	}
	if len(ordered(b.Commits)) != len(b.Commits) {
		return "", api(model.InvalidArgument, "cyclic commits")
	}
	changes := map[string]model.Change{}
	per := map[string][]model.Change{}
	for _, ch := range b.Changes {
		c, ok := incoming[ch.Commit]
		if !ok || ch.Path.Validate() != nil || ch.ParentOrdinal < -1 || (len(c.Parents) == 0 && ch.ParentOrdinal != -1) || (len(c.Parents) > 0 && (ch.ParentOrdinal < 0 || ch.ParentOrdinal >= len(c.Parents))) {
			return "", api(model.InvalidArgument, "invalid change witness")
		}
		if (ch.BeforeBlob != "" && !oid(ch.BeforeBlob)) || (ch.AfterBlob != "" && !oid(ch.AfterBlob)) {
			return "", api(model.InvalidArgument, "invalid change blob")
		}
		switch ch.Kind {
		case model.Added:
			if ch.BeforeBlob != "" || ch.AfterBlob == "" {
				return "", api(model.InvalidArgument, "invalid add")
			}
		case model.Deleted:
			if ch.BeforeBlob == "" || ch.AfterBlob != "" {
				return "", api(model.InvalidArgument, "invalid deletion")
			}
		case model.Modified:
			if ch.BeforeBlob == "" || ch.AfterBlob == "" {
				return "", api(model.InvalidArgument, "invalid modification")
			}
		default:
			return "", api(model.InvalidArgument, "invalid change kind")
		}
		k := changeKey(ch)
		if _, ok := changes[k]; ok {
			return "", api(model.InvalidArgument, "duplicate change")
		}
		changes[k] = ch
		per[ch.Commit] = append(per[ch.Commit], ch)
	}
	all := incoming
	if b.Mode == model.HistoryMerge {
		all = commitMap(old.Commits)
		oldPer := map[string][]model.Change{}
		for _, c := range old.Changes {
			oldPer[c.Commit] = append(oldPer[c.Commit], c)
		}
		for id, c := range incoming {
			if prev, ok := all[id]; ok {
				if !same(prev, c) || !sameChanges(oldPer[id], per[id]) {
					return "", api(model.InvalidArgument, "conflicting immutable history")
				}
			}
			all[id] = c
		}
		for _, ch := range old.Changes {
			changes[changeKey(ch)] = ch
		}
		for i, r := range oldRefs {
			seen := map[string]bool{}
			ancestors(b.Coverage.Refs[i].ObjectID, all, seen)
			if !seen[r.ObjectID] {
				return "", api(model.InvalidArgument, "fast-forward unproven; replacement required")
			}
		}
	}
	allList := make([]model.Commit, 0, len(all))
	for _, c := range all {
		allList = append(allList, c)
	}
	if len(ordered(allList)) != len(allList) {
		return "", api(model.InvalidArgument, "cyclic retained history")
	}
	retained := map[string]bool{}
	for _, r := range b.Coverage.Refs {
		ancestors(r.ObjectID, all, retained)
	}
	b.Commits = []model.Commit{}
	b.Changes = []model.Change{}
	missing := []string{}
	for id := range retained {
		if c, ok := all[id]; ok {
			b.Commits = append(b.Commits, c)
		} else {
			missing = append(missing, id)
		}
	}
	b.Commits = ordered(b.Commits)
	for _, ch := range changes {
		if retained[ch.Commit] {
			b.Changes = append(b.Changes, ch)
		}
	}
	sort.Slice(b.Changes, func(i, j int) bool { return changeLess(b.Changes[i], b.Changes[j]) })
	missingSet := map[string]bool{}
	for _, id := range missing {
		missingSet[id] = true
	}
	declared := append([]string{}, b.Coverage.MissingObjects...)
	if b.Mode == model.HistoryMerge {
		declared = append(declared, old.Coverage.MissingObjects...)
	}
	for _, id := range declared {
		if !oid(id) {
			return "", api(model.InvalidArgument, "invalid missing object ID")
		}
		if _, available := all[id]; !available {
			missingSet[id] = true
		}
	}
	missing = missing[:0]
	for id := range missingSet {
		missing = append(missing, id)
	}
	sort.Strings(missing)
	b.Coverage.MissingObjects = missing
	// Parent closure does not prove a shallow provider supplied every parent.
	if b.Mode == model.HistoryMerge {
		b.Coverage.Shallow = b.Coverage.Shallow || old.Coverage.Shallow
		b.Coverage.Bounded = b.Coverage.Bounded || old.Coverage.Bounded
	}
	b.Coverage.Complete = len(missing) == 0 && !b.Coverage.Shallow && !b.Coverage.Bounded
	b.Coverage.Bounded = b.Coverage.Bounded && !b.Coverage.Complete
	b.Coverage.Shallow = b.Coverage.Shallow && !b.Coverage.Complete
	b.BaseRefs = nil
	b.Mode = model.HistoryReplace
	if same(old, b) {
		return p.st.Revision, nil
	}
	p.st.History = b
	p.st.Manifest.Refs = b.Coverage.Refs
	p.st.Manifest.HistoryPolicy = b.Policy
	if _, e = p.tx.ExecContext(ctx, "DELETE FROM history_fts"); e != nil {
		return "", classify(e)
	}
	for _, c := range b.Commits {
		if _, e = p.tx.ExecContext(ctx, "INSERT INTO history_fts VALUES(?,?)", c.ObjectID, string(c.Message)); e != nil {
			return "", classify(e)
		}
	}
	g, e := graphHeader(ctx, p.tx)
	if e != nil {
		return "", e
	}
	p.st.Revision, e = revisionFor(p.st.Manifest, g.Digest, b)
	if e != nil {
		return "", e
	}
	if e = savePayload(ctx, p.tx, "history", b); e != nil {
		return "", e
	}
	if e = savePayload(ctx, p.tx, "manifest", p.st.Manifest); e != nil {
		return "", e
	}
	if e = p.save(ctx); e != nil {
		return "", e
	}
	return p.st.Revision, nil
}
func sameChanges(a, b []model.Change) bool {
	a = append([]model.Change{}, a...)
	b = append([]model.Change{}, b...)
	sort.Slice(a, func(i, j int) bool { return changeKey(a[i]) < changeKey(a[j]) })
	sort.Slice(b, func(i, j int) bool { return changeKey(b[i]) < changeKey(b[j]) })
	return same(a, b)
}

func changeLess(a, b model.Change) bool {
	if a.Commit != b.Commit {
		return a.Commit < b.Commit
	}
	if a.ParentOrdinal != b.ParentOrdinal {
		return a.ParentOrdinal < b.ParentOrdinal
	}
	return a.Path < b.Path
}
