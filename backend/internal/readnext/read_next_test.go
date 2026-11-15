package readnext

import (
	"math"
	"reflect"
	"testing"
)

func TestSelect(t *testing.T) {
	finished := Book{ID: 1, Series: "Series", Number: 1, Finished: true, Available: true, UpdatedAt: 100}
	unread := Book{ID: 2, Series: "Series", Number: 2, Available: true}
	third := Book{ID: 3, Series: "Series", Number: 3, Available: true}
	change := func(book Book, update func(*Book)) Book { update(&book); return book }
	tests := []struct {
		name  string
		books []Book
		want  []Suggestion
	}{
		{"next unread", []Book{finished, unread, third}, []Suggestion{{2, 1, 100}}},
		{"nothing started", []Book{unread, third}, []Suggestion{}},
		{"second in progress", []Book{finished, change(unread, func(b *Book) { b.InProgress = true }), third}, []Suggestion{}},
		{"later volume in progress", []Book{finished, unread, change(third, func(b *Book) { b.InProgress = true })}, []Suggestion{}},
		{"second completed", []Book{finished, change(unread, func(b *Book) { b.Finished = true; b.UpdatedAt = 200 }), third}, []Suggestion{{3, 2, 200}}},
		{"series complete", []Book{finished}, []Suggestion{}},
		{"missing volume", []Book{finished, third}, []Suggestion{}},
		{"unavailable volume", []Book{finished, change(unread, func(b *Book) { b.Available = false }), third}, []Suggestion{}},
		{"dismissed successor does not advance", []Book{finished, change(unread, func(b *Book) { b.Dismissed = true }), third}, []Suggestion{}},
		{"duplicate unread position", []Book{finished, unread, change(unread, func(b *Book) { b.ID = 4 })}, []Suggestion{}},
		{"completed edition counts once", []Book{finished, change(finished, func(b *Book) { b.ID = 4; b.Finished = false }), unread}, []Suggestion{{2, 1, 100}}},
		{"unknown number", []Book{finished, change(unread, func(b *Book) { b.Number = math.NaN() })}, []Suggestion{}},
		{"negative number", []Book{finished, change(unread, func(b *Book) { b.Number = -1 })}, []Suggestion{}},
		{"volume zero starts a series", []Book{change(finished, func(b *Book) { b.Number = 0 }), change(unread, func(b *Book) { b.Number = 1 })}, []Suggestion{{2, 1, 100}}},
		{"earlier volume zero does not block successor", []Book{change(finished, func(b *Book) { b.ID = 4; b.Number = 0 }), finished, unread}, []Suggestion{{2, 1, 100}}},
		{"unread prequel does not block later successor", []Book{change(unread, func(b *Book) { b.ID = 4; b.Number = 0 }), finished, unread}, []Suggestion{{2, 1, 100}}},
		{"fractional installment", []Book{finished, change(unread, func(b *Book) { b.Number = 1.5 }), third}, []Suggestion{{2, 1, 100}}},
		{"fractional installment cannot skip whole volume", []Book{change(finished, func(b *Book) { b.Number = 1.5 }), change(unread, func(b *Book) { b.Number = 2.5 })}, []Suggestion{}},
		{"recent series first", []Book{finished, unread, {ID: 4, Series: "Other", Number: 1, Finished: true, UpdatedAt: 300}, {ID: 5, Series: "Other", Number: 2, Available: true}}, []Suggestion{{5, 4, 300}, {2, 1, 100}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := Select(test.books); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("Select() = %+v, want %+v", got, test.want)
			}
		})
	}
}
