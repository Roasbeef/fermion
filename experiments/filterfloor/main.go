// Command filterfloor measures, on a pinned window of mainnet blocks, how
// many bytes peer-served filter designs need for a wallet rescan.
package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	source := flag.String("source", "https://block-dn.org",
		"base URL of a block-dn server")
	dir := flag.String("data", "", "directory for the raw inputs")
	workers := flag.Int("workers", 6, "parallel downloads or digests")
	output := flag.String("out", "", "write the receipt to this file")
	flag.Parse()

	if *dir == "" || flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr,
			"usage: filterfloor -data DIR fetch|analyze")
		os.Exit(2)
	}

	var err error
	switch flag.Arg(0) {
	case "fetch":
		err = fetch(*source, *dir, *workers)
	case "analyze":
		err = analyze(*source, *dir, *output, *workers)
	default:
		err = fmt.Errorf("unknown command %q", flag.Arg(0))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
