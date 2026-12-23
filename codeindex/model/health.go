package model

// CoverageIssue is one representative file per language, preferring a parser warning.
type CoverageIssue struct {
	ID      ID     `json:"id"`
	Path    Path   `json:"path"`
	Message string `json:"message"`
}

// IndexHealth describes the last published snapshot. Binary assets do not
// reduce coverage. A missing symbol count means the index predates counts.
type IndexHealth struct {
	CtagsSymbols  int64    `json:"ctags_symbols,omitempty"`
	Coverage      string   `json:"coverage"`
	LastScan      string   `json:"last_scan,omitempty"`
	Files         int64    `json:"files"`
	Parsed        int64    `json:"parsed"`
	ParseErrors   int64    `json:"parse_errors"`
	TextOnly      int64    `json:"text_only"`
	Unsupported   int64    `json:"unsupported"`
	Skipped       int64    `json:"skipped"`
	Binary        int64    `json:"binary"`
	Errors        int64    `json:"errors"`
	Symbols       *int64   `json:"symbols,omitempty"`
	ZeroSymbols   []string `json:"zero_symbols,omitempty"`
	NoDefinitions []string `json:"no_definitions,omitempty"`
	NoCalls       []string `json:"no_calls,omitempty"`
}
