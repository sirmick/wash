package sourcegraphd

import (
	"encoding/json"
	p "github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
)

func (m *Manager) Handle(who Principal, r p.SDKRequest) p.SDKResponse {
	out := p.SDKResponse{Kind: r.Kind + "_ok", ID: r.ID}
	switch r.Kind {
	case "source_binding_provision":
		if r.Provision == nil {
			out.Error = api("invalid_argument", "provision required")
		} else {
			out.Binding, out.Credentials, out.Error = m.Provision(who, *r.Provision)
		}
	case "source_binding_revoke":
		out.Error = m.Revoke(who, r.BindingID)
	case "source_call":
		v := m.Call(who, p.CallRequest{BindingID: r.BindingID, Operation: r.Operation, Arguments: r.Arguments})
		out.Job, out.Error, out.ActiveJobID = v.Job, v.Error, v.ActiveJobID
	case "source_job_get", "source_job_cancel":
		v := m.Job(who, r.JobID, r.Kind == "source_job_cancel")
		out.Job, out.Error = v.Job, v.Error
	case "source_subscribe", "source_unsubscribe":
		out.Error = m.Subscribe(who, r.BindingID, r.Kind == "source_subscribe")
	case "source_binding_get":
		m.mu.Lock()
		g, e := m.authorize(who, r.BindingID)
		out.Error = e
		if e == nil {
			b := g.binding
			out.Binding = &b
			// A new window has no persisted job ID. Reveal only this binding's
			// owned writer so it can subscribe/get without submitting a mutation.
			if j := m.jobs[m.writer]; j != nil && j.Owner == g.owner && j.Job.BindingID == r.BindingID {
				out.ActiveJobID = j.Job.ID
			}
			out.APIVersion = p.APIVersion
			out.SchemaHash = p.SchemaHash
		}
		m.mu.Unlock()
	default:
		out.Error = api("invalid_argument", "unknown source transport operation")
	}
	return out
}
func (m *Manager) Register(bus *sdk.Bus) {
	for _, kind := range []string{"source_call", "source_job_get", "source_job_cancel", "source_subscribe", "source_unsubscribe", "source_binding_get", "source_binding_provision", "source_binding_revoke"} {
		sdk.HandleFromRaw(bus, kind, func(c *sdk.Conn, id string, raw json.RawMessage, from wire.Sender) (json.RawMessage, error) {
			var envelope struct {
				p.SDKRequest
				RequestID string `json:"req_id,omitempty"`
			}
			if e := strictJSON(raw, &envelope); e != nil {
				return encodeResponse(p.SDKResponse{Kind: kind + "_ok", ID: id, Error: api("invalid_argument", "invalid source envelope")})
			}
			return encodeResponse(m.Handle(Principal{Sender: from, Root: c.Session().Root, NativeContext: c.Session().NativeContext}, envelope.SDKRequest))
		})
	}
}

func emitJob(bus *sdk.Bus, instance string, j p.Job) error {
	raw, e := encodeResponse(p.SDKResponse{Kind: "source_job", Job: &j})
	if e != nil {
		return e
	}
	return bus.EmitRawTo(wire.Recipient{InstanceID: instance}, "source_job", raw)
}

// Leave room for SDK routing metadata. A result that cannot fit is an explicit
// transport-capacity error, never a truncated or smaller successful query.
func encodeResponse(response p.SDKResponse) (json.RawMessage, error) {
	raw, e := json.Marshal(response)
	if e != nil {
		return nil, e
	}
	if len(raw) > sdk.RawMessageLimit-1024 {
		return json.Marshal(p.SDKResponse{Kind: response.Kind, ID: response.ID, Error: api("resource_exhausted", "Source result exceeds SDK transport capacity")})
	}
	return raw, nil
}
