// Command parserdigest computes the canonical parser source digest.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/paralin/s2replay/internal/parserdigest"
)

func main() {
	write := flag.Bool("write", false, "rewrite identity.go with the computed digest")
	check := flag.Bool("check", false, "fail when identity.go holds a stale digest")
	flag.Parse()

	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "parserdigest: %v\n", err)
		os.Exit(1)
	}

	digest, err := parserdigest.Compute(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "parserdigest: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(digest)

	identityPath := filepath.Join(root, "identity.go")
	if *check {
		data, err := os.ReadFile(identityPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "parserdigest: %v\n", err)
			os.Exit(1)
		}
		if !strings.Contains(string(data), `ParserSourceDigest = "`+digest+`"`) {
			fmt.Fprintf(os.Stderr, "parserdigest: identity.go is stale (expected %s); run: go run ./scripts/parserdigest -write\n", digest)
			os.Exit(1)
		}
		return
	}
	if !*write {
		return
	}

	data, err := os.ReadFile(identityPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "parserdigest: %v\n", err)
		os.Exit(1)
	}
	text := string(data)
	start := strings.Index(text, `ParserSourceDigest = "`)
	if start < 0 {
		fmt.Fprintln(os.Stderr, "parserdigest: ParserSourceDigest declaration missing")
		os.Exit(1)
	}
	start += len(`ParserSourceDigest = "`)
	end := strings.Index(text[start:], `"`)
	if end < 0 {
		fmt.Fprintln(os.Stderr, "parserdigest: ParserSourceDigest value missing")
		os.Exit(1)
	}
	end += start
	text = text[:start] + digest + text[end:]
	if err := os.WriteFile(identityPath, []byte(text), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "parserdigest: %v\n", err)
		os.Exit(1)
	}
}
