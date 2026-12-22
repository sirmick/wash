package demo
import "fmt"
func helper() {}
func caller() { helper(); fmt.Println("hi") }
