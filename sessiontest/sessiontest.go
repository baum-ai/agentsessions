// Package sessiontest locates shared testdata fixtures inside the
// agentsessions module for downstream test suites. Import only from _test.go
// files.
package sessiontest

import (
	"path/filepath"
	"runtime"
)

// ModuleRoot returns the root directory of the agentsessions module on disk.
func ModuleRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return ""
	}
	return filepath.Dir(filepath.Dir(file))
}

// Testdata returns the path to <pkg>/testdata/<elems...> inside the
// agentsessions module.
func Testdata(pkg string, elems ...string) string {
	parts := make([]string, 0, 3+len(elems))
	parts = append(parts, ModuleRoot(), pkg, "testdata")
	parts = append(parts, elems...)
	return filepath.Join(parts...)
}
