package sourcegraphd

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	p "github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/pkg/wire"
)

// Principal is constructed only from router-attested sender/session facts.
type Principal struct {
	Sender        wire.Sender
	Root          string
	NativeContext string
}
type grant struct {
	binding   p.Binding
	owner     string
	instances map[string]bool
}
type credential struct {
	binding, owner string
	expires        time.Time
}

func api(code, msg string) *p.APIError { return &p.APIError{Code: code, Message: msg} }
func opaque() string {
	var b [24]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}
func inside(root, path string) bool {
	r, e := filepath.Rel(root, path)
	return e == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}
func rootIndex(root, confinement string) (string, error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return "", fmt.Errorf("root must be clean and absolute")
	}
	st, e := os.Lstat(root)
	if e != nil || !st.IsDir() {
		return "", fmt.Errorf("root must be a real directory")
	}
	real, e := filepath.EvalSymlinks(root)
	if e != nil {
		return "", e
	}
	if confinement != "" {
		base, e := filepath.EvalSymlinks(confinement)
		if e != nil || !inside(base, real) {
			return "", fmt.Errorf("root escapes session")
		}
	}
	// Exact M1 FactID encoding; root remains lexical for StrictDB binding.
	h := sha256.New()
	for _, s := range []string{"codeindex.fact.v1", "local-root-v1", real} {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	cache, e := os.UserCacheDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(cache, "codeindex", hex.EncodeToString(h.Sum(nil)), p.IndexFilename), nil
}
func (m *Manager) Provision(who Principal, req p.ProvisionRequest) (*p.Binding, *p.Credentials, *p.APIError) {
	if who.Sender.InstanceID == "" || (who.Sender.AppID != "com.wash.sourcegraph" && who.Sender.AppID != "com.wash.agentd") {
		return nil, nil, api("unsupported", "untrusted provisioning sender")
	}
	if who.Sender.AppID == "com.wash.sourcegraph" && (req.OwnerSession != "" || req.ReadOnly) {
		return nil, nil, api("unsupported", "UI cannot assert owner or policy")
	}
	if who.Sender.AppID == "com.wash.agentd" && req.OwnerSession == "" {
		return nil, nil, api("invalid_argument", "hosted owner required")
	}
	index, e := rootIndex(req.Root, who.Root)
	if e != nil {
		return nil, nil, api("invalid_argument", e.Error())
	}
	owner := "ui:" + req.Root
	if who.Sender.AppID == "com.wash.agentd" {
		owner = "agent:" + who.Sender.InstanceID + ":" + req.OwnerSession
	}
	key := fmt.Sprintf("%s\x00%s\x00%t\x00%s", owner, req.Root, req.ReadOnly, who.NativeContext)
	hash := sha256.Sum256([]byte(key))
	id := hex.EncodeToString(hash[:])
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, nil, api("host_unavailable", "service closed")
	}
	g := m.bindings[id]
	if g == nil {
		g = &grant{binding: p.Binding{BindingID: id, HostID: "local", Root: req.Root, Index: index, ReadOnly: req.ReadOnly, NativeContext: who.NativeContext}, owner: owner, instances: map[string]bool{}}
		m.bindings[id] = g
	}
	g.instances[who.Sender.InstanceID] = true
	b := g.binding
	// Browser-facing UI provisioning never returns bearer credentials.
	if who.Sender.AppID == "com.wash.sourcegraph" {
		return &b, nil, nil
	}
	token := opaque()
	m.tokens[token] = credential{id, owner, m.now().Add(24 * time.Hour)}
	return &b, &p.Credentials{Socket: m.opts.SocketPath, Token: token, BindingID: id}, nil
}
func (m *Manager) authorize(who Principal, id string) (*grant, *p.APIError) {
	g := m.bindings[id]
	if g == nil || !g.instances[who.Sender.InstanceID] || (who.Sender.AppID != "com.wash.sourcegraph" && who.Sender.AppID != "com.wash.agentd") {
		return nil, api("unsupported", "binding is not authorized")
	}
	return g, nil
}
func (m *Manager) Revoke(who Principal, id string) *p.APIError {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, e := m.authorize(who, id)
	if e != nil {
		return e
	}
	for t, c := range m.tokens {
		if c.binding == id {
			delete(m.tokens, t)
		}
	}
	delete(g.instances, who.Sender.InstanceID)
	delete(m.subscribers[who.Sender.InstanceID], id)
	if len(m.subscribers[who.Sender.InstanceID]) == 0 {
		delete(m.subscribers, who.Sender.InstanceID)
	}
	return nil
}
func (m *Manager) ForgetInstance(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.subscribers, id)
	for bid, g := range m.bindings {
		delete(g.instances, id)
		if strings.HasPrefix(g.owner, "agent:"+id+":") {
			for t, c := range m.tokens {
				if c.binding == bid {
					delete(m.tokens, t)
				}
			}
		}
	}
}

// Security fields are inspected fail-closed; domain validation remains in Execute.
func admission(b p.Binding, op string, args json.RawMessage) (bool, *p.APIError) {
	var obj map[string]json.RawMessage
	if e := strictJSON(args, &obj); e != nil || obj == nil {
		return false, api("invalid_argument", "arguments must be an unambiguous object")
	}
	if raw, ok := obj["root"]; ok {
		var root string
		if bytes.Equal(raw, []byte("null")) || json.Unmarshal(raw, &root) != nil || root != b.Root {
			return false, api("invalid_argument", "root differs from binding")
		}
	}
	enrich := false
	if raw, ok := obj["enrich"]; ok {
		if bytes.Equal(raw, []byte("null")) || json.Unmarshal(raw, &enrich) != nil {
			return false, api("invalid_argument", "enrich must be boolean")
		}
	}
	for _, field := range []string{"index", "binding_id", "read_only", "native_context", "owner_session", "socket", "role"} {
		if _, ok := obj[field]; ok {
			return false, api("invalid_argument", "caller cannot assert "+field)
		}
	}
	switch op {
	case "overview", "inspect", "search", "related", "history", "status", "scan", "open":
	default:
		return false, api("invalid_argument", "unknown operation")
	}
	mutation := op == "scan" || (op == "history" && enrich)
	if b.ReadOnly && (mutation || op == "open") {
		return false, api("unsupported", "read-only binding forbids this operation")
	}
	return mutation, nil
}

// strictJSON rejects duplicate keys at every level before typed decoding. The
// security-sensitive fields cannot use JSON null as a false/empty assertion.
func strictJSON(raw []byte, out any) error {
	if !utf8.Valid(raw) {
		return fmt.Errorf("JSON must be UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if e := uniqueValue(d, ""); e != nil {
		return e
	}
	if _, e := d.Token(); e != io.EOF {
		return fmt.Errorf("trailing JSON")
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(out)
}
func uniqueValue(d *json.Decoder, key string) error {
	t, e := d.Token()
	if e != nil {
		return e
	}
	if t == nil {
		switch key {
		case "root", "enrich", "read_only", "owner_session", "native_context", "binding_id", "provision":
			return fmt.Errorf("null security field")
		}
		return nil
	}
	delim, ok := t.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			t, e := d.Token()
			if e != nil {
				return e
			}
			k, ok := t.(string)
			if !ok || seen[k] {
				return fmt.Errorf("duplicate or invalid object key")
			}
			seen[k] = true
			if e = uniqueValue(d, k); e != nil {
				return e
			}
		}
	case '[':
		for d.More() {
			if e = uniqueValue(d, ""); e != nil {
				return e
			}
		}
	default:
		return fmt.Errorf("unexpected delimiter")
	}
	_, e = d.Token()
	return e
}
