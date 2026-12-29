package benchmark

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStrataReportsHonesty(t *testing.T) {
	if (Strata{}).Installed() {
		t.Error("an empty Strata is not installed")
	}
	s := Strata{Program: "/usr/bin/strata", Version: "0.4.1"}
	if !s.Installed() {
		t.Error("a Strata with a program is installed")
	}
	r := s.Measure()
	if r.Source != "strata" || r.Engine != "0.4.1" || r.At.IsZero() {
		t.Errorf("the report lost its head: %+v", r)
	}
	if len(r.Summary) != 0 || len(r.Results) != 0 {
		t.Errorf("Strata has no numbers to give here: %+v", r)
	}
	var note struct {
		Measured  bool   `json:"measured"`
		Installed bool   `json:"installed"`
		Note      string `json:"note"`
	}
	if err := json.Unmarshal(r.Detail, &note); err != nil {
		t.Fatal(err)
	}
	if note.Measured || !note.Installed || !strings.Contains(note.Note, "no bench program") {
		t.Errorf("the report should say what was and was not measured: %+v", note)
	}
	if md := Markdown(r); !strings.Contains(md, "strata") {
		t.Errorf("the report should still read as a report:\n%s", md)
	}
}
