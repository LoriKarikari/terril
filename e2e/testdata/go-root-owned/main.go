package main

import (
	"fmt"
	"net/http"
	"os"
)

func main() {
	exe, _ := os.Executable()
	state := "the binary is read-only"
	if err := os.Chmod(exe, 0o777); err == nil {
		state = "the app can change its own binary"
	}
	http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, state) })
	http.ListenAndServe(":"+os.Getenv("PORT"), nil)
}
