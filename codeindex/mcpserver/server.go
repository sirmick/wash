// Package mcpserver exposes a root-bound stdio MCP adapter using the official SDK.
package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sirmick/wash/codeindex/cli"
	"github.com/sirmick/wash/codeindex/model"
)

// MCP clients can carry these instructions on every turn. Keep the workflow
// here, separate from the workspace guide and the user's first message.
const instructions = `Source graph. Check source_status health. If unindexed, read files. Use source_search (mode "symbols") IDs with source_related or source_inspect. Verify links in code.`

func guidance(readOnly bool) string {
	if readOnly {
		return instructions + " Read-only."
	}
	return instructions + " Scan only on request."
}

func describe(name string, readOnly bool) string {
	switch name {
	case "status":
		return "Check index coverage, parser warnings, capabilities and last scan before relying on results."
	case "overview":
		return "Summarize languages, line counts, README, entry points and components."
	case "search":
		return "Find IDs with mode all, symbols, files or text. Filter by language, path_prefix or symbol_kind (symbols only)."
	case "inspect":
		return "Read source by ID. Set navigation=true for declaration and call targets."
	case "related":
		return "Trace calls, imports and containment by ID. Use direction=both and include_candidates=true for inferred links."
	case "history":
		if readOnly {
			return "Read cached commits and changes. Keep enrich=false."
		}
		return "Read cached commits and changes. Setting enrich=true updates the index from Git."
	case "scan":
		return "Build or refresh the index for this checkout."
	case "open":
		return "Open an indexed location by ID or a relative directory in the attached Wash desktop."
	}
	return ""
}

// New requires an explicit root and injected operations. The caller owns their lifetime.
func New(root string, readOnly bool, ops model.Operations) (*mcp.Server, error) {
	if root == "" || ops == nil {
		return nil, fmt.Errorf("explicit root and operations are required")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	guide := guidance(readOnly)
	if _, ok := ops.(cli.RootSelector); ok {
		guide += ` Repeat root for child folders, e.g. root="hw".`
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "codeindex", Version: "0.1.0"}, &mcp.ServerOptions{
		Instructions: guide,
	})
	for _, name := range cli.Names {
		if readOnly && (name == "scan" || name == "open") {
			continue
		}
		input := cli.Schema(cli.Request(name))
		if readOnly && name == "history" {
			input["properties"].(map[string]any)["enrich"] = map[string]any{"type": "boolean", "const": false}
		}
		s.AddTool(&mcp.Tool{Name: "source_" + name, Description: describe(name, readOnly), InputSchema: input}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			result, err := cli.Execute(ctx, ops, root, name, req.Params.Arguments, readOnly)
			failed := err != nil
			if failed {
				result = map[string]any{"error": cli.Error(err)}
			}
			b, err := json.Marshal(result)
			if err != nil {
				return nil, err
			}
			return &mcp.CallToolResult{IsError: failed, StructuredContent: result, Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil
		})
	}
	return s, nil
}

// Run serves only stdio. SDK owns initialization, protocol negotiation and cancellation.
func Run(ctx context.Context, root string, readOnly bool, ops model.Operations) error {
	s, err := New(root, readOnly, ops)
	if err != nil {
		return err
	}
	return s.Run(ctx, &mcp.StdioTransport{})
}
