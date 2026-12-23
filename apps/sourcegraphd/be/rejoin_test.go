package sourcegraphd

import (
	"testing"

	p "github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/pkg/wire"
)

func TestBindingReadDiscoversOnlyOwnedActiveJob(t *testing.T) {
	m, who, binding := setup(t)
	j := call(t, m, who, binding, "scan", "{}")
	read := func(w Principal, id string) p.SDKResponse {
		return m.Handle(w, p.SDKRequest{Kind: "source_binding_get", BindingID: id})
	}
	if r := read(who, binding.BindingID); r.Error != nil || r.ActiveJobID != j.ID {
		t.Fatalf("owner could not discover scan: %+v", r)
	}
	m.ForgetInstance(who.Sender.InstanceID)
	if r := read(who, binding.BindingID); r.Error == nil || r.ActiveJobID != "" {
		t.Fatalf("revoked window discovered job: %+v", r)
	}
	who.Sender.InstanceID = "new-window"
	b, _, err := m.Provision(who, p.ProvisionRequest{Root: binding.Root})
	if err != nil || b.BindingID != binding.BindingID {
		t.Fatal(b, err)
	}
	if r := read(who, b.BindingID); r.Error != nil || r.ActiveJobID != j.ID {
		t.Fatalf("new window could not rejoin: %+v", r)
	}
	other, _, err := m.Provision(who, p.ProvisionRequest{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if r := read(who, other.BindingID); r.Error != nil || r.ActiveJobID != "" {
		t.Fatalf("other root exposed job: %+v", r)
	}
	otherContext := who
	otherContext.NativeContext = "another-router-lifetime"
	contextBinding, _, err := m.Provision(otherContext, p.ProvisionRequest{Root: binding.Root})
	if err != nil {
		t.Fatal(err)
	}
	if r := read(otherContext, contextBinding.BindingID); r.Error != nil || r.ActiveJobID != "" {
		t.Fatalf("different binding of same owner exposed job: %+v", r)
	}
	agent := Principal{Sender: wire.Sender{AppID: "com.wash.agentd", InstanceID: "agent"}}
	ab, _, err := m.Provision(agent, p.ProvisionRequest{Root: binding.Root, OwnerSession: "session"})
	if err != nil {
		t.Fatal(err)
	}
	if r := read(agent, ab.BindingID); r.Error != nil || r.ActiveJobID != "" {
		t.Fatalf("other owner exposed job: %+v", r)
	}
	if r := read(agent, binding.BindingID); r.Error == nil || r.ActiveJobID != "" {
		t.Fatalf("foreign binding exposed job: %+v", r)
	}
	if r := m.Job(who, j.ID, true); r.Error != nil {
		t.Fatal(r.Error)
	}
	if got := terminal(t, m, who, j.ID); got.State != "canceled" {
		t.Fatal(got)
	}
	if r := read(who, binding.BindingID); r.Error != nil || r.ActiveJobID != "" {
		t.Fatalf("terminal job is still advertised as active: %+v", r)
	}
}
