// Offline comparison only. Neither ATOL nor Windows is needed on this host.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/annv1980/rosli-atol-agent/internal/relay"
)

func main() {
	if len(os.Args) != 1 {
		os.Exit(2)
	}
	result, err := relay.CompareTrainingRoll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if json.NewEncoder(os.Stdout).Encode(result) != nil {
		os.Exit(1)
	}
}
