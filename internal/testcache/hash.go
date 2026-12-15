// Package testcache is the node cache of `jst test` (docs/design/land.md section 7.3): a node's
// hash over path-free material, entries stored as content-addressed files under the machine's
// cache root, failure markers, the bound on the number of entries, the cache-clean check of a
// checkout and memoised toolchain commands. It takes plain inputs and knows nothing of how a graph
// of scopes runs; the caller decides when to look up, write or mark a failure.
package testcache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/receipts"
	"github.com/zima-oss/jackstay/internal/version"
)

// Schema is the version of the hash's material: a new schema gives every node a new hash.
const Schema = 1

// extraFileLimit bounds one extra file read into the hash.
const extraFileLimit = 64 << 20

// NoHash says why a node has no hash, so no cache: the caller says it as `cache=off (why)`.
type NoHash struct{ Why string }

func (noHash *NoHash) Error() string { return noHash.Why }

func noHash(format string, args ...any) error { return &NoHash{Why: fmt.Sprintf(format, args...)} }

// Blob is one tracked file at HEAD: its mode, its object id and its path from the root. The hash
// takes these from git, so no file is read.
type Blob struct {
	Mode string `json:"mode"`
	ID   string `json:"id"`
	Path string `json:"path"`
}

// ToolOutput is one toolchain command and what it printed.
type ToolOutput struct {
	Command []string `json:"command"`
	Said    string   `json:"said"`
}

// Base is what a `{base}` in a node's words reads: the base's tip and its merge base with HEAD.
type Base struct {
	Tip       string `json:"tip"`
	MergeBase string `json:"merge_base"`
}

// Material is everything a node's hash covers. Nothing in it may hold an absolute path of the
// checkout, and HEAD's commit is not in it: two commits with the same inputs share a hash.
type Material struct {
	Schema   int    `json:"schema"`
	Jackstay string `json:"jackstay"`
	// Definition is the node's definition with only path-free tokens: its words with the
	// placeholders resolved except the per-run ones ({report}, {report_dir}), which stay as
	// tokens; cwd relative to the root; env; the judge and its settings; timeout; leftovers;
	// requires.
	Definition map[string]any `json:"definition"`
	// Inputs are the tracked files of receipts.inputs less exclude (Select over Tree).
	Inputs []Blob `json:"inputs"`
	// ExtraFiles are receipts.extra_files by path, each the SHA-256 of its content (ExtraFiles).
	ExtraFiles map[string]string `json:"extra_files"`
	// Environment is what the receipts key reads of the machine: the system, the machine kind,
	// the output of receipts.toolchain, the variables matching receipts.env, make variables.
	Environment any               `json:"environment"`
	Refs        map[string]string `json:"refs"`
	MergeBases  map[string]string `json:"merge_bases"`
	Base        *Base             `json:"base,omitempty"`
	// Toolchain is the node's own toolchain commands and their outputs.
	Toolchain []ToolOutput `json:"toolchain"`
	// Deps are the hashes of the node's deps in declared order; a composite dep gives its deps'.
	Deps []string `json:"deps"`
}

// Hash is the SHA-256, as hex, of material (Schema and, when empty, jackstay's version filled in;
// inputs sorted by path). root is the checkout the material was read in: a material that names
// it is refused, since every copy of a commit has its own path and would get a hash of its own.
func Hash(material Material, root string) (string, Material, error) {
	material.Schema = Schema
	if material.Jackstay == "" {
		material.Jackstay = version.Version
	}
	material.Inputs = slices.Clone(material.Inputs)
	slices.SortFunc(material.Inputs, func(left, right Blob) int { return strings.Compare(left.Path, right.Path) })
	material.Deps = slices.Clone(material.Deps)
	data, err := json.Marshal(material)
	if err != nil {
		return "", material, noHash("the hash's material cannot be written: %v", err)
	}
	for _, place := range rootSpellings(root) {
		quoted, _ := json.Marshal(place)
		if bytes.Contains(data, bytes.Trim(quoted, `"`)) {
			return "", material, noHash("the definition names the checkout's own path %s", place)
		}
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), material, nil
}

// InputsSummary is a material's inputs as an entry keeps them: their count and a digest.
type InputsSummary struct {
	Count  int    `json:"count"`
	Digest string `json:"digest"`
}

// Explanation is a material as an entry keeps it, so the entry stays small whatever the number
// of inputs: every field but the inputs, which are summarised.
type Explanation struct {
	Material
	Inputs InputsSummary `json:"inputs"`
}

// Explain is material as an entry keeps it (Explanation).
func Explain(material Material) *Explanation {
	blobs := slices.Clone(material.Inputs)
	slices.SortFunc(blobs, func(left, right Blob) int { return strings.Compare(left.Path, right.Path) })
	digest := sha256.New()
	for _, blob := range blobs {
		fmt.Fprintf(digest, "%s %s %s\x00", blob.Mode, blob.ID, blob.Path)
	}
	material.Inputs = nil
	return &Explanation{Material: material, Inputs: InputsSummary{Count: len(blobs), Digest: hex.EncodeToString(digest.Sum(nil))}}
}

// rootSpellings are the ways root may be written: as given and with its links resolved.
func rootSpellings(root string) []string {
	if root == "" || root == "/" {
		return nil
	}
	spellings := []string{filepath.Clean(root)}
	if resolved, err := filepath.EvalSymlinks(root); err == nil && resolved != spellings[0] {
		spellings = append(spellings, resolved)
	}
	return spellings
}

// Relative is dir as a path from root ("." for the root itself), so a cwd enters the hash without
// the checkout's place. A dir outside root has no relative form and so no hash.
func Relative(root, dir string) (string, error) {
	resolve := func(place string) string {
		if resolved, err := filepath.EvalSymlinks(place); err == nil {
			return resolved
		}
		return filepath.Clean(place)
	}
	relative, err := filepath.Rel(resolve(root), resolve(dir))
	if err != nil || !filepath.IsLocal(relative) && relative != "." {
		return "", noHash("the folder %s is outside the checkout", dir)
	}
	return filepath.ToSlash(relative), nil
}

// Tree lists HEAD's tracked files with one `git ls-tree`; a run reads it once and gives each
// node its slice (Select).
func Tree(ctx context.Context, root string) ([]Blob, error) {
	out, err := gitcli.Git{Dir: root}.Run(ctx, "ls-tree", "-r", "-z", "--full-tree", "HEAD")
	if err != nil {
		return nil, noHash("git could not list HEAD's files: %v", err)
	}
	var blobs []Blob
	for _, record := range strings.Split(string(out), "\x00") {
		if record == "" {
			continue
		}
		head, name, found := strings.Cut(record, "\t")
		fields := strings.Fields(head)
		if !found || len(fields) != 3 {
			return nil, noHash("git listed HEAD's files in a form not understood: %q", record)
		}
		blobs = append(blobs, Blob{Mode: fields[0], ID: fields[2], Path: name})
	}
	return blobs, nil
}

// Select is the blobs under inputs (each a path from the root: a file, a folder, or "." for all)
// less those exclude leaves out (receipts.Excluded's patterns).
func Select(blobs []Blob, inputs, exclude []string) []Blob {
	var chosen []Blob
	for _, blob := range blobs {
		if under(blob.Path, inputs) && !receipts.Excluded(blob.Path, exclude) {
			chosen = append(chosen, blob)
		}
	}
	return chosen
}

// SelectMatching is Select for a scope's own `inputs`, each a path as for Select or a glob as
// receipts.Excluded reads one (`docs/**`), with or without a leading `./`.
func SelectMatching(blobs []Blob, inputs, exclude []string) []Blob {
	globs := make([]string, 0, len(inputs))
	for _, input := range inputs {
		globs = append(globs, strings.TrimPrefix(input, "./"))
	}
	var chosen []Blob
	for _, blob := range blobs {
		if (under(blob.Path, inputs) || receipts.Excluded(blob.Path, globs)) && !receipts.Excluded(blob.Path, exclude) {
			chosen = append(chosen, blob)
		}
	}
	return chosen
}

func under(name string, inputs []string) bool {
	for _, input := range inputs {
		input = strings.TrimSuffix(strings.TrimPrefix(input, "./"), "/")
		if input == "." || input == "" || name == input || strings.HasPrefix(name, input+"/") {
			return true
		}
	}
	return false
}

// ExtraFiles are the SHA-256 of each named file's content (paths from root), "absent" for a file
// that is not there. A name outside the checkout has no hash.
func ExtraFiles(root string, names []string) (map[string]string, error) {
	digests := make(map[string]string, len(names))
	for _, name := range names {
		if !filepath.IsLocal(name) {
			return nil, noHash("an extra file must be a plain path inside the checkout: %s", name)
		}
		data, err := durable.ReadLimited(filepath.Join(root, name), extraFileLimit)
		switch {
		case errors.Is(err, os.ErrNotExist):
			digests[name] = "absent"
		case err != nil:
			return nil, noHash("the extra file %s cannot be read: %v", name, err)
		default:
			digest := sha256.Sum256(data)
			digests[name] = hex.EncodeToString(digest[:])
		}
	}
	return digests, nil
}
