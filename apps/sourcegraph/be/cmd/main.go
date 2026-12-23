package main

import (
	sourcegraph "github.com/sirmick/wash/apps/sourcegraph/be"
	"github.com/sirmick/wash/pkg/sdk"
)

func main() { sdk.Main(sourcegraph.Def()) }
