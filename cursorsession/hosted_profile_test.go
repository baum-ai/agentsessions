package cursorsession

import (
	"time"

	"github.com/baum-ai/agentsessions/cursortranscript"
	"github.com/baum-ai/agentsessions/session"
	"github.com/baum-ai/agentsessions/traceprocessing"
)

func hostedBuild(tree *cursortranscript.Tree) (*session.Graph, *Report, error) {
	return BuildWith(tree, traceprocessing.Hosted)
}
func hostedBuildPortable(sessionID, path string, records []cursortranscript.PortableRecord, validFrom time.Time) (*session.Graph, *PortableReport, error) {
	return BuildPortableWith(sessionID, path, records, validFrom, traceprocessing.Hosted)
}

const corpusEnv = "BAUM_CURSOR_STORE"
