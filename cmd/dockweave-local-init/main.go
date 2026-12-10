// dockweave-local-init is the privileged/unprivileged init for a local agent.
// The supervisor starts it inside the agent's namespaces; it sets up bind
// mounts, Landlock/seccomp confinement, drops capabilities and starts the
// harness as a child (PID 1 reaps orphans).
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/ananta888/dockweave/internal/localruntime"
)

func main() {
	var r = os.Stdin
	if p := os.Getenv("DOCKWEAVE_INIT_SPEC"); p != "" {
		f, err := os.Open(p)
		if err != nil {
			fmt.Fprintf(os.Stderr, "dockweave-local-init: open spec: %v\n", err)
			os.Exit(1)
		}
		defer f.Close()
		r = f
	}
	var spec localruntime.InitSpec
	if err := json.NewDecoder(r).Decode(&spec); err != nil {
		fmt.Fprintf(os.Stderr, "dockweave-local-init: decode spec: %v\n", err)
		os.Exit(1)
	}
	code, err := localruntime.RunInit(spec)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dockweave-local-init: %v\n", err)
		os.Exit(1)
	}
	os.Exit(code)
}
