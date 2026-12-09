package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/ananta888/dockweave/internal/localruntime"
)

func localCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "local", Short: "Local execution backend (no Docker) utilities"}

	var isolation string
	var strict bool
	check := &cobra.Command{
		Use:   "check",
		Short: "Probe host capabilities for the local backend",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			c := localruntime.Detect()
			if jsonOut {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				_ = enc.Encode(c)
			} else {
				fmt.Printf("KERNEL\t%s\n", c.Kernel)
				fmt.Printf("ROOTFUL\t%v\n", c.Rootful)
				fmt.Printf("USERNS\t%v (max=%d)\n", c.UserNamespaces, c.MaxUserNamespaces)
				fmt.Printf("SUBUID/SUBGID\t%v/%v\n", c.SubUID, c.SubGID)
				fmt.Printf("NEWUIDMAP/NEWGIDMAP\t%v/%v\n", c.NewUIDMap, c.NewGIDMap)
				fmt.Printf("CGROUP_V2\t%v (%v)\n", c.CgroupV2, c.CgroupControllers)
				fmt.Printf("LANDLOCK_ABI\t%d\n", c.LandlockABI)
				fmt.Printf("SECCOMP\t%v\n", c.Seccomp)
				fmt.Printf("NETNS_TOOLS\t%v\n", c.Tools)
				for _, w := range c.Warnings {
					fmt.Printf("WARNING\t%s\n", w)
				}
			}
			if err := c.Ready(isolation); err != nil {
				if strict {
					fail(fmt.Errorf("local backend %s not ready: %w", isolation, err))
				}
				fmt.Fprintf(os.Stderr, "not ready (%s): %v\n", isolation, err)
				return
			}
			fmt.Printf("READY\t%s\n", isolation)
		},
	}
	check.Flags().StringVar(&isolation, "isolation", "rootful", "isolation level to check (rootful|rootless)")
	check.Flags().BoolVar(&strict, "strict", false, "exit non-zero when the requested level is not ready")

	cmd.AddCommand(check)
	return cmd
}
