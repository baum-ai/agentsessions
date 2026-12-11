package titles

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/baum-ai/agentsessions/cursortranscript"
	"github.com/baum-ai/agentsessions/sqliteread"
)

type cursorScanner struct {
	storeCache map[string]cachedTitles
	cliCache   map[string]cachedTitles
}

func newCursorScanner() *cursorScanner {
	return &cursorScanner{
		storeCache: map[string]cachedTitles{},
		cliCache:   map[string]cachedTitles{},
	}
}

func (c *cursorScanner) scan(storePath, projectsDir string, out map[string]string) {
	if storePath != "" {
		c.scanIDEStore(storePath, out)
	}
	if projectsDir != "" {
		c.scanCLITranscripts(projectsDir, out)
	}
}

func (c *cursorScanner) scanIDEStore(storePath string, out map[string]string) {
	stamp, ok := dbStamp(storePath)
	if !ok {
		return
	}
	if cached, hit := c.storeCache[storePath]; hit && cached.stamp == stamp {
		for k, v := range cached.titles {
			out[k] = v
		}
		return
	}

	db, err := sqliteread.Open(storePath)
	if err != nil {
		return
	}
	defer db.Close()

	titles := map[string]string{}

	if _, ok := db.Table("composerHeaders"); ok {
		_ = db.Scan("composerHeaders", func(row sqliteread.Row) error {
			id, ok := row.Text("composerId")
			if !ok || id == "" {
				return nil
			}
			raw, ok := row.Text("value")
			if !ok || raw == "" {
				return nil
			}
			var hdr struct {
				Name string `json:"name"`
			}
			if json.Unmarshal([]byte(raw), &hdr) == nil {
				if name := SanitizeTitle(hdr.Name); name != "" {
					titles[id] = name
				}
			}
			return nil
		})
	}

	if _, ok := db.Table("cursorDiskKV"); ok {
		_ = db.ScanPrefix("cursorDiskKV", "key", "composerData:", func(row sqliteread.Row) error {
			key, ok := row.Text("key")
			if !ok {
				return nil
			}
			id := strings.TrimPrefix(key, "composerData:")
			if id == "" || titles[id] != "" {
				return nil
			}
			raw, ok := row.Text("value")
			if !ok || raw == "" {
				return nil
			}
			var cd struct {
				Name string `json:"name"`
			}
			if json.Unmarshal([]byte(raw), &cd) == nil {
				if name := SanitizeTitle(cd.Name); name != "" {
					titles[id] = name
				}
			}
			return nil
		})
	}

	c.storeCache[storePath] = cachedTitles{stamp: stamp, titles: titles}
	for k, v := range titles {
		out[k] = v
	}
}

func (c *cursorScanner) scanCLITranscripts(projectsDir string, out map[string]string) {
	found, err := cursortranscript.DiscoverCLITranscripts([]string{projectsDir}, time.Time{})
	if err != nil {
		return
	}
	for _, s := range found {
		if s.SessionID == "" || out[s.SessionID] != "" {
			continue
		}
		stamp := s.ModifiedAt.String()
		if cached, hit := c.cliCache[s.Path]; hit && cached.stamp == stamp {
			if title := cached.titles[s.SessionID]; title != "" {
				out[s.SessionID] = title
			}
			continue
		}
		title := truncateTitle(SanitizeTitle(cursortranscript.FirstCLITitle(s.Path)), 60)
		c.cliCache[s.Path] = cachedTitles{
			stamp:  stamp,
			titles: map[string]string{s.SessionID: title},
		}
		if title != "" {
			out[s.SessionID] = title
		}
	}
}

func truncateTitle(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
