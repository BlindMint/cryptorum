package scanner

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"cryptorum/internal/coverprefs"
	"cryptorum/internal/covers"
	"cryptorum/internal/metadata"
	"cryptorum/internal/metaprotection"
)

type coverCandidate struct {
	bookID                int64
	libraryID             int64
	filePath              string
	existingCoverPath     string
	coverSource           string
	lockedFields          string
	metadataExists        bool
	libraryProtected      bool
	comicSpreadFallback   string
	librarySpreadFallback string
}

// CoverProgressFunc reports cover regeneration progress.
type CoverProgressFunc func(processed, updated, failed, total int)

// RegenerateCovers rebuilds stored covers from the source book files.
func (s *Scanner) RegenerateCovers(missingOnly bool, progress CoverProgressFunc) (int, int, error) {
	return s.RegenerateCoversForLibrary(0, missingOnly, progress)
}

// RegenerateCoversForLibrary rebuilds stored covers for all libraries or one library.
func (s *Scanner) RegenerateCoversForLibrary(libraryID int64, missingOnly bool, progress CoverProgressFunc) (int, int, error) {
	candidates, err := s.coverCandidates(libraryID, missingOnly)
	if err != nil {
		return 0, 0, err
	}

	settings := covers.LoadSettings(s.db)
	updated := 0
	failed := 0
	total := len(candidates)

	for i, candidate := range candidates {
		meta, err := metadata.ExtractWithOptions(candidate.filePath, metadata.ExtractOptions{
			ComicSpreadFallbackSide: coverprefs.ResolveComicSpreadFallback(
				candidate.comicSpreadFallback,
				candidate.librarySpreadFallback,
				settings.ComicSpreadFallback,
			),
		})
		if err != nil || meta == nil || len(meta.CoverData) == 0 {
			failed++
			if progress != nil {
				progress(i+1, updated, failed, total)
			}
			continue
		}

		processed, err := covers.ProcessCover(meta.CoverData, settings)
		if err != nil || len(processed) == 0 {
			failed++
			if progress != nil {
				progress(i+1, updated, failed, total)
			}
			continue
		}

		if s.isCoverProtected(candidate.bookID) {
			if progress != nil {
				progress(i+1, updated, failed, total)
			}
			continue
		}

		newCoverPath, err := covers.SaveCoverBytes(s.coversPath, candidate.bookID, processed)
		if err != nil || newCoverPath == "" {
			failed++
			if progress != nil {
				progress(i+1, updated, failed, total)
			}
			continue
		}

		if err := s.updateCoverRecord(candidate.bookID, candidate.existingCoverPath, newCoverPath); err != nil {
			slog.Warn("Failed to update cover record", "bookID", candidate.bookID, "error", err)
			failed++
			if progress != nil {
				progress(i+1, updated, failed, total)
			}
			continue
		}

		s.removeCoverThumbs(candidate.bookID)
		updated++
		if progress != nil {
			progress(i+1, updated, failed, total)
		}
	}

	return updated, failed, nil
}

// CountCoverCandidates returns the number of book files a cover regeneration job will inspect.
func (s *Scanner) CountCoverCandidates(missingOnly bool) (int, error) {
	return s.CountCoverCandidatesForLibrary(0, missingOnly)
}

// CountCoverCandidatesForLibrary returns the number of book files a cover regeneration job will inspect.
func (s *Scanner) CountCoverCandidatesForLibrary(libraryID int64, missingOnly bool) (int, error) {
	candidates, err := s.coverCandidates(libraryID, missingOnly)
	if err != nil {
		return 0, err
	}
	return len(candidates), nil
}

func (s *Scanner) coverCandidates(libraryID int64, missingOnly bool) ([]coverCandidate, error) {
	query := `
		SELECT b.id, b.library_id, bf.path, COALESCE(bm.cover_path, ''),
		       COALESCE(bm.cover_source, ''),
		       COALESCE(bm.locked_fields, '[]'),
		       CASE WHEN bm.book_id IS NULL THEN 0 ELSE 1 END,
		       COALESCE(l.metadata_protection_enabled, 0),
		       COALESCE(bm.comic_spread_fallback, 'inherit'),
		       COALESCE(l.comic_spread_fallback, 'inherit')
		FROM book b
		JOIN library l ON b.library_id = l.id
		JOIN book_file bf ON b.id = bf.book_id AND bf.missing_at IS NULL
		LEFT JOIN book_metadata bm ON b.id = bm.book_id
	`
	args := []any{}
	if libraryID > 0 {
		query += ` WHERE b.library_id = ?`
		args = append(args, libraryID)
	}
	query += ` ORDER BY b.id ASC, bf.id ASC`

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	candidates := []coverCandidate{}
	seenBooks := map[int64]bool{}

	for rows.Next() {
		var candidate coverCandidate
		if err := rows.Scan(
			&candidate.bookID,
			&candidate.libraryID,
			&candidate.filePath,
			&candidate.existingCoverPath,
			&candidate.coverSource,
			&candidate.lockedFields,
			&candidate.metadataExists,
			&candidate.libraryProtected,
			&candidate.comicSpreadFallback,
			&candidate.librarySpreadFallback,
		); err != nil {
			continue
		}
		if seenBooks[candidate.bookID] {
			continue
		}
		seenBooks[candidate.bookID] = true

		if (candidate.libraryProtected && candidate.metadataExists) || candidate.coverSource == "custom" ||
			metaprotection.ParseLocked(candidate.lockedFields)[metaprotection.FieldCover] {
			continue
		}

		if missingOnly && coverPathExists(candidate.existingCoverPath) {
			continue
		}

		candidates = append(candidates, candidate)
	}

	return candidates, rows.Err()
}

func (s *Scanner) isCoverProtected(bookID int64) bool {
	current, exists, err := metaprotection.LoadSnapshot(s.db, bookID)
	if err != nil || !exists {
		return false
	}
	if libraryProtected, err := metaprotection.LibraryProtectionEnabled(s.db, bookID); err == nil && libraryProtected {
		return true
	}
	locked := metaprotection.ParseLocked(current.LockedFields)
	return locked[metaprotection.FieldCover] || current.CoverSource == "custom"
}

func (s *Scanner) removeCoverThumbs(bookID int64) {
	if s.coversPath == "" {
		return
	}
	matches, err := filepath.Glob(filepath.Join(s.coversPath, "thumbs", fmt.Sprintf("%d-*.jpg", bookID)))
	if err != nil {
		return
	}
	for _, match := range matches {
		_ = os.Remove(match)
	}
}

func coverPathExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func (s *Scanner) updateCoverRecord(bookID int64, oldCoverPath, newCoverPath string) error {
	now := time.Now().Unix()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	current, exists, err := metaprotection.LoadSnapshot(tx, bookID)
	if err != nil {
		return err
	}
	if exists {
		libraryProtected, err := metaprotection.LibraryProtectionEnabled(tx, bookID)
		if err != nil {
			return err
		}
		if libraryProtected {
			return nil
		}
		locked := metaprotection.ParseLocked(current.LockedFields)
		if locked[metaprotection.FieldCover] || current.CoverSource == "custom" {
			return nil
		}
		if current.CoverPath != newCoverPath || current.CoverSource != "" {
			if err := metaprotection.RecordRevision(tx, current, []string{metaprotection.FieldCover}, "cover_regeneration", 0); err != nil {
				return err
			}
		}
	}

	if _, err := tx.Exec(`
		INSERT INTO book_metadata (book_id, cover_path, cover_source, cover_updated_on, authors, genres, locked_fields)
		VALUES (?, ?, '', ?, '[]', '[]', '[]')
		ON CONFLICT(book_id) DO UPDATE SET
			cover_path = excluded.cover_path,
			cover_source = excluded.cover_source,
			cover_updated_on = excluded.cover_updated_on,
			metadata_updated_at = excluded.cover_updated_on
	`, bookID, newCoverPath, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	if oldCoverPath != "" && oldCoverPath != newCoverPath {
		_ = os.Remove(oldCoverPath)
	}

	return nil
}

// saveCover preserves the scanner's existing call site but routes through the shared cover helper.
func (s *Scanner) saveCover(bookID int64, data []byte) string {
	path, err := covers.SaveCoverBytes(s.coversPath, bookID, data)
	if err != nil {
		slog.Warn("Failed to save cover", "bookID", bookID, "error", err)
		return ""
	}
	return path
}

func removeCoverVariants(coversPath string, bookID int64, keepPath string) {
	extensions := []string{".jpg", ".jpeg", ".png", ".gif", ".webp"}
	for _, ext := range extensions {
		candidate := filepath.Join(coversPath, fmt.Sprintf("%d%s", bookID, ext))
		if candidate == keepPath {
			continue
		}
		_ = os.Remove(candidate)
	}
}
