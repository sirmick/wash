// Package overview derives evidence-backed components and entrypoints from indexed facts.
package overview

import (
	"encoding/json"
	"github.com/BurntSushi/toml"
	"github.com/sirmick/wash/codeindex/model"
	"path"
	"sort"
)

const Version = "overview-v4"

// Build is pure and leaves root/revision metadata to the caller. Component IDs use
// domain overview.component and tuple (version, file ID, kind, declared name).
func Build(files []model.FileFacts) model.OverviewResult {
	out := model.OverviewResult{Components: []model.Component{}, EntryPoints: []model.EntryPoint{}}
	targets := rustTargets(files)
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
			if name := moduleName(text); name != "" {
				add("go-module", name)
			}
		case "Cargo.toml":
			if c, ok := cargo(text); ok {
				if c.Workspace != nil {
					add("rust-workspace", dir)
				}
				if c.Package != nil {
					add("rust-package", dir)
				}
				if c.Lib != nil {
					add("rust-library", dir)
				}
				for _, bin := range c.Bin {
					if bin.Name != "" || bin.Path != "" {
						add("rust-bin", bin.Name+" -> "+bin.Path)
					}
				}
			}
		case "pyproject.toml":
			var p struct {
				Project struct {
					Name    string
					Scripts map[string]string
				}
			}
			if _, err := toml.Decode(string(text), &p); err == nil {
				if p.Project.Name != "" {
					add("python-project", p.Project.Name)
				}
				for name, target := range p.Project.Scripts {
					add("python-console-script", name+" -> "+target)
				}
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
			for _, c := range cmakeDeclarations(string(text)) {
				add(c[0], c[1])
			}
		}
		var rustTop, goTop map[int64]bool
		var noMain, dispatch bool
		var build string
		if f.File.Language == "rust" {
			noMain, rustTop = rustSyntax(text)
			if noMain {
				add("rust-no-main", string(f.File.Path))
			}
		}
		if f.File.Language == "go" {
			goTop, build, dispatch = goSyntax(text)
			if dispatch {
				add("argv0-dispatch", string(f.File.Path))
			}
		}
		scopes := map[model.ID]string{}
		for _, sc := range f.Scopes {
			scopes[sc.ID] = sc.Kind
		}
		for _, d := range f.Definitions {
			kind, condition := "", ""
			ev := []model.ID{d.ID, f.File.ID}
			if d.Name == "main" && d.Kind == "function" {
				switch f.File.Language {
				case "go":
					if goTop[d.Range.Start.Byte] {
						kind = "go-main"
						condition = joinConditions(build, "build configuration not evaluated")
						if tags := filenameBuildTags(string(f.File.Path)); tags != "" {
							condition = joinConditions(condition, "filename build tags="+tags+" ("+FilenamePlatformVersion+"; not evaluated)")
						}
					}
				case "rust":
					if !noMain && rustTop[d.Range.Start.Byte] && len(targets[string(f.File.Path)]) > 0 {
						kind = "rust-main"
						condition = "manifest bin candidate; build configuration not evaluated"
						ev = append(ev, targets[string(f.File.Path)]...)
					}
				case "c", "cpp":
					if scopes[d.Scope] == "file" {
						kind = "native-main-candidate"
						condition = "translation-unit main; target membership not evaluated"
					}
				}
			}
			if d.Name == "_start" && noMain && rustTop[d.Range.Start.Byte] {
				kind = "rust-start-candidate"
				condition = "no_main; linker target not evaluated"
			}

			if kind != "" {
				role := entryRole(string(f.File.Path))
				method := "declared-syntax"
				basis := "unclassified"
				if role != "unknown" {
					basis = "path-heuristic"
					method += "+path-role-heuristic"
					kind += "-test-example-candidate"
				}
				condition = joinConditions(condition, "role="+role, "role_basis="+basis)
				if f.File.Language == "go" && filenameBuildTags(string(f.File.Path)) != "" {
					method += "+filename-build-tags"
				}
				sort.Slice(ev, func(i, j int) bool { return ev[i] < ev[j] })
				out.EntryPoints = append(out.EntryPoints, model.EntryPoint{Definition: d.ID, Kind: kind, Condition: condition, Provenance: model.Provenance{Method: method, Version: Version, Evidence: ev}})
			}
		}
	}

	sort.Slice(out.Components, func(i, j int) bool { return out.Components[i].ID < out.Components[j].ID })
	sort.Slice(out.EntryPoints, func(i, j int) bool { return out.EntryPoints[i].Definition < out.EntryPoints[j].Definition })
	return out
}
