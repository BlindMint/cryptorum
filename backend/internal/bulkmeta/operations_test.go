package bulkmeta

import (
	"encoding/json"
	"reflect"
	"testing"
)

func raw(value any) json.RawMessage { data, _ := json.Marshal(value); return data }

func TestApplyListOperations(t *testing.T) {
	before := State{Authors: []string{"Old Author", "Co Author"}, Tags: []string{"Fiction", "Favorite"}, Status: "reading", Percent: 37}
	tests := []struct {
		name, mode   string
		values, want []string
	}{
		{"keep", "keep", nil, []string{"Old Author", "Co Author"}},
		{"add preserves authors", "add", []string{"New Author", "OLD AUTHOR", " New Author "}, []string{"Old Author", "Co Author", "New Author"}},
		{"remove case insensitive", "remove", []string{"old author"}, []string{"Co Author"}},
		{"replace explicitly", "replace", []string{"Correct Author"}, []string{"Correct Author"}},
		{"name with comma", "replace", []string{"Doe, Jane"}, []string{"Doe, Jane"}},
		{"clear", "clear", nil, []string{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			after, changes := Apply(before, map[string]Operation{"authors": {Mode: test.mode, Values: test.values}}, 0)
			if !reflect.DeepEqual(after.Authors, test.want) {
				t.Fatalf("authors=%v want %v", after.Authors, test.want)
			}
			if !reflect.DeepEqual(before.Authors, []string{"Old Author", "Co Author"}) {
				t.Fatal("mutated before snapshot")
			}
			if after.Percent != 37 || after.Status != "reading" || !reflect.DeepEqual(before.Tags, after.Tags) {
				t.Fatal("unrelated fields changed")
			}
			if test.mode == "keep" && len(changes) != 0 {
				t.Fatalf("keep changed %v", changes)
			}
		})
	}
}

func TestCombinedTagOperations(t *testing.T) {
	before := State{Tags: []string{"Old", "Keep", "Favorite"}, Authors: []string{"Author"}, SeriesNumber: 7}
	ops := map[string]Operation{"tags": {Mode: "modify", Values: []string{"New", "FAVORITE", " New "}, Remove: []string{"old", "favorite", "Absent"}}}
	if err := Validate(ops, nil, []int64{1}, true); err != nil {
		t.Fatal(err)
	}
	after, changes := Apply(before, ops, 0)
	if !reflect.DeepEqual(after.Tags, []string{"FAVORITE", "Keep", "New"}) || !reflect.DeepEqual(changes, []string{"tags"}) {
		t.Fatalf("tags=%v changes=%v", after.Tags, changes)
	}
	if !reflect.DeepEqual(before.Tags, []string{"Old", "Keep", "Favorite"}) || after.SeriesNumber != 7 || !reflect.DeepEqual(after.Authors, before.Authors) {
		t.Fatal("combined operation mutated unrelated metadata")
	}
	for _, field := range []string{"authors", "publisher", "tags"} {
		if err := Validate(map[string]Operation{field: {Mode: "add", Values: []string{"New"}, Remove: []string{"Old"}}}, nil, []int64{1}, true); err == nil {
			t.Fatalf("accepted removal values for %s add", field)
		}
	}
	for _, op := range []Operation{{Mode: "modify", Values: []string{"New"}}, {Mode: "modify", Remove: []string{"Old"}}, {Mode: "modify", Values: []string{" "}, Remove: []string{"Old"}}} {
		if err := Validate(map[string]Operation{"tags": op}, nil, []int64{1}, true); err == nil {
			t.Fatal("accepted incomplete combined operation")
		}
	}
}

func TestScalarAndStatusOperations(t *testing.T) {
	before := State{Authors: []string{}, Tags: []string{}, Publisher: "Existing", Language: "", Series: "Original", SeriesNumber: 7, SeriesNumberDisplay: "VII", Status: "reading", Percent: 37, SpeedPercent: 12}
	ops := map[string]Operation{"publisher": {Mode: "fill-missing", Value: raw("New")}, "language": {Mode: "fill-missing", Value: raw(" en ")}, "series": {Mode: "set", Value: raw("Replacement")}}
	after, changes := Apply(before, ops, 0)
	if after.Publisher != "Existing" || after.Language != "en" || after.Series != "Replacement" || after.SeriesNumber != 7 || after.SeriesNumberDisplay != "VII" {
		t.Fatalf("wrong scalar behavior: %+v", after)
	}
	if !reflect.DeepEqual(changes, []string{"language", "series"}) {
		t.Fatalf("changes=%v", changes)
	}
	after, _ = Apply(before, map[string]Operation{"series": {Mode: "clear"}}, 0)
	if after.Series != "" || after.SeriesNumber != 7 {
		t.Fatal("clearing series implicitly renumbered book")
	}
	for _, status := range []string{"unread", "reading", "finished"} {
		after, _ = Apply(before, map[string]Operation{"status": {Mode: "set", Value: raw(status)}}, 0)
		if status == "finished" && after.Percent != 100 {
			t.Fatal("finished did not mark completion")
		}
		if status == "unread" && (after.Percent != 0 || after.SpeedPercent != 0) {
			t.Fatal("unread did not reset progress")
		}
		if status == "reading" && after.Percent != 37 {
			t.Fatal("reading lost in-progress position")
		}
	}
	after, _ = Apply(before, map[string]Operation{"series_number": {Mode: "set", Value: raw("IV")}}, 0)
	if after.SeriesNumber != 4 || after.SeriesNumberDisplay != "IV" {
		t.Fatalf("roman numeral: %+v", after)
	}
	after, _ = Apply(before, map[string]Operation{"series_number": {Mode: "sequence"}}, 2.5)
	if after.SeriesNumber != 2.5 || after.SeriesNumberDisplay != "" {
		t.Fatal("sequence retained old roman display")
	}
}

func TestNoOpAndFingerprints(t *testing.T) {
	before := State{Authors: []string{"Author"}, Tags: []string{"Tag"}, Publisher: "Existing", Status: "reading", Percent: 5}
	ops := map[string]Operation{"authors": {Mode: "add", Values: []string{"author"}}}
	_, changes := Apply(before, ops, 0)
	if len(changes) != 0 {
		t.Fatalf("duplicate add changed %v", changes)
	}
	fingerprint := Fingerprint(before, ops)
	other := before
	other.Percent = 9
	other.Publisher = "Elsewhere"
	if fingerprint != Fingerprint(other, ops) {
		t.Fatal("unrelated edit invalidated author operation")
	}
	other.Authors = []string{"Different"}
	if fingerprint == Fingerprint(other, ops) {
		t.Fatal("author change was not detected")
	}
}

func TestValidation(t *testing.T) {
	tests := []struct {
		name     string
		ops      map[string]Operation
		sequence *Sequence
		valid    bool
	}{
		{"add", map[string]Operation{"authors": {Mode: "add", Values: []string{"Author"}}}, nil, true},
		{"no change", map[string]Operation{}, nil, false},
		{"invalid field", map[string]Operation{"isbn": {Mode: "set", Value: raw("same-for-all")}}, nil, false},
		{"invalid operation", map[string]Operation{"publisher": {Mode: "add", Value: raw("X")}}, nil, false},
		{"empty authors", map[string]Operation{"authors": {Mode: "replace", Values: []string{" "}}}, nil, false},
		{"conflicting clear", map[string]Operation{"authors": {Mode: "clear", Values: []string{"Author"}}}, nil, false},
		{"blank scalar", map[string]Operation{"publisher": {Mode: "set", Value: raw(" ")}}, nil, false},
		{"invalid status", map[string]Operation{"status": {Mode: "set", Value: raw("complete")}}, nil, false},
		{"bad rating", map[string]Operation{"rating": {Mode: "set", Value: raw(11)}}, nil, false},
		{"blank number", map[string]Operation{"series_number": {Mode: "set", Value: raw(" ")}}, nil, false},
		{"invalid number", map[string]Operation{"series_number": {Mode: "set", Value: raw("NaN")}}, nil, false},
		{"roman numeral", map[string]Operation{"series_number": {Mode: "set", Value: raw("IX")}}, nil, true},
		{"valid sequence", map[string]Operation{"series_number": {Mode: "sequence"}}, &Sequence{Start: 2, Increment: .5, Order: []int64{2, 1}}, true},
		{"duplicate order", map[string]Operation{"series_number": {Mode: "sequence"}}, &Sequence{Start: 1, Increment: 1, Order: []int64{1, 1}}, false},
		{"missing order", map[string]Operation{"series_number": {Mode: "sequence"}}, &Sequence{Start: 1, Increment: 1, Order: []int64{1}}, false},
		{"invalid increment", map[string]Operation{"series_number": {Mode: "sequence"}}, &Sequence{Start: 1, Increment: 0, Order: []int64{1, 2}}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := Validate(test.ops, test.sequence, []int64{1, 2}, true); (err == nil) != test.valid {
				t.Fatalf("Validate()=%v valid=%v", err, test.valid)
			}
		})
	}
}

func TestDecimalSequenceNumbers(t *testing.T) {
	sequence := Sequence{Start: .1, Increment: .1}
	if got := sequence.NumberAt(2); got != .3 {
		t.Fatalf("number at 2=%v want .3", got)
	}
}
