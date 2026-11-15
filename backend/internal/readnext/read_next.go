// Package readnext selects clear next installments without changing reading progress.
package readnext

import (
	"math"
	"sort"
)

type Book struct {
	ID         int64
	Series     string
	Number     float64 // Zero is a valid volume; NaN represents unknown numbering.
	Finished   bool
	InProgress bool
	Available  bool
	Dismissed  bool
	UpdatedAt  int64
}

type Suggestion struct {
	BookID     int64
	AfterID    int64
	FinishedAt int64
}

// Select returns at most one unstarted successor per series, most recently read
// series first. Unknown numbering and duplicate unread editions are ambiguous.
func Select(books []Book) []Suggestion {
	series := make(map[string][]Book)
	for _, book := range books {
		if book.Series != "" {
			series[book.Series] = append(series[book.Series], book)
		}
	}
	result := make([]Suggestion, 0)
	for _, entries := range series {
		sort.Slice(entries, func(i, j int) bool { return entries[i].Number < entries[j].Number })
		blocked := false
		var anchor *Book
		var lastRead int64
		for i := range entries {
			book := &entries[i]
			if book.InProgress || math.IsNaN(book.Number) || math.IsInf(book.Number, 0) || book.Number < 0 {
				blocked = true
				break
			}
			if book.Finished {
				if anchor == nil || book.Number > anchor.Number || book.Number == anchor.Number && book.UpdatedAt > anchor.UpdatedAt {
					anchor = book
				}
				if book.UpdatedAt > lastRead {
					lastRead = book.UpdatedAt
				}
			}
		}
		if blocked || anchor == nil {
			continue
		}
		var next []Book
		for _, book := range entries {
			if book.Number <= anchor.Number {
				continue
			}
			if len(next) > 0 && book.Number != next[0].Number {
				break
			}
			next = append(next, book)
		}
		// Do not leap over a missing whole volume. Fractional installments can
		// precede the next whole volume, but never justify skipping that volume.
		if len(next) != 1 || next[0].Number > math.Floor(anchor.Number)+1 || !next[0].Available || next[0].Dismissed {
			continue
		}
		result = append(result, Suggestion{BookID: next[0].ID, AfterID: anchor.ID, FinishedAt: lastRead})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].FinishedAt == result[j].FinishedAt {
			return result[i].BookID < result[j].BookID
		}
		return result[i].FinishedAt > result[j].FinishedAt
	})
	return result
}
