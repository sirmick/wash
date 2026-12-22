package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/sirmick/wash/codeindex/cli"
	"github.com/sirmick/wash/codeindex/engine"
	"github.com/sirmick/wash/codeindex/mcpserver"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

func run(ctx context.Context, args []string) int {
	if len(args) > 0 && (args[0] == "serve" || args[0] == "mcp") {
		fs := flag.NewFlagSet("serve", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		root := fs.String("root", "", "checkout root")
		index := fs.String("index", "", "external SQLite path")
		ro := fs.Bool("read-only", true, "expose read-only tools")
		fs.Bool("mcp", true, "stdio MCP")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if fs.NArg() != 0 {
			return 2
		}
		if *root == "" {
			*root = "."
		}
		abs, err := filepath.Abs(*root)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		*root = abs
		if *index != "" {
			*index, err = filepath.Abs(*index)
			if err != nil {
				return 2
			}
		}
		e, err := engine.New(engine.Options{Root: *root, Index: *index})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer e.Close()
		if err = mcpserver.Run(ctx, *root, *ro, e); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	return cli.Run(ctx, args, os.Stdin, os.Stdout, os.Stderr, engine.Factory)
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	os.Exit(run(ctx, os.Args[1:]))
}
