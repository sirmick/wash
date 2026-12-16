package inference

import (
	"context"
	"time"

	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
)

// Background uses an independent ACP session in agentd. It never takes a
// session key or sends a prompt to an interactive agent.
type Background struct {
	Bus            *sdk.Bus
	Catalog, Model string
}

type BackgroundRequest struct {
	RequestID string  `json:"req_id,omitempty"`
	Catalog   string  `json:"catalog"`
	Model     string  `json:"model,omitempty"`
	Request   Request `json:"request"`
	Job       string  `json:"job"`
}

func (a Background) Generate(ctx context.Context, r Request) (Result, error) {
	id, err := requestID()
	if err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	var result Result
	to := wire.Recipient{AppID: "com.wash.agentd"}
	err = sdk.Call(ctx, a.Bus, to, "intelligence.generate", BackgroundRequest{Job: id, Catalog: a.Catalog, Model: a.Model, Request: r}, &result)
	if ctx.Err() != nil {
		_ = a.Bus.EmitTo(to, "intelligence.cancel", map[string]string{"job": id})
	}
	return result, err
}
