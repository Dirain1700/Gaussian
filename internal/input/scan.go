package input

import (
	"math"
	"strconv"
	"strings"
)

// Scan describes one relaxed internal coordinate, with Gaussian's 1-based atoms.
type Scan struct {
	Kind  string  `json:"kind"`
	Atoms []int   `json:"atoms"`
	Steps int     `json:"steps"`
	Step  float64 `json:"step"`
	Start float64 `json:"start"`
}

func (s Scan) Target(index int) float64 { return s.Start + float64(index)*s.Step }

func (s Scan) Unit() string {
	if s.Kind == "B" {
		return "angstrom"
	}
	return "degree"
}

const MaxScanPoints = 10000

func (p *parser) scan(d *Draft) error {
	f := strings.Fields(strings.ToUpper(p.line()))
	if len(f) > 0 && (f[0] == "B" || f[0] == "A" || f[0] == "D") {
		kind := f[0]
		f = f[1:]
		if len(f) != strings.IndexByte("BAD", kind[0])+5 {
			return p.fail("scan coordinate type does not match the number of atoms")
		}
	}
	if len(f) < 5 || len(f) > 7 || f[len(f)-3] != "S" {
		return p.fail("expected one ModRedundant scan: [B/A/D] atom indices S steps step_size")
	}
	indices := f[:len(f)-3]
	s := Scan{Kind: string("BAD"[len(indices)-2]), Atoms: make([]int, len(indices))}
	used := make(map[int]bool)
	for i, raw := range indices {
		index, err := strconv.Atoi(raw)
		if err != nil || index < 1 || index > len(d.Atoms) || used[index] {
			return p.fail("invalid or duplicate scan atom index")
		}
		s.Atoms[i] = index
		used[index] = true
	}
	steps, err := strconv.Atoi(f[len(f)-2])
	step, ok := number(f[len(f)-1])
	if err != nil || steps < 1 || steps >= MaxScanPoints || !ok || step == 0 {
		return p.fail("expected a nonzero step size and 1 to 9999 scan increments")
	}
	start, ok := s.Measure(d.Atoms)
	if !ok {
		return p.fail("scan coordinate is undefined for the input structure")
	}
	s.Steps, s.Step, s.Start = steps, step, start
	end := s.Target(s.Steps)
	if math.IsInf(end, 0) || end == start || (s.Kind == "B" && end <= 0) ||
		(s.Kind == "A" && (end <= 0 || end >= 180)) || (s.Kind == "D" && math.Abs(float64(steps)*step) > 360+1e-10) {
		return p.fail("scan range is invalid (positive distance, 0 < angle < 180, or dihedral travel <= 360 degrees)")
	}
	d.Scan = &s
	p.pos++
	return nil
}

type vector [3]float64

func subtract(a, b vector) vector { return vector{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func dot(a, b vector) float64     { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func cross(a, b vector) vector {
	return vector{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
func scale(v vector, f float64) vector { return vector{v[0] * f, v[1] * f, v[2] * f} }
func norm(v vector) float64            { return math.Hypot(math.Hypot(v[0], v[1]), v[2]) }

// Measure returns an unsigned distance/angle, or the signed principal dihedral.
func (s Scan) Measure(atoms []Atom) (float64, bool) {
	var pos [4]vector
	n := strings.Index("BAD", s.Kind) + 2
	if (s.Kind != "B" && s.Kind != "A" && s.Kind != "D") || len(s.Atoms) != n {
		return 0, false
	}
	for i, index := range s.Atoms {
		if index < 1 || index > len(atoms) {
			return 0, false
		}
		pos[i] = vector(atoms[index-1].XYZ)
	}
	a := subtract(pos[0], pos[1])
	na := norm(a)
	if na < 1e-10 || math.IsInf(na, 0) || math.IsNaN(na) {
		return 0, false
	}
	if s.Kind == "B" {
		return na, true
	}
	b := subtract(pos[2], pos[1])
	nb := norm(b)
	if nb < 1e-10 || math.IsInf(nb, 0) || math.IsNaN(nb) {
		return 0, false
	}
	a, b = scale(a, 1/na), scale(b, 1/nb)
	if norm(cross(a, b)) < 1e-8 {
		return 0, false
	}
	if s.Kind == "A" {
		return math.Atan2(norm(cross(a, b)), dot(a, b)) * 180 / math.Pi, true
	}
	c := subtract(pos[3], pos[2])
	nc := norm(c)
	if nc < 1e-10 || math.IsInf(nc, 0) || math.IsNaN(nc) {
		return 0, false
	}
	c = scale(c, 1/nc)
	if norm(cross(b, c)) < 1e-8 {
		return 0, false
	}
	v, w := subtract(a, scale(b, dot(a, b))), subtract(c, scale(b, dot(c, b)))
	return math.Atan2(dot(cross(b, v), w), dot(v, w)) * 180 / math.Pi, true
}

// ScanActual verifies the frozen coordinate and unwraps it onto the input grid.
func (s Scan) ScanActual(atoms []Atom, index int) (float64, bool) {
	target := s.Target(index)
	value, ok := s.Measure(atoms)
	if !ok {
		return 0, false
	}
	delta := value - target
	tolerance := 1e-5 // angstrom
	if s.Kind != "B" {
		tolerance = 1e-3 // degree
	}
	if s.Kind == "D" {
		delta = math.Remainder(delta, 360)
	}
	return target + delta, math.Abs(delta) <= tolerance
}
