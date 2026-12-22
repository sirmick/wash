//go:build tags
package main
import (
 "fmt"
 "strings"
 gts "github.com/odvcencio/gotreesitter"
 "github.com/odvcencio/gotreesitter/grammars"
)
func extract(path string,src []byte)Result{
 r:=Result{Path:path};e:=grammars.DetectLanguage(path);if e==nil{r.Error="unsupported";return r};r.Language=e.Name
 tree,err:=grammars.ParseFile(path,src);if err!=nil{r.Error=err.Error();return r};defer tree.Release()
 if tree.ParseStoppedEarly(){r.Error=fmt.Sprint("stopped: ",tree.ParseStopReason());return r};bad:=tree.RootNode().HasError();r.SyntaxErrors=&bad
 query:=grammars.ResolveTagsQuery(*e);if query==""{r.Error="no tags query";return r}
 q,err:=gts.NewQuery(query,tree.Language());if err!=nil{r.Error=err.Error();return r}
 for _,m:=range q.ExecuteNode(tree.RootNode(),tree.Language(),src){
  name:="";for _,c:=range m.Captures{if c.Name=="name"{name=c.Node.Text(src)}}
  if name==""{continue}
  for _,c:=range m.Captures{
   item:=Item{name,c.Name,int(c.Node.StartByte()),int(c.Node.EndByte())}
   if strings.HasPrefix(c.Name,"definition."){r.Definitions=append(r.Definitions,item)}
   if c.Name=="reference.call"{r.Calls=append(r.Calls,item)}
  }
 }
 return r
}
