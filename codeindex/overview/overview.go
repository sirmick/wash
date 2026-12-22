// Package overview derives evidence-backed components and entrypoints from indexed facts.
package overview

import (
	"bytes"
	"encoding/json"
	"github.com/sirmick/wash/codeindex/model"
	"path"
	"regexp"
	"sort"
	"strings"
)

const Version = "overview-v1"

var cmake = regexp.MustCompile(`(?im)^[\t ]*(add_library|add_executable)\s*\(\s*([^\s)]+)`)
var section = regexp.MustCompile(`(?m)^\s*\[([^\]]+)\]`)

// Build is pure and leaves root/revision metadata to the caller. Component IDs use
// domain overview.component and tuple (version, file ID, kind, declared name).
func Build(files []model.FileFacts) model.OverviewResult {
	out := model.OverviewResult{Components: []model.Component{}, EntryPoints: []model.EntryPoint{}}
	seenComponents := map[model.ID]bool{}
	for _, f := range files {
		var text []byte
		chunks := append([]model.TextChunk(nil), f.Chunks...)
		sort.Slice(chunks, func(i, j int) bool { return chunks[i].Range.Start.Byte < chunks[j].Range.Start.Byte })
		for _, c := range chunks {
			text = append(text, c.Text...)
		}
		evidence := []model.ID{f.File.ID}
		for _, c := range chunks {
			evidence = append(evidence, c.ID)
		}
		sort.Slice(evidence, func(i, j int) bool { return evidence[i] < evidence[j] })
		add := func(kind, name string) {
			id := model.FactID("overview.component", Version, string(f.File.ID), kind, name)
			if seenComponents[id] {
				return
			}
			seenComponents[id] = true
			out.Components = append(out.Components, model.Component{ID: id, Kind: kind, Name: name, Files: []model.ID{f.File.ID}, Evidence: append([]model.ID(nil), evidence...)})
		}
		base := path.Base(string(f.File.Path))
		dir := path.Dir(string(f.File.Path))
		switch base {
		case "go.mod":
			fields := strings.Fields(string(text))
			for i, v := range fields {
				if v == "module" && i+1 < len(fields) {
					add("go-module", fields[i+1])
					break
				}
			}
		case "Cargo.toml":
			for _, block := range strings.Split(string(text), "[[bin]]")[1:] {
				block = strings.Split(block, "[")[0]
				name := tomlValue(block, "name")
				target := tomlValue(block, "path")
				add("rust-bin", name+" -> "+target)
			}
			for _, m := range section.FindAllSubmatch(text, -1) {
				s := string(m[1])
				if s == "workspace" {
					add("rust-workspace", dir)
				}
				if s == "package" {
					add("rust-package", dir)
				}
				if s == "lib" {
					add("rust-library", dir)
				}
			}
			if bytes.Contains(text, []byte("[[bin]]")) {
				add("rust-bin-declaration", dir)
			}
		case "pyproject.toml":
			if _, scripts, ok := strings.Cut(string(text), "[project.scripts]"); ok {
				scripts = strings.Split(scripts, "[")[0]
				for _, line := range strings.Split(scripts, "\n") {
					if name, target, ok := strings.Cut(line, "="); ok {
						add("python-console-script", strings.TrimSpace(name)+" -> "+strings.Trim(strings.TrimSpace(target), "\"'"))
					}
				}
			}
			if bytes.Contains(text, []byte("[project.scripts]")) {
				add("python-console-scripts", dir)
			}
			if bytes.Contains(text, []byte("[project]")) {
				add("python-project", dir)
			}
		case "package.json":
			var p struct {
				Name string          `json:"name"`
				Bin  json.RawMessage `json:"bin"`
				Main string          `json:"main"`
			}
			if json.Unmarshal(text, &p) == nil {
				if p.Name != "" {
					add("npm-package", p.Name)
				}
				var bins map[string]string
				if json.Unmarshal(p.Bin, &bins) == nil {
					keys := []string{}
					for k := range bins {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					for _, k := range keys {
						add("npm-bin", k+" -> "+bins[k])
					}
				} else {
					var bin string
					if json.Unmarshal(p.Bin, &bin) == nil && bin != "" {
						add("npm-bin", p.Name+" -> "+bin)
					}
				}
				if p.Main != "" {
					add("npm-library", p.Main)
				}
			}
		case "CMakeLists.txt":
			for _, m := range cmake.FindAllSubmatch(text, -1) {
				add(strings.ToLower(string(m[1])), string(m[2]))
			}
		}
		if f.File.Language == "go" && bytes.Contains(text, []byte("filepath.Base(os.Args[0])")) && bytes.Contains(text, []byte("switch name")) {
			add("argv0-dispatch", string(f.File.Path))
		}
		if f.File.Language == "rust" && bytes.Contains(text, []byte("#![no_main]")) {
			add("rust-no-main", string(f.File.Path))
		}
		for _, d := range f.Definitions {
			kind := ""
			condition := ""
			if d.Name == "main" && d.Kind == "function" {
				switch f.File.Language {
				case "go":
					if regexp.MustCompile(`(?m)^package\s+main\b`).Match(text) {
						kind = "go-main"
					}
				case "rust":
					if !bytes.Contains(text, []byte("#![no_main]")) {
						kind = "rust-main"
						condition = "build configuration not evaluated"
					}
				case "c", "cpp":
					kind = "native-main"
					condition = "build configuration not evaluated"
				}
			}
			if d.Name == "_start" && f.File.Language == "rust" && bytes.Contains(text, []byte("#![no_main]")) {
				kind = "rust-start"
				condition = "no_main; target configuration not evaluated"
			}
			if kind != "" {
				out.EntryPoints = append(out.EntryPoints, model.EntryPoint{Definition: d.ID, Kind: kind, Condition: condition, Provenance: model.Provenance{Method: "declared-syntax", Version: Version, Evidence: []model.ID{d.ID}}})
			}
		}
	}
	sort.Slice(out.Components, func(i, j int) bool { return out.Components[i].ID < out.Components[j].ID })
	sort.Slice(out.EntryPoints, func(i, j int) bool { return out.EntryPoints[i].Definition < out.EntryPoints[j].Definition })
	return out
}

func tomlValue(block, key string) string {
	r := regexp.MustCompile(`(?m)^\s*` + key + `\s*=\s*["']([^"']+)`)
	m := r.FindStringSubmatch(block)
	if len(m) > 1 {
		return m[1]
	}
	return ""
}
