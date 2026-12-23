package httpui

import (
	"math"
	"net/http/httptest"
	"strings"
	"testing"

	"gaussian/internal/input"
	"gaussian/internal/jobs"
)

func TestScanRelativeEnergiesAndCSVKeepMissingData(t *testing.T) {
	job := jobs.Receipt{State: "interrupted", Scan: &input.Scan{Kind: "B", Start: .74, Step: .01, Steps: 2}}
	points := []jobs.ScanPoint{{Index: 0, Target: .74, Actual: .74, Energy: -1.0}, {Index: 1, Target: .75, Actual: .75, Energy: -1.01}}
	r := httptest.NewRequest("GET", "/?reference_mode=point&reference_point_index=0&energy_unit=kcal_mol", nil)
	snapshot, err := scanEnergies(r, job, points)
	if err != nil || snapshot.Reference == nil || *snapshot.Reference != -1 || len(snapshot.Points) != 2 {
		t.Fatalf("%+v: %v", snapshot, err)
	}
	relative := snapshot.Points[1].Relative
	if relative == nil || math.Abs(*relative+6.27509474) > 1e-7 {
		t.Fatalf("relative: %v", relative)
	}
	w := httptest.NewRecorder()
	writeScanCSV(w, snapshot)
	if !strings.Contains(w.Body.String(), "2,0.76,,,,interrupted,point,0,-1") {
		t.Fatal(w.Body.String())
	}
	snapshot.State = "cancelled"
	w = httptest.NewRecorder()
	writeScanCSV(w, snapshot)
	if !strings.Contains(w.Body.String(), "2,0.76,,,,cancelled,point,0,-1") ||
		!strings.Contains(w.Body.String(), "0,0.74,0.74,-1,0,converged,point,0,-1") {
		t.Fatal(w.Body.String())
	}
	r = httptest.NewRequest("GET", "/?reference_mode=point&reference_point_index=2", nil)
	if _, err := scanEnergies(r, job, points); err == nil {
		t.Fatal("accepted a missing reference point")
	}
}
