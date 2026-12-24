// Command launcher blocks one JSON event and echoes it with its arguments for the packaging test.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
)

func main() {
	var seen bytes.Buffer
	var event json.RawMessage
	err := json.NewDecoder(io.TeeReader(os.Stdin, &seen)).Decode(&event)
	var werr error
	if err == nil {
		out, _ := json.Marshal(struct {
			Permission string `json:"permission"`
			Args       []string
			Event      json.RawMessage
		}{"deny", os.Args[1:], event})
		_, werr = os.Stdout.Write(append(out, '\n'))
	}
	// The test reads this trace to tell a lost event from lost output.
	if path := os.Getenv("TRUSTGUARD_TEST_LAUNCHER_TRACE"); path != "" {
		if f, ferr := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); ferr == nil {
			fmt.Fprintf(f, "args=%q stdin(%s)=%q decode=%v stdout(%s) write=%v\n",
				os.Args[1:], mode(os.Stdin), seen.Bytes(), err, mode(os.Stdout), werr)
			f.Close()
		}
	}
	if err != nil || werr != nil {
		os.Exit(1)
	}
}

func mode(f *os.File) string {
	info, err := f.Stat()
	if err != nil {
		return err.Error()
	}
	return info.Mode().String()
}
