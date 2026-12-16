package agentproto

import "github.com/sirmick/wash/pkg/inference"

type IntelligenceDefaults struct {
	Save    bool   `json:"save,omitempty"`
	Catalog string `json:"catalog,omitempty"`
	Model   string `json:"model,omitempty"`
}
type IntelligenceExcerpt struct {
	Instance string `json:"instance"`
	Epoch    string `json:"epoch,omitempty"`
	Since    uint64 `json:"since,omitempty"`
}
type IntelligenceCancel struct {
	Job string `json:"job"`
}

func init() {
	register(Spec{Kind: "intelligence.defaults", Dir: Request, Payload: IntelligenceDefaults{}, From: "Settings", Doc: "Read catalogs or change only the interactive default catalog and model."})
	register(Spec{Kind: "intelligence.generate", Dir: Request, Payload: inference.BackgroundRequest{}, From: "Commander", Doc: "Run one isolated ACP brief. Reply by req_id, without registering an interactive session."})
	register(Spec{Kind: "intelligence.cancel", Dir: Request, Payload: IntelligenceCancel{}, From: "Commander", Doc: "Cancel the requesting instance's current background job."})
	register(Spec{Kind: "intelligence.excerpt", Dir: Request, Payload: IntelligenceExcerpt{}, From: "Commander", Doc: "Bounded recent user and assistant messages after the supplied transcript revision."})
}
