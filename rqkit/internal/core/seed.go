package core

import (
	"fmt"
	"os"
)

func (t *T) Seed() string { return t.required("RQ_SEED") }

func (t *T) Nonce() string { return t.required("RQ_NONCE") }

func (t *T) required(name string) string {
	v := t.env[name]
	if v == "" {
		fmt.Fprintf(os.Stderr, "rqkit: %s is not set\n", name)
		ErrorPanic(t)
	}
	return v
}
