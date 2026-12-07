//go:build wasip1 && wasm

package main

import (
	"context"
	"fmt"
	"github.com/QuincySx/Alva/platform/sandbox/guest"
	"os"
)

func main() {
	answer, err := guest.Run(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Print(answer)
}
