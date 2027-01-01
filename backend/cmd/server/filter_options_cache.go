package main

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"cryptorum/internal/db"
)

const maxFilterOptionsCacheEntries = 64

type cachedFilterOptionsEntry struct {
	payload []byte
	etag    string
}

type filterOptionsCacheStore struct {
	revision atomic.Int64
	mu       sync.RWMutex
	db       *db.DB
	rev      int64
	entries  map[string]cachedFilterOptionsEntry
}

var globalFilterOptionsCache = newFilterOptionsCacheStore()

func newFilterOptionsCacheStore() *filterOptionsCacheStore {
	s := &filterOptionsCacheStore{
		entries: make(map[string]cachedFilterOptionsEntry),
	}
	s.revision.Store(1)
	s.rev = 1
	return s
}

func currentFilterOptionsRevision() int64 {
	return globalFilterOptionsCache.revision.Load()
}

// bumpFilterOptionsRevision invalidates cached /api/filter-options payloads
// after any catalog, metadata, or library scope mutation.
func bumpFilterOptionsRevision() {
	globalFilterOptionsCache.revision.Add(1)
}

func canCacheFilterOptionsRequest(r *http.Request) bool {
	// Reading status changes frequently during active reading without bumping
	// catalog revision; skip caching status-filtered API queries.
	return strings.TrimSpace(r.URL.Query().Get("status")) == ""
}

func isSimpleLibraryOrAllFilterScope(r *http.Request) bool {
	q := r.URL.Query()
	for _, key := range []string{
		"status", "q", "author", "series", "genre", "tags",
		"format", "publisher", "language", "pub_date",
	} {
		if strings.TrimSpace(q.Get(key)) != "" {
			return false
		}
	}
	return true
}

func filterOptionsCacheKey(r *http.Request, current *AppUser) string {
	scope := "all"
	if current != nil && !userCanAccessAllData(current) {
		scope = fmt.Sprintf("u:%d", current.ID)
	}
	return scope + "|" + r.URL.Query().Encode()
}

func computeFilterOptionsETag(rev int64, payload []byte) string {
	h := fnv.New64a()
	_, _ = h.Write(payload)
	return fmt.Sprintf(`"fo-%d-%x"`, rev, h.Sum64())
}

func (s *filterOptionsCacheStore) get(currentDB *db.DB, key string) (cachedFilterOptionsEntry, bool) {
	rev := s.revision.Load()
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db != currentDB || s.rev != rev {
		return cachedFilterOptionsEntry{}, false
	}
	entry, ok := s.entries[key]
	return entry, ok
}

func (s *filterOptionsCacheStore) set(currentDB *db.DB, expectedRev int64, key string, payload []byte) cachedFilterOptionsEntry {
	etag := computeFilterOptionsETag(expectedRev, payload)
	entry := cachedFilterOptionsEntry{
		payload: payload,
		etag:    etag,
	}

	// Do not cache if a catalog mutation occurred while this query was in flight.
	if s.revision.Load() != expectedRev {
		return entry
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revision.Load() != expectedRev {
		return entry
	}
	if s.db != currentDB || s.rev != expectedRev {
		s.db = currentDB
		s.rev = expectedRev
		s.entries = make(map[string]cachedFilterOptionsEntry)
	} else if len(s.entries) >= maxFilterOptionsCacheEntries {
		// Simple bounded eviction to keep memory small on ad-hoc search scopes.
		s.entries = make(map[string]cachedFilterOptionsEntry)
	}
	s.entries[key] = entry
	return entry
}

// parseFastJSONStringArray parses simple JSON string arrays like ["A","B"]
// without reflection overhead, falling back to encoding/json whenever escape
// sequences or non-trivial syntax appear.
func parseFastJSONStringArray(raw string) ([]string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "[]" {
		return nil, true
	}
	n := len(s)
	if n < 2 || s[0] != '[' || s[n-1] != ']' {
		return nil, false
	}
	// Fast bailout to encoding/json if any escape sequence is present.
	if strings.IndexByte(s, '\\') >= 0 {
		return nil, false
	}

	var out []string
	i := 1
	end := n - 1
	for i < end {
		for i < end && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		if i >= end {
			break
		}
		if s[i] != '"' {
			return nil, false
		}
		i++
		start := i
		for i < end && s[i] != '"' {
			if s[i] < 0x20 {
				return nil, false
			}
			i++
		}
		if i >= end || s[i] != '"' {
			return nil, false
		}
		out = append(out, s[start:i])
		i++
		for i < end && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		if i < end {
			if s[i] != ',' {
				return nil, false
			}
			i++
			// Trailing comma is invalid JSON; let json.Unmarshal reject it.
			j := i
			for j < end && (s[j] == ' ' || s[j] == '\t' || s[j] == '\n' || s[j] == '\r') {
				j++
			}
			if j >= end {
				return nil, false
			}
		}
	}
	return out, true
}

func parseMetadataStringArray(raw string) ([]string, error) {
	if values, ok := parseFastJSONStringArray(raw); ok {
		return values, nil
	}
	var values []string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil, err
	}
	return values, nil
}
