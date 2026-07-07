/*
Copyright © 2026 NAME HERE <EMAIL ADDRESS>

*/
package cmd

import (
	"fmt"

	"galacticaledge/bundle/builder"

	"github.com/spf13/cobra"
)

var (
	appName      string
	appIcon      string
	bundleGlibc  bool
	isolate      bool
	copySiblings bool
	copyDirs     []string
)

// buildCmd represents the build command
var buildCmd = &cobra.Command{
	Use:   "build",
	Short: "Build a program from a given binary",
	Run: func(cmd *cobra.Command, args []string) {
		if len(args) < 1 {
			fmt.Println("Please provide a binary to package")
			return
		}
		if len(args) > 1 {
			fmt.Printf("Error: unexpected extra argument(s) %v after binary path %q — did you mean to repeat --copy-dir for each directory?\n", args[1:], args[0])
			return
		}
		if err := builder.Bundle(args[0], builder.Options{
			Name:         appName,
			Icon:         appIcon,
			BundleGlibc:  bundleGlibc,
			Isolate:      isolate,
			CopySiblings: copySiblings,
			CopyDirs:     copyDirs,
		}); err != nil {
			fmt.Println("Error:", err)
		}
	},
}

func init() {
	rootCmd.AddCommand(buildCmd)
	buildCmd.Flags().StringVarP(&appName, "name", "n", "", "Name of the bundle")
	buildCmd.Flags().StringVarP(&appIcon, "icon", "i", "", "Icon of the bundle")
	buildCmd.Flags().BoolVar(&bundleGlibc, "bundle-libc", false, "Bundle glibc and the dynamic linker instead of relying on the host's")
	buildCmd.Flags().BoolVar(&isolate, "isolate", false, "Isolate the application into its own namespace")
	buildCmd.Flags().BoolVar(&copySiblings, "copy-siblings", false, "Copy all other files in the binary's source directory alongside it (needed by apps like Chromium/Brave that load resource files relative to their own executable)")
	buildCmd.Flags().StringArrayVar(&copyDirs, "copy-dir", nil, "Copy an extra directory into the bundle at the same absolute path (repeatable, e.g. --copy-dir /usr/share/foo --copy-dir /usr/lib/foo); for resource directories that don't live next to the binary")
	buildCmd.MarkFlagRequired("name")
	buildCmd.MarkFlagFilename("icon", "svg")
}
