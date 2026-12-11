package agentsessions

import (
	"slices"
	"strings"
	"sync"

	"github.com/baum-ai/agentsessions/session"
)

var (
	generationMarkersMu sync.RWMutex
	generationMarkers   []string
)

// RegisterGenerationRunMarker adds a prompt prefix marker used to identify
// automated/internal generation runs that callers want to distinguish from
// interactive user sessions. By default no markers are registered.
func RegisterGenerationRunMarker(marker string) {
	if marker == "" {
		return
	}
	generationMarkersMu.Lock()
	defer generationMarkersMu.Unlock()
	if !slices.Contains(generationMarkers, marker) {
		generationMarkers = append(generationMarkers, marker)
	}
}

// SetGenerationRunMarkers replaces all registered generation-run prompt
// markers.
func SetGenerationRunMarkers(markers ...string) {
	generationMarkersMu.Lock()
	defer generationMarkersMu.Unlock()
	generationMarkers = generationMarkers[:0]
	for _, m := range markers {
		if m != "" && !slices.Contains(generationMarkers, m) {
			generationMarkers = append(generationMarkers, m)
		}
	}
}

// HasPromptMarker reports whether any user input of graph's top-level session
// begins with marker (ignoring leading whitespace). A prompt that only
// mentions marker further in does not count.
func HasPromptMarker(graph *session.Graph, marker string) bool {
	if marker == "" {
		return false
	}
	root := Root(graph)
	if root == nil {
		return false
	}
	for _, input := range graph.UserInputs {
		if input.SessionID == root.ID && strings.HasPrefix(strings.TrimSpace(input.Text), marker) {
			return true
		}
	}
	return false
}

// IsGenerationRun reports whether graph's top-level session begins with any
// marker registered via RegisterGenerationRunMarker.
func IsGenerationRun(graph *session.Graph) bool {
	generationMarkersMu.RLock()
	markers := slices.Clone(generationMarkers)
	generationMarkersMu.RUnlock()
	for _, m := range markers {
		if HasPromptMarker(graph, m) {
			return true
		}
	}
	return false
}
