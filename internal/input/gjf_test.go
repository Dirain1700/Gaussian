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
		{"freq", strings.Replace(hydrogen, "opt", "opt freq", 1), "line 1:"},
		{"options", strings.Replace(hydrogen, "opt", "opt=(ts,calcfc)", 1), "line 1:"},
		{"restart", "%oldchk=h.chk\n" + hydrogen, "line 1:"},
		{"link1", hydrogen + "\n--Link1--\n" + hydrogen, "line 9:"},
		{"include", strings.Replace(hydrogen, "Hydrogen", "@file", 1), "line 3:"},
		{"charge", strings.Replace(hydrogen, "0 1\n", "1 1\n", 1), "line 5:"},
		{"infinite", strings.Replace(hydrogen, ".74", "1e999", 1), "line 7:"},
		{"hex float", strings.Replace(hydrogen, ".74", "0x1p0", 1), "line 7:"},
		{"element", strings.Replace(hydrogen, "H 0", "N 0", 1), "line 6:"},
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
