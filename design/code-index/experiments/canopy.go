//go:build !native && !tags
package main
import (
 "fmt"
 "github.com/odvcencio/gotreesitter/grammars"
 "m31labs.dev/canopy/pkg/facts"
)
func extract(path string,src []byte)Result{
 r:=Result{Path:path}; e:=grammars.DetectLanguage(path);if e==nil{r.Error="unsupported";return r};r.Language=e.Name
 tree,err:=grammars.ParseFile(path,src);if err!=nil{r.Error=err.Error();return r};defer tree.Release()
 if tree.ParseStoppedEarly(){r.Error=fmt.Sprint("stopped: ",tree.ParseStopReason());return r}
 bad:=tree.RootNode().HasError();r.SyntaxErrors=&bad
 prog,err:=facts.NewFactProgram(tree.Language(),facts.FactAll);if err!=nil{r.Error=err.Error();return r}
 f:=prog.ExtractBound(tree)
 for _,d:=range f.Definitions{r.Definitions=append(r.Definitions,Item{d.Name,d.Kind,int(d.StartByte),int(d.EndByte)})}
 for _,c:=range f.Calls{r.Calls=append(r.Calls,Item{c.Name,c.Kind,int(c.StartByte),int(c.EndByte)})}
 for _,i:=range f.Imports{r.Imports=append(r.Imports,i.Path)}
 return r
}
