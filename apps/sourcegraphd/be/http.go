package sourcegraphd

import (
	"encoding/json"
	"fmt"
	p "github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/pkg/wire"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

func (m *Manager) HTTPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		respond := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		m.mu.Lock()
		cred, ok := m.tokens[token]
		g := m.bindings[cred.binding]
		ok = ok && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") && g != nil && m.now().Before(cred.expires)
		var who Principal
		if ok {
			for instance := range g.instances {
				who.Sender = wire.Sender{AppID: "com.wash.agentd", InstanceID: instance}
				break
			}
			ok = who.Sender.InstanceID != ""
		}
		m.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			respond(p.JobResponse{Error: api("host_unavailable", "credentials expired or revoked")})
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/source/binding":
			selectors, err := url.ParseQuery(r.URL.RawQuery)
			if err != nil || len(selectors["binding_id"]) > 1 {
				respond(p.BindingResponse{APIVersion: p.APIVersion, SchemaHash: p.SchemaHash, Error: api("invalid_argument", "invalid binding selector")})
				return
			}
			if selected, provided := selectors["binding_id"]; provided && (len(selected) != 1 || selected[0] != cred.binding) {
				respond(p.BindingResponse{APIVersion: p.APIVersion, SchemaHash: p.SchemaHash, Error: api("unsupported", "binding not authorized")})
				return
			}
			b := g.binding
			respond(p.BindingResponse{Binding: &b, APIVersion: p.APIVersion, SchemaHash: p.SchemaHash})
		case r.Method == "POST" && r.URL.Path == "/source/call":
			var req p.CallRequest
			raw, e := io.ReadAll(io.LimitReader(r.Body, p.MaxFrameBytes+1))
			if e != nil || len(raw) > p.MaxFrameBytes || strictJSON(raw, &req) != nil {
				respond(p.CallResponse{Error: api("invalid_argument", "invalid call envelope")})
				return
			}
			if req.BindingID != cred.binding {
				respond(p.CallResponse{Error: api("unsupported", "binding not authorized")})
				return
			}
			respond(m.Call(who, req))
		case strings.HasPrefix(r.URL.Path, "/source/jobs/"):
			id := strings.TrimPrefix(r.URL.Path, "/source/jobs/")
			cancel := strings.HasSuffix(id, "/cancel")
			if cancel {
				id = strings.TrimSuffix(id, "/cancel")
			}
			if strings.Contains(id, "/") || (cancel && r.Method != "POST") || (!cancel && r.Method != "GET") {
				http.NotFound(w, r)
				return
			}
			m.mu.Lock()
			j := m.jobs[id]
			allowed := j != nil && j.Job.BindingID == cred.binding
			m.mu.Unlock()
			if !allowed {
				respond(p.JobResponse{Error: api("unsupported", "job not authorized")})
				return
			}
			respond(m.Job(who, id, cancel))
		default:
			http.NotFound(w, r)
		}
	})
}
func (m *Manager) ServeHTTP() (*http.Server, error) {
	// State-directory lock establishes sole ownership before stale socket cleanup.
	if st, e := os.Lstat(m.opts.SocketPath); e == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("source socket path is not a socket")
		}
		if e = os.Remove(m.opts.SocketPath); e != nil {
			return nil, e
		}
	}
	l, e := net.Listen("unix", m.opts.SocketPath)
	if e != nil {
		return nil, e
	}
	if e = os.Chmod(m.opts.SocketPath, 0600); e != nil {
		l.Close()
		return nil, e
	}
	s := &http.Server{Handler: m.HTTPHandler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	go func() { _ = s.Serve(l) }()
	return s, nil
}
