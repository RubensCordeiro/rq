//go:build e2e

package stack_test

import (
	"context"
	"os"
	"testing"

	"github.com/RubensCordeiro/rq/internal/stack"
)

func TestRealEndpoint(t *testing.T) {
	endpoint, err := stack.Endpoint(context.Background(), os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("endpoint %s", endpoint)
}
