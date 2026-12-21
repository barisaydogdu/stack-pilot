// Command fakedocker serves the fake Docker Engine for browser tests. It
// reads one JSON command per line and answers each with one JSON line.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"

	"stackpilot/internal/docker/dockertest"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: fakedocker SOCKET")
		os.Exit(2)
	}
	engine, err := dockertest.New(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer engine.Close()
	out := json.NewEncoder(os.Stdout)
	for lines := bufio.NewScanner(os.Stdin); lines.Scan(); {
		var c struct {
			Op, ID, Value, Text string
			Number              int
			Container           dockertest.Container
		}
		if err := json.Unmarshal(lines.Bytes(), &c); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		var result any = true
		switch c.Op {
		case "add":
			c.Container.ID = dockertest.ID(c.Number)
			result = engine.Add(c.Container)
		case "act":
			engine.Act(c.ID, c.Value)
		case "log":
			engine.Log(c.ID, c.Value, c.Text)
		case "get":
			container, ok := engine.Get(c.ID)
			result = map[string]any{"exists": ok, "state": container.State, "starts": container.Starts, "stops": container.Stops}
		case "down":
			engine.Down()
		case "up":
			if err := engine.Up(); err != nil {
				result = err.Error()
			}
		default:
			result = "unknown command"
		}
		_ = out.Encode(result)
	}
}
