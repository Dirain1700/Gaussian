package jobs

import (
	"bytes"
	"errors"
	"testing"

	"gaussian/internal/input"
)

func TestScanHessianUpdateIsPartOfSavedConditions(t *testing.T) {
	draft := Draft{Profile: StagedProfile, Input: &input.Draft{Stage: "scan"}}
	legacy, err := draft.Calculation("")
	if err != nil {
		t.Fatal(err)
	}
	bfgs := Confirmation{ScanHessianUpdate: ScanHessianBFGS}
	if err := bfgs.NormalizeScanHessianUpdate("scan"); err != nil {
		t.Fatal(err)
	}
	standard, err := draft.Calculation(bfgs.ScanHessianUpdate)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(legacy, standard) || bytes.Contains(standard, []byte(`"scan_hessian_update"`)) {
		t.Fatalf("the default no longer preserves the legacy calculation bytes: %s", standard)
	}

	none := Confirmation{ScanHessianUpdate: ScanHessianNone}
	if err := none.NormalizeScanHessianUpdate("scan"); err != nil {
		t.Fatal(err)
	}
	override, err := draft.Calculation(none.ScanHessianUpdate)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(override, []byte(`"scan_hessian_update":"none"`)) {
		t.Fatalf("the override is missing from the saved calculation: %s", override)
	}
	if err := none.NormalizeScanHessianUpdate("freq"); !errors.Is(err, ErrScanHessianUpdate) {
		t.Fatalf("non-Scan job accepted a Scan-only option: %v", err)
	}
	unknown := Confirmation{ScanHessianUpdate: "powell"}
	if err := unknown.NormalizeScanHessianUpdate("scan"); !errors.Is(err, ErrScanHessianUpdate) {
		t.Fatalf("unlisted optimizer option was accepted: %v", err)
	}
}
