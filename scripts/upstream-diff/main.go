// Command upstream-diff summarizes changes to the data that the CLI embeds from meta.upsun.com (the image registry,
// the Flex config schema and the API's OpenAPI spec), comparing the working tree with a Git ref. It writes a pull
// request title and body to the files given as arguments, if anything changed.
//
// Run it from the repository root, after `make update-registry update-schema update-openapi-spec`.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const (
	registryFile = "pkg/registry/registry.json"
	schemaFile   = "internal/schema/upsun-config-schema.json"
	specFile     = "pkg/mockapi/openapi.json"
)

func main() {
	base := flag.String("base", "HEAD", "the Git ref to compare with")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s [-base REF] TITLE_FILE BODY_FILE\n", os.Args[0])
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 2 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*base, flag.Arg(0), flag.Arg(1)); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(base, titleFile, bodyFile string) error {
	var (
		names    []string
		sections []string
	)
	for _, f := range []struct {
		path, name string
		summarize  func(oldData, newData []byte) (string, error)
	}{
		{registryFile, "image registry", summarizeRegistry},
		{schemaFile, "config schema", summarizeSchema},
		{specFile, "OpenAPI spec", summarizeSpec},
	} {
		old, err := gitShow(base, f.path)
		if err != nil {
			return err
		}
		cur, err := os.ReadFile(f.path)
		if err != nil {
			return err
		}
		if bytes.Equal(old, cur) {
			continue
		}
		section, err := f.summarize(old, cur)
		if err != nil {
			return fmt.Errorf("%s: %w", f.path, err)
		}
		names = append(names, f.name)
		sections = append(sections, section)
	}
	if len(names) == 0 {
		fmt.Println("Up to date")
		return nil
	}

	title := "chore: update " + joinNames(names) + " from upstream"
	body := "Updates the data embedded from meta.upsun.com.\n\n" + strings.Join(sections, "")
	if err := os.WriteFile(titleFile, []byte(title+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(bodyFile, []byte(body), 0o600); err != nil {
		return err
	}
	fmt.Println(title)
	return nil
}

func gitShow(ref, path string) ([]byte, error) {
	out, err := exec.Command("git", "show", ref+":"+path).Output() //nolint:gosec // The ref is a flag.
	if err != nil {
		return nil, fmt.Errorf("git show %s:%s: %w", ref, path, err)
	}
	return out, nil
}

// joinNames joins names as an English list: "a", "a and b", "a, b and c".
func joinNames(names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
