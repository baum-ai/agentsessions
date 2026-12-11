package claudecode

import (
	"time"

	"github.com/baum-ai/agentsessions/collector/model"
	"github.com/baum-ai/agentsessions/traceprocessing"
)

func hostedFindSessions(dir string, roots []string) ([]model.Session, model.ScanReport, error) {
	return FindSessionsWith(dir, roots, time.Time{}, traceprocessing.Hosted)
}
