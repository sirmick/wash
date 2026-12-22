package store

import "github.com/sirmick/wash/codeindex/model"

func aggregateCapabilities(facts []model.FileFacts, language string) model.Capabilities {
	lists := make([][]model.Capability, 6)
	for _, f := range facts {
		if f.File.Language != language {
			continue
		}
		d := f.File.Disposition
		if d != model.DispositionIndexed && d != model.DispositionTextOnly && d != model.DispositionUnsupported {
			continue
		}
		c := f.Capabilities
		for i, v := range []model.Capability{c.Text, c.Parse, c.Definitions, c.Calls, c.Imports, c.Resolution} {
			lists[i] = append(lists[i], v)
		}
	}
	out := make([]model.Capability, 6)
	for i, vs := range lists {
		c := model.Capability{Support: model.Unsupported, Reason: "no searchable files"}
		if len(vs) > 0 {
			c = vs[0]
			for _, v := range vs {
				if v.Support != c.Support || v.Support == "" || v.Support == model.Partial {
					c.Support = model.Partial
					c.Reason = "mixed, partial or unknown per-file support"
				}
				if v.Version != c.Version {
					c.Version = ""
				}
			}
			if c.Support == model.Unsupported && c.Reason == "" {
				c.Reason = "unsupported by all searchable files"
			}
		}
		out[i] = c
	}
	return model.Capabilities{Text: out[0], Parse: out[1], Definitions: out[2], Calls: out[3], Imports: out[4], Resolution: out[5]}
}
