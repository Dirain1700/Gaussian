package input

import (
	"strings"
	"testing"
)

const hydrogen = "# opt b3lyp/6-31g(d)\n\nHydrogen\n\n0 1\nH 0 0 0\nH 0 0 .74\n"

func TestDecodeGJF(t *testing.T) {
	raw := "%chk=C:\\scratch\\h.chk\n%mem=1GB\n%nprocshared=8\n#P OPT\n RB3LYP/6-31G(d) Geom=Connectivity\n\nfirst title\nsecond title\n\n0 1\nh 0 0 0\nH 0 0 7.4D-1\n\n1 2 1.0\n2"
	d, err := DecodeGJF(strings.NewReader("\ufeff" + strings.ReplaceAll(raw, "\n", "\r\n")))
	if err != nil {
		t.Fatal(err)
	}
	if d.Stage != "opt" || d.Method != "B3LYP" || d.Basis != "6-31G(d)" || d.Angular != "6D" || d.Units != "angstrom" || d.Multiplicity != 1 || d.Charge != 0 || d.Title != "first title\nsecond title" {
		t.Fatalf("unexpected draft: %+v", d)
	}
	if d.Link0 != (Link0{Checkpoint: `C:\scratch\h.chk`, Memory: "1GB", Processors: 8}) {
		t.Fatal(d.Link0)
	}
	if len(d.Atoms) != 2 || d.Atoms[0] != (Atom{Element: "H"}) || d.Atoms[1].XYZ[2] != 0.74 {
		t.Fatal(d.Atoms)
	}
	if !d.HasConnectivity || len(d.Connectivity) != 1 || d.Connectivity[0] != (Bond{1, 2, 1}) {
		t.Fatal(d.Connectivity)
	}

	d, err = DecodeGJF(strings.NewReader(strings.Replace(hydrogen, "opt ", "6D 7F ", 1)))
	if err != nil || d.Stage != "single_point" {
		t.Fatalf("default single point: %v, %v", d, err)
	}
}

func TestRejectGJF(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"5d", strings.Replace(hydrogen, "opt", "opt 5d", 1), "line 1:"},
		{"conflicting jobs", strings.Replace(hydrogen, "opt", "sp opt", 1), "line 1:"},
		{"freq options", strings.Replace(hydrogen, "opt", "freq=readfc", 1), "line 1:"},
		{"options", strings.Replace(hydrogen, "opt", "opt=(ts,calcfc)", 1), "line 1:"},
		{"restart", "%oldchk=h.chk\n" + hydrogen, "line 1:"},
		{"link1", hydrogen + "\n--Link1--\n" + hydrogen, "line 9:"},
		{"include", strings.Replace(hydrogen, "Hydrogen", "@file", 1), "line 3:"},
		{"charge", strings.Replace(hydrogen, "0 1\n", "1 1\n", 1), "line 5:"},
		{"infinite", strings.Replace(hydrogen, ".74", "1e999", 1), "line 7:"},
		{"hex float", strings.Replace(hydrogen, ".74", "0x1p0", 1), "line 7:"},
		{"element", strings.Replace(hydrogen, "H 0", "F 0", 1), "line 6: unsupported element"},
		{"odd electrons", strings.TrimSuffix(hydrogen, "H 0 0 .74\n"), "electron count"},
		{"extra section", hydrogen + "\nD 1 2 3 4 S 10 5\n", "line 9:"},
		{"missing bonds", strings.Replace(hydrogen, "opt", "opt geom=connectivity", 1), "connectivity"},
		{"invalid bond", strings.Replace(hydrogen, "opt", "opt geom=connectivity", 1) + "\n1 3 1\n2", "line 9:"},
		{"encoding", strings.Replace(hydrogen, "Hydrogen", "\xff", 1), "line 3:"},
		{"too large", strings.Repeat("x", DefaultMaxBytes+1), "1 MiB"},
		{"too many atoms", strings.Replace(hydrogen, "H 0 0 .74", strings.Repeat("H 0 0 1\n", 200), 1), "200 atoms"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := DecodeGJF(strings.NewReader(tc.raw))
			if d != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, %v; wanted rejection containing %q", d, err, tc.want)
			}
		})
	}
}

func TestNitrogenAndSulfurTasks(t *testing.T) {
	const header = "/6-31G(d)\n\nTest\n\n0 1\n"
	for _, tc := range []struct{ route, stage string }{
		{"Opt B3LYP", "opt"}, {"Freq HF", "freq"},
		{"Freq B3LYP", "freq"}, {"Opt Freq B3LYP", "opt_freq"},
	} {
		d, err := ParseGJF([]byte("# " + tc.route + header + "n 0 0 0\ns 0 0 1.6\nH 1 0 0\n"))
		if err != nil || d.Stage != tc.stage || d.Atoms[0].Element != "N" || d.Atoms[1].Element != "S" {
			t.Fatalf("%s: %+v, %v", tc.route, d, err)
		}
	}
	for _, tc := range []struct {
		element string
		want    int
	}{{"N", 15}, {"S", 19}} {
		if got := BasisFunctions(tc.element, "6-31G(d)"); got != tc.want {
			t.Errorf("%s basis functions = %d, want %d", tc.element, got, tc.want)
		}
		geometry := tc.element + " 0 0 0\n" + tc.element + " 0 0 1.6\n"
		if _, err := ParseGJF([]byte("# SP B3LYP" + header + geometry)); err == nil || !strings.Contains(err.Error(), "nitrogen and sulfur are only supported") {
			t.Errorf("SP with %s: wanted element rejection, got %v", tc.element, err)
		}
	}
}

func TestScanAcceptsNitrogenOxygenAndSulfur(t *testing.T) {
	const geometry = "\n\nTest Scan\n\n0 1\nn 0 0 0\no 0 0 1.4\ns 1.6 0 0\nH 0 1 0\n\nB 1 2 S 1 .02\n"
	for _, basis := range []string{"6-31G", "6-31G(d)"} {
		d, err := ParseGJF([]byte("# Opt=ModRedundant B3LYP/" + basis + geometry))
		if err != nil || d.Stage != "scan" || d.Basis != basis || d.Scan == nil || len(d.Atoms) != 4 {
			t.Fatalf("%s: %+v, %v", basis, d, err)
		}
		for i, element := range []string{"N", "O", "S", "H"} {
			if d.Atoms[i].Element != element {
				t.Errorf("%s: atom %d = %s, want %s", basis, i+1, d.Atoms[i].Element, element)
			}
		}
	}
}

func TestFrequencyAndRelaxedScanRoutes(t *testing.T) {
	for _, tc := range []struct {
		route, atoms, stage, method string
	}{
		{"# Freq HF/6-31G(d)", "O 0 0 0\nH 0 0 1\nH 0 1 0", "freq", "HF"},
		{"# Freq Opt B3LYP/6-31G(d)", "Cl 0 0 0\nCl 0 0 2", "opt_freq", "B3LYP"},
	} {
		d, err := ParseGJF([]byte(tc.route + "\n\nTest\n\n0 1\n" + tc.atoms))
		if err != nil || d.Stage != tc.stage || d.Method != tc.method {
			t.Fatalf("%s: %+v, %v", tc.route, d, err)
		}
	}

	base := "# Opt=(ModRedundant) B3LYP/6-31G Geom=Connectivity\n\nTest\n\n0 1\nH 0 0 0\nH 0 0 .74\n\n1 2 1.0\n2\n\n"
	for _, keyword := range []string{"B 2 1 S 50 .01", "2 1 S 50 .01"} {
		d, err := ParseGJF([]byte(base + keyword))
		if err != nil || d.Stage != "scan" || d.Basis != "6-31G" || d.Scan.Steps != 50 || d.Scan.Target(50) != 1.24 {
			t.Fatalf("%s: %+v, %v", keyword, d, err)
		}
	}
	for _, invalid := range []string{"", "A 1 2 S 1 .01", "B 1 1 S 1 .01", "B 1 2 S 1 -.74", "B 1 2 S 10000 .01",
		"B 1 2 S 50 .01\nB 1 2 F"} {
		if _, err := ParseGJF([]byte(base + invalid)); err == nil {
			t.Fatalf("accepted unsupported scan %q", invalid)
		}
	}
}

func TestDihedralPlanKeepsBothEndpoints(t *testing.T) {
	base := "# opt=modredundant b3lyp/6-31g(d)\n\nTest\n\n0 1\nC 0 1 0\nC 0 0 0\nC 1 0 0\nC 1 0 1\n\nD 1 2 3 4 S 360 "
	for _, step := range []string{"1", "-1"} {
		d, err := ParseGJF([]byte(base + step))
		if err != nil || d.Scan.Start != 90 || d.Scan.Steps != 360 {
			t.Fatalf("%s: %+v, %v", step, d, err)
		}
		if got, ok := d.Scan.ScanActual(d.Atoms, 360); !ok || got != d.Scan.Target(360) {
			t.Fatalf("end: %g, %v", got, ok)
		}
	}
	if _, err := ParseGJF([]byte(base + "1.01")); err == nil {
		t.Fatal("accepted travel over 360 degrees")
	}
}
