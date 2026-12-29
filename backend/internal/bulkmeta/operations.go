// Package bulkmeta defines explicit, deterministic bulk metadata operations.
package bulkmeta

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"cryptorum/internal/seriesnum"
)

var Fields = []string{"authors", "publisher", "language", "series", "series_number", "status", "rating", "tags"}

type State struct {
	Authors             []string `json:"authors"`
	Publisher           string   `json:"publisher"`
	Language            string   `json:"language"`
	Series              string   `json:"series"`
	SeriesNumber        float64  `json:"series_number"`
	SeriesNumberDisplay string   `json:"series_number_display"`
	Status              string   `json:"status"`
	Rating              float64  `json:"rating"`
	Tags                []string `json:"tags"`
	Percent             float64  `json:"percent"`
	SpeedPercent        float64  `json:"speed_percent"`
}

type Operation struct {
	Mode   string          `json:"mode"`
	Value  json.RawMessage `json:"value,omitempty"`
	Values []string        `json:"values,omitempty"`
	Remove []string        `json:"remove,omitempty"`
}

type Sequence struct {
	Start     float64 `json:"start"`
	Increment float64 `json:"increment"`
	Order     []int64 `json:"order"`
}

// NumberAt uses decimal arithmetic so increments such as 0.1 do not produce
// visible series numbers such as 1.2000000000000002.
func (sequence Sequence) NumberAt(index int) float64 {
	start, _ := new(big.Rat).SetString(strconv.FormatFloat(sequence.Start, 'f', -1, 64))
	increment, _ := new(big.Rat).SetString(strconv.FormatFloat(sequence.Increment, 'f', -1, 64))
	if start == nil || increment == nil {
		return math.NaN()
	}
	increment.Mul(increment, big.NewRat(int64(index), 1))
	value, _ := start.Add(start, increment).Float64()
	return value
}

func Modes(field string) []string {
	switch field {
	case "authors":
		return []string{"keep", "add", "remove", "replace", "clear"}
	case "tags":
		return []string{"keep", "add", "remove", "replace", "clear", "modify"}
	case "publisher", "language", "series":
		return []string{"keep", "set", "fill-missing", "clear"}
	case "series_number":
		return []string{"keep", "set", "sequence", "clear"}
	case "rating":
		return []string{"keep", "set", "clear"}
	case "status":
		return []string{"keep", "set"}
	}
	return nil
}

func Clean(values []string) []string {
	result := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		key := strings.ToLower(value)
		if value != "" && !seen[key] {
			result = append(result, value)
			seen[key] = true
		}
	}
	return result
}

func Validate(ops map[string]Operation, sequence *Sequence, ids []int64, requireChange bool) error {
	active := false
	for field, op := range ops {
		allowed := false
		for _, mode := range Modes(field) {
			if op.Mode == mode {
				allowed = true
			}
		}
		if !allowed {
			return fmt.Errorf("invalid operation %q for %s", op.Mode, field)
		}
		if len(op.Remove) > 0 && (field != "tags" || op.Mode != "modify") {
			return fmt.Errorf("remove values require a combined tag operation")
		}
		if op.Mode == "modify" && (len(Clean(op.Values)) == 0 || len(Clean(op.Remove)) == 0) {
			return fmt.Errorf("enter tags to add and remove")
		}

		hasValue := len(op.Value) > 0 && strings.TrimSpace(string(op.Value)) != "null"
		if (op.Mode == "keep" || op.Mode == "clear" || op.Mode == "sequence") && (hasValue || len(op.Values) > 0) {
			return fmt.Errorf("%s does not accept a value for %s", op.Mode, field)
		}
		if field != "authors" && field != "tags" && len(op.Values) > 0 {
			return fmt.Errorf("%s accepts a single value", field)
		}
		if (field == "authors" || field == "tags") && hasValue {
			return fmt.Errorf("%s accepts a list of values", field)
		}
		if op.Mode == "keep" {
			continue
		}
		active = true
		if op.Mode == "clear" {
			continue
		}
		if field == "authors" || field == "tags" {
			if len(Clean(op.Values)) == 0 {
				return fmt.Errorf("enter at least one %s value", field)
			}
			continue
		}
		if op.Mode == "sequence" {
			if sequence == nil || !finite(sequence.Start) || sequence.Start < 0 || !finite(sequence.Increment) || sequence.Increment <= 0 {
				return fmt.Errorf("enter a nonnegative starting number and a positive increment")
			}
			if !finite(sequence.Start + float64(len(ids)-1)*sequence.Increment) {
				return fmt.Errorf("series sequence is too large")
			}
			if len(sequence.Order) != len(ids) {
				return fmt.Errorf("series order must contain every selected book exactly once")
			}
			selected := map[int64]bool{}
			for _, id := range ids {
				selected[id] = true
			}
			for _, id := range sequence.Order {
				if !selected[id] {
					return fmt.Errorf("invalid or duplicate book in series order")
				}
				delete(selected, id)
			}
			continue
		}
		switch field {
		case "series_number":
			var text string
			if json.Unmarshal(op.Value, &text) == nil && strings.TrimSpace(text) == "" {
				return fmt.Errorf("enter a valid series number")
			}
			value, _, err := seriesnum.ParseJSON(op.Value)
			if err != nil || !finite(value) || len(op.Value) == 0 || string(op.Value) == `""` || string(op.Value) == "null" {
				return fmt.Errorf("enter a valid series number")
			}
		case "rating":
			var value float64
			if json.Unmarshal(op.Value, &value) != nil || !finite(value) || value <= 0 || value > 10 {
				return fmt.Errorf("rating must be between 1 and 10; use Clear to remove it")
			}
		default:
			var value string
			if json.Unmarshal(op.Value, &value) != nil || strings.TrimSpace(value) == "" {
				return fmt.Errorf("enter a value for %s", field)
			}
			if field == "status" && value != "unread" && value != "reading" && value != "finished" {
				return fmt.Errorf("invalid reading status")
			}
		}
	}
	if requireChange && !active {
		return fmt.Errorf("choose at least one metadata change")
	}
	if sequence != nil && ops["series_number"].Mode != "sequence" {
		return fmt.Errorf("series sequence requires Number sequentially")
	}
	return nil
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func Values(s State) map[string]any {
	return map[string]any{"authors": s.Authors, "publisher": s.Publisher, "language": s.Language, "series": s.Series, "series_number": s.SeriesNumber, "status": s.Status, "rating": s.Rating, "tags": s.Tags}
}

// Fingerprint covers only fields used by the operations. Unrelated edits and
// reading checkpoints do not prevent, for example, an author correction.
func Fingerprint(s State, ops map[string]Operation) string {
	values := Values(s)
	selected := map[string]any{}
	for field, op := range ops {
		if op.Mode != "keep" {
			selected[field] = values[field]
			if field == "series_number" {
				selected["series_number_display"] = s.SeriesNumberDisplay
			}
			if field == "status" {
				selected["percent"] = s.Percent
				selected["speed_percent"] = s.SpeedPercent
			}
		}
	}
	encoded, _ := json.Marshal(selected)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

// Apply expects validated operations and returns only fields whose values change.
func Apply(before State, ops map[string]Operation, sequenceNumber float64) (State, []string) {
	after := before
	for _, field := range Fields {
		op, ok := ops[field]
		if !ok || op.Mode == "keep" {
			continue
		}
		if field == "authors" || field == "tags" {
			old := before.Authors
			if field == "tags" {
				old = before.Tags
			}
			values := Clean(op.Values)
			next := Clean(old)
			switch op.Mode {
			case "clear":
				next = []string{}
			case "replace":
				next = values
			case "add":
				next = Clean(append(append([]string{}, old...), values...))
			case "remove", "modify":
				removeValues := values
				if op.Mode == "modify" {
					removeValues = Clean(op.Remove)
				}
				remove := map[string]bool{}
				for _, value := range removeValues {
					remove[strings.ToLower(value)] = true
				}
				next = []string{}
				for _, value := range Clean(old) {
					if !remove[strings.ToLower(value)] {
						next = append(next, value)
					}
				}
			}
			if op.Mode == "modify" {
				next = Clean(append(next, values...))
			}
			if field == "tags" {
				sort.Slice(next, func(i, j int) bool { return strings.ToLower(next[i]) < strings.ToLower(next[j]) })
				after.Tags = next
			} else {
				after.Authors = next
			}
			continue
		}
		switch field {
		case "publisher", "language", "series":
			old := before.Publisher
			if field == "language" {
				old = before.Language
			}
			if field == "series" {
				old = before.Series
			}
			if op.Mode == "fill-missing" && strings.TrimSpace(old) != "" {
				continue
			}
			value := ""
			if op.Mode != "clear" {
				_ = json.Unmarshal(op.Value, &value)
				value = strings.TrimSpace(value)
			}
			switch field {
			case "publisher":
				after.Publisher = value
			case "language":
				after.Language = value
			case "series":
				after.Series = value
			}
		case "series_number":
			after.SeriesNumber, after.SeriesNumberDisplay = 0, ""
			if op.Mode == "set" {
				after.SeriesNumber, after.SeriesNumberDisplay, _ = seriesnum.ParseJSON(op.Value)
			}
			if op.Mode == "sequence" {
				after.SeriesNumber = sequenceNumber
			}
		case "rating":
			after.Rating = 0
			if op.Mode == "set" {
				_ = json.Unmarshal(op.Value, &after.Rating)
			}
		case "status":
			_ = json.Unmarshal(op.Value, &after.Status)
			switch after.Status {
			case "finished":
				after.Percent = 100
			case "unread":
				after.Percent, after.SpeedPercent = 0, 0
			case "reading":
				if after.Percent >= 100 {
					after.Percent = 0
				}
				if after.SpeedPercent >= 100 {
					after.SpeedPercent = 0
				}
			}
		}
	}
	changes := []string{}
	old, next := Values(before), Values(after)
	for _, field := range Fields {
		if _, ok := ops[field]; !ok {
			continue
		}
		changed := !reflect.DeepEqual(old[field], next[field])
		if field == "series_number" {
			changed = changed || before.SeriesNumberDisplay != after.SeriesNumberDisplay
		}
		if field == "status" {
			changed = changed || before.Percent != after.Percent || before.SpeedPercent != after.SpeedPercent
		}
		if changed {
			changes = append(changes, field)
		}
	}
	return after, changes
}
