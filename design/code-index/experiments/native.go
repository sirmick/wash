//go:build native
package main
import (
 "os"
 sitter "github.com/tree-sitter/go-tree-sitter"
 "github.com/1broseidon/cymbal/lang"
 "github.com/1broseidon/cymbal/parser"
)
func extract(path string,src []byte)Result{
 l:=lang.Default.LangForFile(path);r:=Result{Path:path,Language:l}
 if os.Getenv("PROBE_DIAGNOSTICS")=="1" {
  p:=sitter.NewParser();defer p.Close()
  language:=lang.Default.TreeSitter(l)
  if language!=nil {if err:=p.SetLanguage(language);err==nil{t:=p.Parse(src,nil);if t!=nil{defer t.Close();bad:=t.RootNode().HasError();r.SyntaxErrors=&bad}}}
 }
 p,err:=parser.ParseBytes(src,path,l);if err!=nil{r.Error=err.Error();return r}
 for _,d:=range p.Symbols{r.Definitions=append(r.Definitions,Item{d.Name,d.Kind,d.StartLine,d.EndLine})}
 for _,c:=range p.Refs{if c.Kind=="call"{r.Calls=append(r.Calls,Item{c.Name,c.Kind,c.Line,c.Line})}}
 for _,i:=range p.Imports{r.Imports=append(r.Imports,i.RawPath)}
 return r
}
