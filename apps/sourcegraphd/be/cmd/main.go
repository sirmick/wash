package main

import (
	"github.com/sirmick/wash/apps/sourcegraphd/be"
	"github.com/sirmick/wash/pkg/sdk"
)

func main() { sdk.Main(sourcegraphd.Def()) }
