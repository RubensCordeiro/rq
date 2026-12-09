package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: render <code> [name=value ...]")
		os.Exit(2)
	}
	code := os.Args[1]
	entry, _ := results.BuiltinEntry(code)
	kinds := entry.Params
	params := map[string]any{}
	for _, kv := range os.Args[2:] {
		name, raw, ok := strings.Cut(kv, "=")
		if !ok {
			fmt.Fprintf(os.Stderr, "bad argument %q, want name=value\n", kv)
			os.Exit(2)
		}
		var v any = raw
		var err error
		switch kinds[name] {
		case "int", "ms", "bytes":
			v, err = strconv.ParseInt(raw, 10, 64)
		case "num", "pct":
			v, err = strconv.ParseFloat(raw, 64)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "parameter %s: %v\n", name, err)
			os.Exit(1)
		}
		params[name] = v
	}
	out, err := results.Render(results.Catalog{}, code, params, "en")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(out)
}
