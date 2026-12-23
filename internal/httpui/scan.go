package httpui

import (
	"encoding/csv"
	"fmt"
	"math"
	"net/http"
	"strconv"

	"gaussian/internal/input"
	"gaussian/internal/jobs"
)

type pointValue struct {
	jobs.ScanPoint
	Relative *float64 `json:"relative_energy"`
}

type scanSnapshot struct {
	State      string       `json:"state"`
	Scan       *input.Scan  `json:"scan"`
	Unit       string       `json:"coordinate_unit"`
	EnergyUnit string       `json:"energy_unit"`
	Mode       string       `json:"reference_mode"`
	Reference  *float64     `json:"reference_energy_eh"`
	RefPoint   *int         `json:"reference_point_index"`
	Points     []pointValue `json:"points"`
}

func (s *Server) scanData(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !jobs.ValidID(id) {
		s.storeError(w, r, jobs.ErrMissing)
		return
	}
	receipt, err := s.store.Job(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if receipt.Scan == nil {
		s.storeError(w, r, jobs.ErrMissing)
		return
	}
	points, err := s.store.Points(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	snapshot, err := scanEnergies(r, receipt, points)
	if err != nil {
		s.reject(w, r, 400, "scan_reference", err)
		return
	}
	if r.PathValue("format") == "scan.csv" {
		writeScanCSV(w, snapshot)
		return
	}
	writeJSON(w, 200, snapshot)
}

func scanEnergies(r *http.Request, job jobs.Receipt, points []jobs.ScanPoint) (scanSnapshot, error) {
	q := r.URL.Query()
	unit, mode := q.Get("energy_unit"), q.Get("reference_mode")
	if unit == "" {
		unit = "kj_mol"
	}
	factor := 2625.4996394799 // CODATA 2022 Hartree energy in kJ/mol
	switch unit {
	case "kj_mol":
	case "kcal_mol":
		factor /= 4.184
	default:
		return scanSnapshot{}, fmt.Errorf("未対応のエネルギー単位")
	}
	if mode == "" {
		mode = "minimum"
	}
	result := scanSnapshot{State: job.State, Scan: job.Scan, Unit: job.Scan.Unit(), EnergyUnit: unit,
		Mode: mode, Points: make([]pointValue, 0, len(points))}
	switch mode {
	case "minimum", "first":
		for _, p := range points {
			if result.Reference == nil || (mode == "minimum" && p.Energy < *result.Reference) {
				result.Reference, result.RefPoint = &p.Energy, &p.Index
			}
		}
	case "point":
		index, err := strconv.Atoi(q.Get("reference_point_index"))
		if err != nil || index < 0 || index >= len(points) || points[index].Index != index {
			return scanSnapshot{}, fmt.Errorf("基準点には収束済み点を指定してください")
		}
		result.Reference, result.RefPoint = &points[index].Energy, &points[index].Index
	case "manual":
		energy, err := strconv.ParseFloat(q.Get("reference_eh"), 64)
		if err != nil || math.IsNaN(energy) || math.IsInf(energy, 0) {
			return scanSnapshot{}, fmt.Errorf("基準エネルギーをHartreeで指定してください")
		}
		result.Reference = &energy
	default:
		return scanSnapshot{}, fmt.Errorf("未対応のゼロ基準")
	}
	for _, p := range points {
		entry := pointValue{ScanPoint: p}
		if result.Reference != nil {
			relative := (p.Energy - *result.Reference) * factor
			if math.IsInf(relative, 0) {
				return scanSnapshot{}, fmt.Errorf("相対エネルギーが数値範囲を超えました")
			}
			entry.Relative = &relative
		}
		result.Points = append(result.Points, entry)
	}
	return result, nil
}

func writeScanCSV(w http.ResponseWriter, data scanSnapshot) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="scan.csv"`)
	number := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	ref, refPoint := "", ""
	if data.Reference != nil {
		ref = number(*data.Reference)
	}
	if data.RefPoint != nil {
		refPoint = strconv.Itoa(*data.RefPoint)
	}
	writer := csv.NewWriter(w)
	_ = writer.Write([]string{"point_index", "target_" + data.Unit, "actual_" + data.Unit, "energy_eh", "relative_" + data.EnergyUnit,
		"state", "reference_mode", "reference_point_index", "reference_energy_eh"})
	for i := 0; i <= data.Scan.Steps; i++ {
		row := []string{strconv.Itoa(i), number(data.Scan.Target(i)), "", "", "", "pending", data.Mode, refPoint, ref}
		if i < len(data.Points) {
			p := data.Points[i]
			row[2], row[3], row[5] = number(p.Actual), number(p.Energy), "converged"
			if p.Relative != nil {
				row[4] = number(*p.Relative)
			}
		} else if data.State == "cancelled" {
			row[5] = "cancelled"
		} else if data.State == "failed" || data.State == "interrupted" {
			row[5] = "not_run"
			if i == len(data.Points) {
				row[5] = data.State
			}
		}
		_ = writer.Write(row)
	}
	writer.Flush()
}

func (s *Server) pointStructure(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || !jobs.ValidID(id) || index < 0 || index >= input.MaxScanPoints {
		s.storeError(w, r, jobs.ErrMissing)
		return
	}
	point, err := s.store.Point(r.Context(), id, index)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if r.PathValue("format") == "structure.xyz" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="scan-point.xyz"`)
		_, _ = fmt.Fprintf(w, "%d\nScan point %d, energy %.15g Hartree, angstrom\n", len(point.Atoms), index, point.Energy)
		for _, atom := range point.Atoms {
			_, _ = fmt.Fprintf(w, "%s %.15g %.15g %.15g\n", atom.Element, atom.XYZ[0], atom.XYZ[1], atom.XYZ[2])
		}
		return
	}
	writeJSON(w, 200, point)
}
