package main

import (
	"bufio"
	"encoding/json"
	"log"
	"os"
)

var version = "0.1.0"

func main() {
	log.SetOutput(os.Stderr)
	handler := NewHandler()
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	enc := json.NewEncoder(os.Stdout)

	for scanner.Scan() {
		var req Request
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			enc.Encode(Response{Error: "invalid request: " + err.Error()})
			continue
		}

		var resp Response
		switch req.Action {
		case "ping":
			resp = Response{OK: true, Version: version}
		case "fetch":
			records, err := handler.Fetch(req)
			if err != nil {
				resp = Response{Error: err.Error()}
			} else {
				resp = Response{OK: true, Records: records}
			}
		case "shutdown":
			handler.Close()
			os.Exit(0)
		default:
			resp = Response{Error: "unknown action: " + req.Action}
		}
		enc.Encode(resp)
	}
}
