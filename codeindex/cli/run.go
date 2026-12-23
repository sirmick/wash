package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sirmick/wash/codeindex/model"
)

type Config struct{ Root, Index, Host string }
type Factory func(context.Context, Config) (model.Operations, func() error, error)

// Run writes one JSON result to out, or {"error":APIError} to errOut.
// Exit codes: 0 success, 2 invalid arguments, 1 operation/transport failure.
func Run(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer, factory Factory) int {
	fail := func(err error) int {
		e := Error(err)
		_ = json.NewEncoder(errOut).Encode(map[string]any{"error": e})
		if e.Code == model.InvalidArgument {
			return 2
		}
		return 1
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "help") {
		_, err := fmt.Fprintln(out, "codeindex OPERATION [POSITIONAL] [--root PATH] [--index PATH] [--host wash] [--json] [--request JSON|-] [--field VALUE]\nOperations: scan status overview inspect search related history open\nPositionals: scan FOLDER; search TEXT; inspect/related/open ID. Open also accepts --directory PATH (literal . selects root). Flags may precede or follow positionals.\nUse snake_case request fields as kebab-case flags; complex selectors use --request.\nJSON output is always enabled. --request cannot be combined with request-field flags or positionals.")
		if err != nil {
			return fail(err)
		}
		return 0
	}
	var config Config
	var name, request string
	fields := map[string]any{}
	var positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "--") {
			if name == "" {
				name = a
			} else {
				positional = append(positional, a)
			}
			continue
		}
		key, value, has := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		if key == "json" {
			continue
		}
		boolFlag := key == "verify" || key == "enrich" || key == "include-candidates" || key == "navigation"
		if !has {
			if boolFlag {
				value = "true"
			} else {
				if i+1 == len(args) {
					return fail(invalid("missing flag value: " + a))
				}
				i++
				value = args[i]
			}
		}
		switch key {
		case "host":
			if value != "wash" {
				return fail(invalid("host must be wash"))
			}
			config.Host = value
		case "root":
			config.Root = value
		case "index":
			config.Index = value
		case "request":
			request = value
		default:
			key = strings.ReplaceAll(key, "-", "_")
			if _, ok := fields[key]; ok {
				return fail(invalid("duplicate flag: " + key))
			}
			switch key {
			case "limit", "depth", "workers", "max_bytes", "context_lines":
				n, err := strconv.Atoi(value)
				if err != nil {
					return fail(invalid(err.Error()))
				}
				fields[key] = n
			case "verify", "enrich", "include_candidates", "navigation":
				b, err := strconv.ParseBool(value)
				if err != nil {
					return fail(invalid(err.Error()))
				}
				fields[key] = b
			case "directory":
				fields[key] = model.Text([]byte(value))
			case "path", "path_prefix":
				fields[key] = model.Path(value)
			case "ref":
				fields[key] = model.RefName(value)
			default:
				fields[key] = value
			}
		}
	}
	if Request(name) == nil {
		return fail(invalid("unknown or missing operation: " + name))
	}
	if len(positional) > 0 {
		if len(positional) != 1 {
			return fail(invalid("expected one positional argument (quote search text)"))
		}
		key := "id"
		if name == "scan" {
			if config.Root != "" {
				return fail(invalid("duplicate root"))
			}
			config.Root = positional[0]
		} else if name == "search" {
			key = "text"
		} else if name != "inspect" && name != "related" && name != "open" {
			return fail(invalid("operation does not accept positionals"))
		}
		if _, ok := fields[key]; ok {
			return fail(invalid("duplicate selector"))
		}
		if name != "scan" {
			fields[key] = positional[0]
		}
	}
	var raw []byte
	if request != "" {
		if len(fields) > 0 {
			return fail(invalid("--request cannot be combined with request fields"))
		}
		raw = []byte(request)
		if request == "-" {
			var err error
			raw, err = io.ReadAll(io.LimitReader(in, 4<<20+1))
			if err != nil {
				return fail(err)
			}
			if len(raw) > 4<<20 {
				return fail(invalid("request exceeds 4 MiB"))
			}
		}
	} else {
		var err error
		raw, err = json.Marshal(fields)
		if err != nil {
			return fail(invalid(err.Error()))
		}
	}
	// A JSON request may supply the binding when no --root was given.
	if config.Root == "" {
		var r struct {
			Root string `json:"root"`
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			return fail(invalid(err.Error()))
		}
		config.Root = r.Root
	}
	if config.Root == "" && config.Host == "" {
		var err error
		config.Root, err = os.Getwd()
		if err != nil {
			return fail(err)
		}
	}
	var err error
	if config.Root != "" {
		config.Root, err = filepath.Abs(config.Root)
		if err != nil {
			return fail(err)
		}
	}
	if config.Index != "" {
		config.Index, err = filepath.Abs(config.Index)
		if err != nil {
			return fail(err)
		}
	}
	if factory == nil {
		return fail(&model.APIError{Code: model.Internal, Message: "operations factory unavailable"})
	}
	ops, close, err := factory(ctx, config)
	if err != nil {
		return fail(err)
	}
	readOnly := false
	if bound, ok := ops.(interface{ BoundConfig() (Config, bool) }); ok {
		config, readOnly = bound.BoundConfig()
	}
	result, err := Execute(ctx, ops, config.Root, name, raw, readOnly)
	if close != nil {
		if closeErr := close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		return fail(err)
	}
	if err = json.NewEncoder(out).Encode(result); err != nil {
		return fail(err)
	}
	return 0
}
