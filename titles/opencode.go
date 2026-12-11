package titles

import (
	"strings"

	"github.com/baum-ai/agentsessions/opencodetranscript"
)

type openCodeScanner struct {
	cache map[string]cachedTitles
}

func newOpenCodeScanner() *openCodeScanner {
	return &openCodeScanner{cache: map[string]cachedTitles{}}
}

func (o *openCodeScanner) scan(dbPath string, out map[string]string) {
	if dbPath == "" {
		return
	}
	stamp, ok := dbStamp(dbPath)
	if !ok {
		return
	}
	if cached, hit := o.cache[dbPath]; hit && cached.stamp == stamp {
		for k, v := range cached.titles {
			out[k] = v
		}
		return
	}

	// opencodetranscript.Open uses sqliteread (WAL-safe, read-only) and reads
	// both OpenCode v2 (session_v2) and OpenCode v1 (session) tables.
	store, err := opencodetranscript.Open(dbPath)
	if err != nil {
		return
	}
	defer store.Close()

	titles := map[string]string{}
	for _, sess := range store.Sessions() {
		if sess.ID == "" {
			continue
		}
		t := SanitizeTitle(sess.Title)
		if t == "" || isOpenCodePlaceholder(t) {
			continue
		}
		titles[sess.ID] = t
	}
	o.cache[dbPath] = cachedTitles{stamp: stamp, titles: titles}
	for k, v := range titles {
		out[k] = v
	}
}

func isOpenCodePlaceholder(title string) bool {
	return strings.HasPrefix(title, "New session - ") || strings.HasPrefix(title, "Child session - ")
}
