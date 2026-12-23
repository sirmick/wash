package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/sirmick/wash/codeindex/cli"
	"github.com/sirmick/wash/codeindex/engine"
	"github.com/sirmick/wash/codeindex/hostclient"
	"github.com/sirmick/wash/codeindex/mcpserver"
	"github.com/sirmick/wash/codeindex/model"
	"github.com/sirmick/wash/codeindex/worker"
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
		workerMode := fs.Bool("worker", false, "private Source worker")
		host := fs.String("host", "", "attached host (wash)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if fs.NArg() != 0 {
			return 2
		}
		if *host != "" {
			if *host != "wash" || *workerMode {
				return 2
			}
			p, err := hostclient.FromEnv(ctx, *root, *index)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			defer p.Close()
			b := p.Binding()
			if err = mcpserver.Run(ctx, b.Root, b.ReadOnly, p); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			return 0
		}
		if *workerMode {
			if !filepath.IsAbs(*root) || !filepath.IsAbs(*index) {
				fmt.Fprintln(os.Stderr, "worker requires explicit absolute root and index")
				return 2
			}
			if err := worker.Serve(ctx, os.Stdin, os.Stdout, worker.Options{Root: *root, Index: *index, ReadOnly: *ro}); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			return 0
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
	return cli.Run(ctx, args, os.Stdin, os.Stdout, os.Stderr, func(ctx context.Context, c cli.Config) (model.Operations, func() error, error) {
		if c.Host == "wash" {
			return hostclient.Factory(ctx, c)
		}
		return engine.Factory(ctx, c)
	})
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	os.Exit(run(ctx, os.Args[1:]))
}
