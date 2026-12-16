package agentd

import (
	"context"
	"testing"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentproto"
)

func TestCommanderExcerptTracksRevisionsAndIgnoresTools(t *testing.T) {
	const key = "brief-test-transcript"
	const instance = "i-brief-test"
	controllerState.Lock()
	controllerState.byInstance[instance] = key
	controllerState.Unlock()
	defer func() { controllerState.Lock(); delete(controllerState.byInstance, instance); controllerState.Unlock() }()
	transMu.Lock()
	tr := &transcript{key: key, epoch: "one", rev: 3, events: []agentproto.Event{
		{Kind: agentproto.EventUser, Text: "older", Rev: 1},
		{Kind: agentproto.EventMessage, Text: "revised", Rev: 3},
		{Kind: agentproto.EventTool, Text: "ignore", Rev: 2},
	}}
	trans[key] = tr
	transMu.Unlock()
	defer func() { transMu.Lock(); delete(trans, key); transMu.Unlock() }()
	req := agentproto.IntelligenceExcerpt{Instance: instance, Epoch: "one", Since: 2}
	got := controllerExcerpt(req)
	if got.Revision != 3 || got.Text != "message: revised" {
		t.Fatalf("delta %+v", got)
	}
	req.Epoch = "replaced"
	if got := controllerExcerpt(req); got.Text != "user: older\nmessage: revised" {
		t.Fatalf("epoch %+v", got)
	}
}

func TestBriefHasNoPermissionPath(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := &briefCollector{cancel: cancel}
	answer, err := b.RequestPermission(ctx, acp.RequestPermissionRequest{})
	if err != nil || answer.Outcome.Outcome != acp.OutcomeCancelled || ctx.Err() == nil {
		t.Fatalf("approval escaped: %+v %v", answer, err)
	}
}
