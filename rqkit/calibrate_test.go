package rqkit_test

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit"
)

func TestCalibrateWritesTheThreeFieldsAndExitsZero(t *testing.T) {
	tt := one(pass("S1.R1"))
	tt.Manifest = manifestFor(tt)
	dir := t.TempDir()
	if code := rqkit.Run(tt, map[string]string{"RQ_OUT": dir}, []string{"calibrate"}); code != 0 {
		t.Fatalf("exit %d", code)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "calibration.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c map[string]float64
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	if len(c) != 3 || c["probe_ms"] <= 0 || c["reference_ms"] <= 0 {
		t.Fatalf("calibration: %s", raw)
	}
	if want := c["probe_ms"] / c["reference_ms"]; math.Abs(c["machine_speed_factor"]-want) > 0.01 {
		t.Fatalf("factor is not this machine's time divided by the reference time: %s", raw)
	}
}
