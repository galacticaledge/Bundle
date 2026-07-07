package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("Please provide a path to a .app bundle")
		os.Exit(1)
	}

	bundle := os.Args[1]

	bundleInfo, err := os.Stat(bundle)
	if err == nil && bundleInfo.IsDir() && strings.HasSuffix(bundle, ".app") {
		runApp := exec.Command(bundle+"/AppRun", os.Args[2:]...)

		runApp.Stdin = os.Stdin
		runApp.Stdout = os.Stdout
		runApp.Stderr = os.Stderr

		if err := runApp.Run(); err != nil {
			fmt.Printf("%s", err)
			os.Exit(1)
		}
	}
}
