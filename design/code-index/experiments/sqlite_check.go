//go:build sqlite
package main
import("database/sql";_ "modernc.org/sqlite")
func init(){d,e:=sql.Open("sqlite",":memory:");if e!=nil{panic(e)};defer d.Close();_,e=d.Exec("CREATE VIRTUAL TABLE source USING fts5(text); INSERT INTO source VALUES ('symbol graph')");if e!=nil{panic(e)};var n int;if e=d.QueryRow("SELECT count(*) FROM source WHERE source MATCH 'graph'").Scan(&n);e!=nil||n!=1{panic("FTS5 probe failed")}}
