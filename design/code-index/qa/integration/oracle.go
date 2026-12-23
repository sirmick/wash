//go:build ignore

// QA maintenance bridge; compile against the assigned isolated codeindex module.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/sirmick/wash/codeindex/engine"
	"os"
)

func main() {
	root := flag.String("root", "", "checkout root")
	index := flag.String("index", "", "external index")
	gc := flag.Bool("gc", false, "collect before exporting")
	flag.Parse()
	if *root == "" || *index == "" {
		fmt.Fprintln(os.Stderr, "root and index required")
		os.Exit(2)
	}
	e, err := engine.New(engine.Options{Root: *root, Index: *index})
	if err == nil {
		defer e.Close()
		if *gc {
			err = e.GC(context.Background())
		}
		if err == nil {
			var data []byte
			data, err = e.Export(context.Background()) // Exactly one persisted read snapshot.
			if err == nil {
				_, err = os.Stdout.Write(append(data, '\n'))
			}
		}
	}
	if err != nil {
		json.NewEncoder(os.Stderr).Encode(map[string]string{"error": err.Error()})
		os.Exit(1)
	}
}
