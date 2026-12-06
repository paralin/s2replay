// Package parserdigest computes the canonical SHA-256 digest of the parser and
// analysis source files.
package parserdigest

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Compute hashes the Go module files and non-test source files in the root,
// analysis, and protocol packages under root. Standalone tools under cmd/,
// scripts/, generator/, documentation, and gitignored directories are excluded
// so changes to them do not invalidate parser provenance.
func Compute(root string) (string, error) {
	names := []string{"go.mod", "go.sum"}

	if err := collectDir(root, ".", false, &names); err != nil {
		return "", err
	}
	if err := collectDir(root, "analysis", false, &names); err != nil {
		return "", err
	}
	if err := collectDir(root, "protocol", true, &names); err != nil {
		return "", err
	}

	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			return "", err
		}
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// collectDir appends the repo-relative slash paths of non-test Go files (and
// proto files when includeProto is set) directly inside relDir under root.
func collectDir(root, relDir string, includeProto bool, names *[]string) error {
	entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(relDir)))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		ext := filepath.Ext(name)
		isGo := ext == ".go" && !strings.HasSuffix(name, "_test.go") && (relDir != "." || name != "identity.go")
		isProto := includeProto && ext == ".proto"
		if !isGo && !isProto {
			continue
		}
		if relDir == "." {
			*names = append(*names, name)
		} else {
			*names = append(*names, relDir+"/"+name)
		}
	}
	return nil
}
