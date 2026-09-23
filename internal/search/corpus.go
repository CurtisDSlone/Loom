package search

// file-kw: corpus walk document text-file skip build find unindexed limit directory

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// MaxUnindexedDocs is how many documents may be ranked by reading them all.
//
// Measured on lcl's corpus: 1,000 documents take 0.6s, 9,990 take 2.4s, and 48,210 take 12.1s and
// 1.12 GB. Past this a search has to use an index, and refusing is better than a run that stalls
// for a quarter of a minute with no explanation.
const MaxUnindexedDocs = 1000

// textExt are the extensions a corpus is built from. Everything else is skipped: a binary read as
// text produces tokens that match nothing and cost memory.
var textExt = map[string]bool{
	".md": true, ".txt": true, ".yaml": true, ".yml": true, ".json": true,
	".go": true, ".py": true, ".sh": true, ".c": true, ".h": true, ".cpp": true,
	".hpp": true, ".cs": true, ".rs": true, ".js": true, ".ts": true, ".sql": true,
	".toml": true, ".ini": true, ".cfg": true, ".rst": true, ".adoc": true,
}

// skipDir are directories that never hold a corpus worth searching.
var skipDir = map[string]bool{
	".git": true, ".index": true, "node_modules": true, "vendor": true,
	"bin": true, "obj": true, "target": true, "__pycache__": true, ".venv": true,
}

// BuildCorpus reads every text document under dir, one document per file.
func BuildCorpus(dir string) ([]Doc, error) {
	var docs []Doc
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%s is not a directory to search", dir)
	}
	err = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // an unreadable entry is skipped, not fatal
		}
		if d.IsDir() {
			if skipDir[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !textExt[strings.ToLower(filepath.Ext(d.Name()))] {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return nil
		}
		docs = append(docs, Doc{ID: filepath.ToSlash(rel), Title: d.Name(), Text: string(b)})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(docs, func(i, j int) bool { return docs[i].ID < docs[j].ID })
	return docs, nil
}

// Find ranks the documents under root/dir against a query and returns the best k.
//
// With an index it reads only the documents the query's words appear in. Without one it reads the
// corpus, which is refused past MaxUnindexedDocs.
func Find(root, dir, query string, k int, idx *Index) ([]Hit, error) {
	full := filepath.Join(root, dir)
	if idx != nil && idx.Covers(dir) {
		return idx.Search(root, dir, query, k)
	}
	docs, err := BuildCorpus(full)
	if err != nil {
		return nil, err
	}
	if len(docs) > MaxUnindexedDocs {
		return nil, fmt.Errorf(
			"%s holds %d documents, more than the %d that can be searched without an index; run `loom index %s`",
			dir, len(docs), MaxUnindexedDocs, dir)
	}
	return Rank(docs, query, k), nil
}
