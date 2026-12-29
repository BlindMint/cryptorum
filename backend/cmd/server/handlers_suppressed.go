package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

type SuppressedBookFile struct {
	ID            int64  `json:"id"`
	LibraryID     int64  `json:"library_id"`
	LibraryName   string `json:"library_name"`
	Path          string `json:"path"`
	FileName      string `json:"file_name"`
	FileHash      string `json:"file_hash"`
	HashAlgorithm string `json:"hash_algorithm"`
	FileSize      int64  `json:"file_size"`
	BookTitle     string `json:"book_title"`
	BookAuthors   string `json:"book_authors"`
	Format        string `json:"format"`
	Reason        string `json:"reason"`
	CreatedAt     int64  `json:"created_at"`
}

// suppressBookFilesInTx records all files belonging to bookID into suppressed_book_file
// so future library scans skip them by path or content hash. Files on disk are never touched.
func suppressBookFilesInTx(tx *sql.Tx, bookID int64, reason string) error {
	if reason == "" {
		reason = "deleted"
	}

	var libraryID, ownerUserID int64
	var title, authors string
	err := tx.QueryRow(`
		SELECT b.library_id,
		       COALESCE(b.owner_user_id, 1),
		       COALESCE(bm.title, ''),
		       COALESCE(bm.authors, '[]')
		FROM book b
		LEFT JOIN book_metadata bm ON bm.book_id = b.id
		WHERE b.id = ?
	`, bookID).Scan(&libraryID, &ownerUserID, &title, &authors)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}

	type fileRow struct {
		path          string
		format        string
		size          int64
		hash          string
		hashAlgorithm string
	}
	rows, err := tx.Query(`
		SELECT path, COALESCE(format, ''), COALESCE(size, 0), COALESCE(hash, ''), COALESCE(hash_algorithm, '')
		FROM book_file
		WHERE book_id = ?
	`, bookID)
	if err != nil {
		return err
	}
	var fileRows []fileRow
	for rows.Next() {
		var f fileRow
		if scanErr := rows.Scan(&f.path, &f.format, &f.size, &f.hash, &f.hashAlgorithm); scanErr != nil {
			rows.Close()
			return scanErr
		}
		fileRows = append(fileRows, f)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	now := time.Now().Unix()
	for _, f := range fileRows {
		cleanPath := filepath.Clean(f.path)
		fileName := filepath.Base(cleanPath)
		if f.hash != "" {
			if _, err := tx.Exec(`
				DELETE FROM suppressed_book_file
				WHERE library_id = ? AND (path = ? OR file_hash = ?)
			`, libraryID, cleanPath, f.hash); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(`
				DELETE FROM suppressed_book_file
				WHERE library_id = ? AND path = ?
			`, libraryID, cleanPath); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`
			INSERT INTO suppressed_book_file (
				library_id, path, file_name, file_hash, hash_algorithm, file_size,
				book_title, book_authors, format, reason, created_at, owner_user_id
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, libraryID, cleanPath, fileName, f.hash, f.hashAlgorithm, f.size,
			title, authors, f.format, reason, now, ownerUserID); err != nil {
			return err
		}
	}
	return nil
}

func listSuppressedBooksHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	ownerClause, args := userOwnershipClause(current, "s")
	where := []string{"(" + ownerClause + ")"}

	if libIDStr := strings.TrimSpace(r.URL.Query().Get("library_id")); libIDStr != "" {
		libID, err := strconv.ParseInt(libIDStr, 10, 64)
		if err != nil {
			errorResponse(w, http.StatusBadRequest, "Invalid library_id")
			return
		}
		where = append(where, "s.library_id = ?")
		args = append(args, libID)
	}

	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" {
		pattern := "%" + strings.ToLower(q) + "%"
		where = append(where, `(
			LOWER(s.book_title) LIKE ? OR
			LOWER(s.book_authors) LIKE ? OR
			LOWER(s.file_name) LIKE ? OR
			LOWER(s.path) LIKE ? OR
			LOWER(s.format) LIKE ?
		)`)
		args = append(args, pattern, pattern, pattern, pattern, pattern)
	}

	rows, err := appDB.Query(`
		SELECT s.id, s.library_id, COALESCE(l.name, ''), s.path, s.file_name,
		       s.file_hash, s.hash_algorithm, s.file_size, s.book_title,
		       s.book_authors, s.format, s.reason, s.created_at
		FROM suppressed_book_file s
		LEFT JOIN library l ON l.id = s.library_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY s.created_at DESC, s.id DESC
	`, args...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to list removed books")
		return
	}
	defer rows.Close()

	items := []SuppressedBookFile{}
	for rows.Next() {
		var item SuppressedBookFile
		if err := rows.Scan(
			&item.ID, &item.LibraryID, &item.LibraryName, &item.Path, &item.FileName,
			&item.FileHash, &item.HashAlgorithm, &item.FileSize, &item.BookTitle,
			&item.BookAuthors, &item.Format, &item.Reason, &item.CreatedAt,
		); err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to scan removed book")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to read removed books")
		return
	}

	jsonResponse(w, http.StatusOK, items)
}

func allowSuppressedBookHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid ID")
		return
	}

	ownerClause, ownerArgs := userOwnershipClause(current, "")
	args := append([]interface{}{id}, ownerArgs...)
	res, err := appDB.Exec(`DELETE FROM suppressed_book_file WHERE id = ? AND (`+ownerClause+`)`, args...)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to allow book")
		return
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		errorResponse(w, http.StatusNotFound, "Removed book record not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func bulkAllowSuppressedBooksHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	var req struct {
		IDs       []int64 `json:"ids"`
		All       bool    `json:"all"`
		LibraryID int64   `json:"library_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		errorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	ownerClause, ownerArgs := userOwnershipClause(current, "")
	if req.All {
		args := append([]interface{}{}, ownerArgs...)
		query := `DELETE FROM suppressed_book_file WHERE (` + ownerClause + `)`
		if req.LibraryID > 0 {
			query += ` AND library_id = ?`
			args = append(args, req.LibraryID)
		}
		res, err := appDB.Exec(query, args...)
		if err != nil {
			errorResponse(w, http.StatusInternalServerError, "Failed to allow removed books")
			return
		}
		affected, _ := res.RowsAffected()
		jsonResponse(w, http.StatusOK, map[string]int64{"allowed": affected})
		return
	}

	if len(req.IDs) == 0 {
		errorResponse(w, http.StatusBadRequest, "ids array is required")
		return
	}

	placeholders := make([]string, len(req.IDs))
	args := make([]interface{}, 0, len(req.IDs)+len(ownerArgs))
	for i, id := range req.IDs {
		placeholders[i] = "?"
		args = append(args, id)
	}
	args = append(args, ownerArgs...)
	res, err := appDB.Exec(
		`DELETE FROM suppressed_book_file WHERE id IN (`+strings.Join(placeholders, ",")+`) AND (`+ownerClause+`)`,
		args...,
	)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to allow selected books")
		return
	}
	affected, _ := res.RowsAffected()
	jsonResponse(w, http.StatusOK, map[string]int64{"allowed": affected})
}
