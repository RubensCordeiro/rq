//go:build hang

package main

import (
	"os"
	"time"
)

// A Check cannot hang the Tester, because rqkit gives up on it after its timeout.
func init() {
	for os.Getenv("RQ_STAGES") == "S1" {
		time.Sleep(time.Hour)
	}
}
