// Command launcher echoes its invocation and one JSON event for the packaging test.
package main

import (
	"encoding/json"
	"os"
)

func main() {
	var event json.RawMessage
	if err := json.NewDecoder(os.Stdin).Decode(&event); err != nil {
		os.Exit(1)
	}
	json.NewEncoder(os.Stdout).Encode(struct {
		Args  []string
		Event json.RawMessage
	}{os.Args[1:], event})
}
