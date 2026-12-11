// Command specgen derives the API model embedded in the hikube binary from the
// OpenAPI document published by Hikube.
//
// The published document is kept verbatim under api/ so that API changes show
// up as a readable diff. Two thirds of it are per-operation error responses
// and examples the CLI never reads, so the embedded copy drops them and is
// minified: the binary is smaller and starts faster.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/piellick/hikube-cli/internal/ojson"
)

func main() {
	in := flag.String("in", "", "published OpenAPI document")
	out := flag.String("out", "", "trimmed document to write")
	flag.Parse()
	if err := run(*in, *out); err != nil {
		fmt.Fprintln(os.Stderr, "specgen:", err)
		os.Exit(1)
	}
}

func run(in, out string) error {
	data, err := os.ReadFile(in)
	if err != nil {
		return err
	}
	raw, err := ojson.Decode(data)
	if err != nil {
		return fmt.Errorf("%s: %w", in, err)
	}
	root, ok := raw.(*ojson.Map)
	if !ok {
		return fmt.Errorf("%s: not a JSON object", in)
	}

	// The error code tables of info.description are documentation, not model.
	if info, ok := get(root, "info"); ok {
		info.Delete("description")
	}
	for _, key := range []string{"securityDefinitions", "security", "externalDocs", "consumes", "produces"} {
		root.Delete(key)
	}

	paths, _ := get(root, "paths")
	operations := 0
	for _, path := range paths.Keys() {
		item, _ := get(paths, path)
		for _, method := range item.Keys() {
			op, ok := get(item, method)
			if !ok {
				continue
			}
			operations++
			responses, ok := get(op, "responses")
			if !ok {
				continue
			}
			for _, code := range append([]string(nil), responses.Keys()...) {
				if code != "200" {
					responses.Delete(code)
				}
			}
			if success, ok := get(responses, "200"); ok {
				success.Delete("description")
				success.Delete("examples")
			}
		}
	}
	if operations == 0 {
		return fmt.Errorf("%s: no operation found", in)
	}

	trimmed, err := ojson.Marshal(root, "")
	if err != nil {
		return err
	}
	trimmed = append(trimmed, '\n')
	if err := os.WriteFile(out, trimmed, 0o644); err != nil {
		return err
	}
	fmt.Printf("specgen: %d operations, %d -> %d bytes\n", operations, len(data), len(trimmed))
	return nil
}

func get(m *ojson.Map, key string) (*ojson.Map, bool) {
	v, _ := m.Get(key)
	o, ok := v.(*ojson.Map)
	return o, ok
}
