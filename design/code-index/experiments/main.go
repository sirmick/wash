package main

import (
 "encoding/json"
 "flag"
 "fmt"
 "os"
 "path/filepath"
 "sort"
 "sync"
)

type Item struct { Name string `json:"name"`; Kind string `json:"kind"`; Start int `json:"start"`; End int `json:"end"` }
type Result struct {
 Path string `json:"path"`; Language string `json:"language"`; Error string `json:"error,omitempty"`
 SyntaxErrors *bool `json:"syntax_errors,omitempty"`
 Definitions []Item `json:"definitions"`; Calls []Item `json:"calls"`; Imports []string `json:"imports"`
}
func normalized(r Result) Result {
 if r.Definitions==nil { r.Definitions=[]Item{} }; if r.Calls==nil { r.Calls=[]Item{} }; if r.Imports==nil {r.Imports=[]string{}}
 less:=func(a,b Item)bool { if a.Start!=b.Start{return a.Start<b.Start};if a.Name!=b.Name{return a.Name<b.Name}; if a.Kind!=b.Kind{return a.Kind<b.Kind}; return a.End<b.End }
 sort.Slice(r.Definitions,func(i,j int)bool{return less(r.Definitions[i],r.Definitions[j])})
 sort.Slice(r.Calls,func(i,j int)bool{return less(r.Calls[i],r.Calls[j])});sort.Strings(r.Imports);return r
}
func safeParse(path string) (r Result) {
 r.Path=filepath.ToSlash(path)
 defer func(){if p:=recover();p!=nil{r.Error=fmt.Sprint("panic: ",p)}}()
 src,err:=os.ReadFile(path);if err!=nil{r.Error=err.Error();return}; return extract(path,src)
}
func main(){
 workers:=flag.Int("workers",1,"workers");flag.Parse();if *workers<1 {panic("workers must be positive")}
 paths:=flag.Args();results:=make([]Result,len(paths));jobs:=make(chan int);var wg sync.WaitGroup
 for w:=0;w<*workers;w++{wg.Add(1);go func(){defer wg.Done();for i:=range jobs{results[i]=normalized(safeParse(paths[i]))}}()}
 for i:=range paths{jobs<-i};close(jobs);wg.Wait();sort.Slice(results,func(i,j int)bool{return results[i].Path<results[j].Path})
 if err:=json.NewEncoder(os.Stdout).Encode(results);err!=nil{panic(err)}
}
