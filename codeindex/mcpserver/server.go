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

// New requires an explicit root and injected operations. The caller owns their lifetime.
func New(root string, readOnly bool, ops model.Operations) (*mcp.Server, error) {
	if root == "" || ops == nil {
		return nil, fmt.Errorf("explicit root and operations are required")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "codeindex", Version: "0.1.0"}, nil)
	for _, name := range cli.Names {
		if readOnly && (name == "scan" || name == "open") {
			continue
		}
		input := cli.Schema(cli.Request(name))
		if readOnly && name == "history" {
			input["properties"].(map[string]any)["enrich"] = map[string]any{"type": "boolean", "const": false}
		}
		s.AddTool(&mcp.Tool{Name: "source_" + name, Description: "Code index " + name + " for the configured checkout", InputSchema: input}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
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
