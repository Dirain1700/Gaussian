// Package input reads the supported Gaussian input subset without running a calculation.
package input

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const DefaultMaxBytes = 1 << 20
const maxAtoms = 200

// Draft is a preview of the input, not an execution request or a runner manifest.
type Draft struct {
	Title           string `json:"title"`
	Stage           string `json:"stage"`
	Method          string `json:"method"`
	Basis           string `json:"basis"`
	Angular         string `json:"angular"`
	Units           string `json:"units"`
	Charge          int    `json:"charge"`
	Multiplicity    int    `json:"multiplicity"`
	Atoms           []Atom `json:"atoms"`
	Connectivity    []Bond `json:"connectivity,omitempty"`
	HasConnectivity bool   `json:"has_connectivity"`
	Scan            *Scan  `json:"scan,omitempty"`
	Link0           Link0  `json:"link0"`
}

type Atom struct {
	Element string     `json:"element"`
	XYZ     [3]float64 `json:"xyz"`
}

type Bond struct {
	From  int     `json:"from"`
	To    int     `json:"to"`
	Order float64 `json:"order"`
}

// Link0 records requests only. In particular Checkpoint must never be opened.
type Link0 struct {
	Checkpoint string `json:"checkpoint_label,omitempty"`
	Memory     string `json:"requested_memory,omitempty"`
	Processors int    `json:"requested_processors,omitempty"`
}

type parser struct {
	lines []string
	pos   int
}

func DecodeGJF(r io.Reader) (*Draft, error) {
	raw, err := io.ReadAll(io.LimitReader(r, DefaultMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > DefaultMaxBytes {
		return nil, fmt.Errorf("GJF exceeds 1 MiB")
	}
	return ParseGJF(raw)
}

// ParseGJF parses original bytes after the caller has enforced its upload size limit.
func ParseGJF(raw []byte) (*Draft, error) {
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	p := parser{lines: strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")}
	for i, line := range p.lines {
		if !utf8.ValidString(line) || strings.ContainsAny(line, "\x00\r") {
			return nil, &Diagnostic{Line: i + 1, Message: "expected UTF-8 text with LF or CRLF"}
		}
		trimmed := strings.TrimSpace(line)
		if strings.EqualFold(trimmed, "--Link1--") || strings.HasPrefix(trimmed, "@") {
			return nil, &Diagnostic{Line: i + 1, Message: "multiple jobs and external includes are unsupported"}
		}
	}

	var d Draft
	for strings.HasPrefix(p.line(), "%") {
		if err := p.link0(&d.Link0); err != nil {
			return nil, err
		}
		p.pos++
	}
	if err := p.route(&d); err != nil {
		return nil, err
	}
	p.skipBlank()
	start := p.pos
	for p.line() != "" {
		p.pos++
	}
	if start == p.pos {
		return nil, p.fail("missing title")
	}
	d.Title = strings.Join(p.lines[start:p.pos], "\n")
	p.skipBlank()
	if err := p.geometry(&d); err != nil {
		return nil, err
	}
	p.skipBlank()
	if d.HasConnectivity {
		if err := p.bonds(&d); err != nil {
			return nil, err
		}
		p.skipBlank()
	}
	if d.Stage == "scan" {
		if err := p.scan(&d); err != nil {
			return nil, err
		}
		p.skipBlank()
	}
	if p.pos < len(p.lines) {
		return nil, p.fail("unsupported additional section")
	}
	return &d, nil
}

func (p *parser) line() string {
	if p.pos >= len(p.lines) {
		return ""
	}
	return strings.TrimSpace(p.lines[p.pos])
}
func (p *parser) skipBlank() {
	for p.pos < len(p.lines) && p.line() == "" {
		p.pos++
	}
}

type Diagnostic struct {
	Line    int
	Keyword string
	Message string
}

func (d *Diagnostic) Error() string { return fmt.Sprintf("line %d: %s", d.Line, d.Message) }
func (p *parser) fail(reason string) error {
	return &Diagnostic{Line: p.pos + 1, Message: reason}
}

var memory = regexp.MustCompile(`(?i)^[1-9][0-9]*(KB|MB|GB|KW|MW|GW)?$`)

func (p *parser) link0(req *Link0) error {
	key, value, ok := strings.Cut(p.line(), "=")
	value = strings.TrimSpace(value)
	if !ok || value == "" {
		return p.fail("expected %key=value")
	}
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "%chk":
		if req.Checkpoint != "" {
			return p.fail("duplicate %chk")
		}
		req.Checkpoint = value
	case "%mem":
		if req.Memory != "" || !memory.MatchString(value) {
			return p.fail("invalid or duplicate %mem")
		}
		req.Memory = value
	case "%nprocshared":
		n, err := strconv.Atoi(value)
		if req.Processors != 0 || err != nil || n < 1 {
			return p.fail("invalid or duplicate %nprocshared")
		}
		req.Processors = n
	default:
		return p.fail("unsupported Link 0 directive: " + key)
	}
	return nil
}

func (p *parser) route(d *Draft) error {
	first := p.pos
	if !strings.HasPrefix(p.line(), "#") {
		return p.fail("expected route starting with #")
	}
	seen := map[string]bool{}
	opt, freq, sp, mod := false, false, false, false
	for p.line() != "" {
		line := p.line()
		if p.pos == first {
			line = strings.TrimPrefix(line, "#")
			if len(line) > 0 && strings.ContainsAny(line[:1], "pPnNtT") && (len(line) == 1 || line[1] == ' ' || line[1] == '\t') {
				line = line[1:] // Gaussian route print level; no effect on calculation conditions.
			}
		}
		for _, word := range strings.Fields(strings.ToLower(line)) {
			if word == "opt=(modredundant)" {
				word = "opt=modredundant"
			}
			if seen[word] {
				return p.fail("duplicate route keyword: " + word)
			}
			seen[word] = true
			switch word {
			case "b3lyp/6-31g(d)", "rb3lyp/6-31g(d)", "b3lyp/6-31g", "rb3lyp/6-31g", "hf/6-31g(d)", "rhf/6-31g(d)":
				if d.Method != "" {
					return p.fail("multiple methods")
				}
				method, basis, _ := strings.Cut(strings.TrimPrefix(word, "r"), "/")
				d.Method = strings.ToUpper(method)
				d.Basis = "6-31G"
				if strings.HasSuffix(basis, "(d)") {
					d.Basis += "(d)"
				}
			case "opt", "opt=modredundant":
				if sp || opt {
					return p.fail("multiple job types")
				}
				opt, mod = true, word != "opt"
				if mod && freq {
					return p.fail("Scan with Freq is unsupported")
				}
			case "sp":
				if opt || freq {
					return p.fail("multiple job types")
				}
				sp = true
			case "freq":
				if sp || mod {
					return p.fail("Freq cannot be combined with SP or Scan")
				}
				freq = true
			case "6d", "7f": // This basis has d functions but no f functions.
			case "geom=connectivity":
				d.HasConnectivity = true
			default:
				return &Diagnostic{Line: p.pos + 1, Keyword: word, Message: "unsupported route keyword: " + word}
			}
		}
		p.pos++
	}
	if d.Method == "" {
		return &Diagnostic{Line: first + 1, Message: "expected B3LYP/6-31G(d), B3LYP/6-31G for Scan, or HF/6-31G(d) for Freq"}
	}
	switch {
	case mod:
		d.Stage = "scan"
	case opt && freq:
		d.Stage = "opt_freq"
	case opt:
		d.Stage = "opt"
	case freq:
		d.Stage = "freq"
	default:
		d.Stage = "single_point"
	}
	if (d.Method == "HF" && d.Stage != "freq") || (d.Basis == "6-31G" && !mod) {
		return &Diagnostic{Line: first + 1, Message: "this method and basis are not supported for the requested task"}
	}
	// Gaussian's default for this Pople basis is Cartesian d.
	d.Angular, d.Units = "6D", "angstrom"
	return nil
}

var decimal = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eEdD][+-]?[0-9]+)?$`)

func number(s string) (float64, bool) {
	if !decimal.MatchString(s) {
		return 0, false
	}
	value, err := strconv.ParseFloat(strings.ReplaceAll(strings.ToLower(s), "d", "e"), 64)
	return value, err == nil
}

func (p *parser) geometry(d *Draft) error {
	fields := strings.Fields(p.line())
	if len(fields) != 2 || fields[0] != "0" || fields[1] != "1" {
		return p.fail("expected charge 0 and multiplicity 1")
	}
	d.Charge, d.Multiplicity = 0, 1
	p.pos++
	electrons := 0
	for p.line() != "" {
		if len(d.Atoms) >= maxAtoms {
			return p.fail("more than 200 atoms")
		}
		fields = strings.Fields(p.line())
		if len(fields) != 4 {
			return p.fail("expected element and three Cartesian coordinates")
		}
		atom := Atom{Element: strings.ToUpper(fields[0])}
		switch atom.Element {
		case "H", "C":
		case "N", "S":
			if d.Stage != "opt" && d.Stage != "freq" && d.Stage != "opt_freq" && d.Stage != "scan" {
				return p.fail("nitrogen and sulfur are only supported for Opt, Freq, Opt+Freq and Scan")
			}
		case "O":
			if d.Stage != "freq" && d.Stage != "opt_freq" && d.Stage != "scan" {
				return p.fail("oxygen is only supported for Freq, Opt+Freq and Scan")
			}
		case "CL":
			if d.Method != "B3LYP" || (d.Stage != "freq" && d.Stage != "opt_freq" && d.Stage != "scan") {
				return p.fail("chlorine is only supported for B3LYP Freq, Opt+Freq and Scan")
			}
			atom.Element = "Cl"
		default:
			return p.fail("unsupported element")
		}
		electrons += atomicNumber(atom.Element)
		for i := range atom.XYZ {
			v, ok := number(fields[i+1])
			if !ok {
				return p.fail("expected finite decimal coordinate")
			}
			atom.XYZ[i] = v
		}
		d.Atoms = append(d.Atoms, atom)
		p.pos++
	}
	if len(d.Atoms) == 0 {
		return p.fail("missing Cartesian geometry")
	}
	if electrons%2 != 0 {
		return &Diagnostic{Line: p.pos, Message: "odd electron count for singlet"}
	}
	return nil
}

func atomicNumber(element string) int {
	switch element {
	case "H":
		return 1
	case "C":
		return 6
	case "N":
		return 7
	case "O":
		return 8
	case "S":
		return 16
	case "Cl":
		return 17
	default:
		return 0
	}
}

// BasisFunctions returns the Cartesian count for the supported Pople bases.
func BasisFunctions(element, basis string) int {
	switch element {
	case "H":
		return 2
	case "C", "N", "O":
		if basis == "6-31G" {
			return 9
		}
		return 15
	case "S", "Cl":
		if basis == "6-31G" {
			return 13
		}
		return 19
	default:
		return 0
	}
}

func (p *parser) bonds(d *Draft) error {
	for i := 1; i <= len(d.Atoms); i++ {
		fields := strings.Fields(p.line())
		if len(fields)%2 != 1 || fields[0] != strconv.Itoa(i) {
			return p.fail("expected ordered connectivity row with atom/order pairs")
		}
		seen := map[int]bool{}
		for j := 1; j < len(fields); j += 2 {
			to, err := strconv.Atoi(fields[j])
			if err != nil || to <= i || to > len(d.Atoms) || seen[to] {
				return p.fail("invalid or duplicate connectivity atom")
			}
			order, ok := number(fields[j+1])
			if !ok || (order != 1 && order != 1.5 && order != 2 && order != 3) {
				return p.fail("unsupported bond order")
			}
			d.Connectivity = append(d.Connectivity, Bond{From: i, To: to, Order: order})
			seen[to] = true
		}
		p.pos++
	}
	return nil
}
