package store

import (
	"time"

	"github.com/sirmick/wash/codeindex/model"
)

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

func (s *snapshot) health() *model.IndexHealth {
	if s.st.Revision == "" {
		return nil
	}
	h := &model.IndexHealth{Coverage: "complete", Symbols: new(int64)}
	if s.st.ScanNS > 0 {
		h.LastScan = time.Unix(0, s.st.ScanNS).UTC().Format(time.RFC3339)
	}
	for _, c := range s.st.Coverage {
		h.Files += c.Files
		h.CtagsSymbols += c.CtagsSymbols
		h.Parsed += c.Parsed
		h.ParseErrors += c.ParseErrors
		h.TextOnly += c.TextOnly
		h.Unsupported += c.Unsupported
		h.Skipped += c.Skipped
		h.Binary += c.Binary
		h.Errors += c.Errors
		if c.Symbols == nil {
			h.Symbols = nil
		} else if h.Symbols != nil {
			*h.Symbols += *c.Symbols
		}
		if c.Parsed > 0 && c.Symbols != nil && *c.Symbols == 0 {
			h.ZeroSymbols = append(h.ZeroSymbols, c.Language)
		}
		caps := c.Capabilities
		if c.Parsed > 0 && caps.Definitions.Support == model.Unsupported {
			h.NoDefinitions = append(h.NoDefinitions, c.Language)
		}
		if c.Parsed > 0 && caps.Calls.Support == model.Unsupported {
			h.NoCalls = append(h.NoCalls, c.Language)
		}

	}
	if h.Parsed == 0 || h.ParseErrors+h.Unsupported+h.TextOnly+h.Skipped+h.Errors > 0 {
		h.Coverage = "partial"
	}
	return h
}
