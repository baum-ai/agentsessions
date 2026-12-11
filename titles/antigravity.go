package titles

import "github.com/baum-ai/agentsessions/antigravitytranscript"

type antigravityScanner struct {
	cache map[string]cachedTitles
}

func newAntigravityScanner() *antigravityScanner {
	return &antigravityScanner{cache: map[string]cachedTitles{}}
}

func (a *antigravityScanner) scan(dbPaths []string, out map[string]string) {
	for _, dbPath := range dbPaths {
		a.scanOne(dbPath, out)
	}
}

func (a *antigravityScanner) scanOne(dbPath string, out map[string]string) {
	stamp, ok := dbStamp(dbPath)
	if !ok {
		return
	}
	if cached, hit := a.cache[dbPath]; hit && cached.stamp == stamp {
		for k, v := range cached.titles {
			out[k] = v
		}
		return
	}

	store, err := antigravitytranscript.Open(dbPath)
	if err != nil {
		return
	}
	defer store.Close()

	titles := map[string]string{}
	for _, s := range store.Summaries() {
		if s.ID == "" {
			continue
		}
		if t := SanitizeTitle(s.Title); t != "" {
			titles[s.ID] = t
		}
	}
	a.cache[dbPath] = cachedTitles{stamp: stamp, titles: titles}
	for k, v := range titles {
		out[k] = v
	}
}
