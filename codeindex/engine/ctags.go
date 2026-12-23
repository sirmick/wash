package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/sirmick/wash/codeindex/extract"
	"github.com/sirmick/wash/codeindex/model"
)

// The scanner owns a single interactive process. Only already acquired bytes
// and synthetic filenames cross the pipe, never checkout paths or options.
type tagger struct {
	cmd        *exec.Cmd
	input      io.WriteCloser
	output     *bufio.Scanner
	signature  string
	extensions map[string]string
}

var errTags = errors.New("Universal Ctags stream failed")

func startTags(ctx context.Context) *tagger {
	for _, name := range []string{"ctags-universal", "uctags", "ctags"} {
		path, err := exec.LookPath(name)
		if err != nil || !filepath.IsAbs(path) {
			continue
		}
		probe, cancel := context.WithTimeout(ctx, 2*time.Second)
		list, err := exec.CommandContext(probe, path, "--options=NONE", "--list-languages").Output()
		cancel()
		if err != nil {
			continue
		}
		langs := map[string]bool{}
		for _, line := range strings.Split(string(list), "\n") {
			langs[strings.TrimSpace(line)] = true
		}
		t := &tagger{extensions: map[string]string{}}
		args := []string{"--options=NONE", "--_interactive", "--fields=+nK", "--fields=-P", "--extras=-p"}
		for _, spec := range []struct{ lang, parser, ext string }{
			{"c", "C", "c"}, {"cpp", "C++", "cpp"}, {"rust", "Rust", "rs"},
			{"python", "Python", "py"}, {"bash", "Sh", "sh"}, {"java", "Java", "java"},
			{"scala", "Scala", "scala"}, {"verilog", "Verilog", "v"}, {"sv", "SystemVerilog", "sv"},
		} {
			if langs[spec.parser] {
				t.extensions[spec.lang] = spec.ext
				if spec.lang == "c" || spec.lang == "cpp" {
					args = append(args, "--kinds-"+spec.parser+"=+p")
				}
			}
		}
		if len(t.extensions) == 0 {
			continue
		}
		t.cmd = exec.CommandContext(ctx, path, args...)
		if t.input, err = t.cmd.StdinPipe(); err != nil {
			continue
		}
		out, err := t.cmd.StdoutPipe()
		if err != nil {
			t.input.Close()
			continue
		}
		t.output = bufio.NewScanner(out)
		if t.cmd.Start() != nil {
			continue
		}
		timer := time.AfterFunc(2*time.Second, func() { t.cmd.Process.Kill() })
		var hello struct {
			Type          string `json:"_type"`
			Name, Version string
		}
		ok := t.output.Scan() && json.Unmarshal(t.output.Bytes(), &hello) == nil && hello.Type == "program" && hello.Name == "Universal Ctags" && hello.Version != ""
		timer.Stop()
		if !ok {
			t.close()
			continue
		}
		t.signature = "ctags-2/" + hello.Version + "/" + string(model.HashContent(list))
		return t
	}
	return nil
}
func (t *tagger) close() {
	t.input.Close()
	t.cmd.Process.Kill()
	t.cmd.Wait()
}
func (t *tagger) tags(in model.FileInput) ([]extract.Tag, error) {
	lang := in.File.Language
	suffix := strings.ToLower(filepath.Ext(string(in.File.Path)))
	if lang == "verilog" && (suffix == ".sv" || suffix == ".svh") {
		lang = "sv"
	}
	ext := t.extensions[lang]
	if ext == "" || len(in.Content) == 0 {
		return nil, nil
	}
	filename := "input." + ext
	timer := time.AfterFunc(10*time.Second, func() { t.cmd.Process.Kill() })
	defer timer.Stop()
	if json.NewEncoder(t.input).Encode(map[string]any{"command": "generate-tags", "filename": filename, "size": len(in.Content)}) != nil {
		return nil, errTags
	}
	if _, err := t.input.Write(in.Content); err != nil {
		return nil, errTags
	}
	var tags []extract.Tag
	for t.output.Scan() {
		var m struct {
			Type string `json:"_type"`
			Path string
			extract.Tag
		}
		if json.Unmarshal(t.output.Bytes(), &m) != nil {
			return nil, errTags
		}
		switch m.Type {
		case "completed":
			return tags, nil
		case "tag":
			if m.Path != filename || len(tags) > len(in.Content) {
				return nil, errTags
			}
			tags = append(tags, m.Tag)
		default:
			return nil, errTags
		}
	}
	return nil, errTags
}
