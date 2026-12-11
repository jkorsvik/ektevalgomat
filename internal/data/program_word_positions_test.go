package data

import (
	"testing"

	"gopkg.in/yaml.v3"
)

func TestValidateProgramPointWordPositionsRejectsOrphansAndOutOfRange(t *testing.T) {
	cases := []struct {
		name    string
		pt      ProgramPoint
		wantErr bool
	}{
		{
			name:    "nil word_positions allowed",
			pt:      ProgramPoint{Statements: []string{"utsagn-01"}},
			wantErr: false,
		},
		{
			name: "valid range -2..2 with linked statements",
			pt: ProgramPoint{
				Statements: []string{"utsagn-01", "utsagn-02", "utsagn-03", "utsagn-04", "utsagn-05"},
				WordPositions: map[string]int{
					"utsagn-01": -2,
					"utsagn-02": -1,
					"utsagn-03": 0,
					"utsagn-04": 1,
					"utsagn-05": 2,
				},
			},
			wantErr: false,
		},
		{
			name: "orphan key not in statements rejected",
			pt: ProgramPoint{
				Statements:    []string{"utsagn-01"},
				WordPositions: map[string]int{"utsagn-02": 1},
			},
			wantErr: true,
		},
		{
			name: "word_positions with empty statements rejected",
			pt: ProgramPoint{
				Statements:    nil,
				WordPositions: map[string]int{"utsagn-01": 1},
			},
			wantErr: true,
		},
		{
			name: "value +3 out of range rejected",
			pt: ProgramPoint{
				Statements:    []string{"utsagn-01"},
				WordPositions: map[string]int{"utsagn-01": 3},
			},
			wantErr: true,
		},
		{
			name: "value -3 out of range rejected",
			pt: ProgramPoint{
				Statements:    []string{"utsagn-01"},
				WordPositions: map[string]int{"utsagn-01": -3},
			},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateProgramPointWordPositions("ap", 0, tc.pt)
			if tc.wantErr && err == nil {
				t.Fatalf("validateProgramPointWordPositions(%s) = nil, want error", tc.name)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("validateProgramPointWordPositions(%s) = %v, want nil", tc.name, err)
			}
		})
	}

	// Verify YAML unmarshaling of orphan word_positions is caught.
	orphanYAML := `
dimension: "Demokratisk åpenhet"
topic: "Test"
quote: "Test-sitat"
where: "s. 1"
statements: ["utsagn-01"]
word_positions:
  utsagn-02: 1
`
	var parsed ProgramPoint
	if err := yaml.Unmarshal([]byte(orphanYAML), &parsed); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	if err := validateProgramPointWordPositions("ap", 0, parsed); err == nil {
		t.Fatal("orphan YAML word_positions passed validation, want error")
	}
}

func TestStoreProgramPointWordPositionsAreValidAndPopulated(t *testing.T) {
	coded := 0
	for _, prog := range Store.Programs {
		for i, pt := range prog.Points {
			if err := validateProgramPointWordPositions(prog.ID, i, pt); err != nil {
				t.Errorf("program %s[%d]: %v", prog.ID, i, err)
			}
			coded += len(pt.WordPositions)
		}
	}
	if coded == 0 {
		t.Error("Store.Programs has 0 coded word_positions, want > 0")
	}
}
