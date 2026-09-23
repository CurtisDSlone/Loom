package search

// file-kw: index postings corpus fingerprint stale build save load search term document

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Index is a postings index over one corpus: for each term, which documents hold it and how often.
//
// This is what makes a large corpus searchable. Ratchet caches the corpus TEXT and rescores all of
// it per query, which for lcl's 30,668 documents meant 1.12 GB and 12 seconds. Postings are 18% of
// the text, and a query reads only the documents its own words appear in.
type Index struct {
	Dir      string            `json:"dir"`  // the corpus directory, relative to the root
	Docs     []IndexedDoc      `json:"docs"` // by document number
	Postings map[string][]Post `json:"postings"`
	AvgLen   float64           `json:"avgLen"`
	Stamp    Fingerprint       `json:"stamp"`
	Version  int               `json:"version"`
}

// IndexedDoc is what the index keeps about a document: enough to score it and to read it back.
type IndexedDoc struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Len   int    `json:"len"`
}

// Post is one term in one document.
type Post struct {
	Doc  int `json:"d"`
	Freq int `json:"f"`
}

// Fingerprint says whether a corpus has changed since it was indexed. Counting files and taking
// the newest modification time is cheap and catches every edit that matters; a full hash would
// cost as much as rebuilding.
type Fingerprint struct {
	Count int   `json:"count"`
	MTime int64 `json:"mtime"`
}

const IndexVersion = 1

// IndexDir is where an index lives, under the root so it is visible, deletable and portable with
// the corpus.
const IndexDir = ".index"

// Covers reports whether this index is for that corpus directory.
func (ix *Index) Covers(dir string) bool {
	return ix != nil && ix.Dir == filepath.ToSlash(dir)
}

// Build reads a corpus and returns its index.
func Build(root, dir string) (*Index, error) {
	full := filepath.Join(root, dir)
	docs, err := BuildCorpus(full)
	if err != nil {
		return nil, err
	}
	if len(docs) == 0 {
		return nil, fmt.Errorf("%s holds no documents to index", dir)
	}
	fp, err := fingerprint(full)
	if err != nil {
		return nil, err
	}
	ix := &Index{
		Dir:      filepath.ToSlash(dir),
		Postings: map[string][]Post{},
		Version:  IndexVersion,
		Stamp:    fp,
	}
	total := 0
	for i, d := range docs {
		terms := Analyze(d.Title + " " + d.Text)
		freq := map[string]int{}
		for _, w := range terms {
			freq[w]++
		}
		ix.Docs = append(ix.Docs, IndexedDoc{ID: d.ID, Title: d.Title, Len: len(terms)})
		total += len(terms)
		for w, f := range freq {
			ix.Postings[w] = append(ix.Postings[w], Post{Doc: i, Freq: f})
		}
	}
	if len(docs) > 0 {
		ix.AvgLen = float64(total) / float64(len(docs))
	}
	if ix.AvgLen == 0 {
		ix.AvgLen = 1
	}
	return ix, nil
}

// Search scores only the documents whose terms the query asked for, then reads back the best k.
func (ix *Index) Search(root, dir, query string, k int) ([]Hit, error) {
	terms := ix.queryTerms(Analyze(query))
	if len(terms) == 0 {
		return nil, nil
	}
	n := len(ix.Docs)
	scores := map[int]float64{}
	for _, w := range terms {
		posts := ix.Postings[w]
		if len(posts) == 0 {
			continue
		}
		idf := math.Log(1 + (float64(n)-float64(len(posts))+0.5)/(float64(len(posts))+0.5))
		for _, p := range posts {
			f := float64(p.Freq)
			dl := float64(ix.Docs[p.Doc].Len)
			scores[p.Doc] += idf * (f * (K1 + 1)) / (f + K1*(1-B+B*dl/ix.AvgLen))
		}
	}
	hits := make([]Hit, 0, len(scores))
	for doc, s := range scores {
		if s > 0 {
			hits = append(hits, Hit{Doc: Doc{ID: ix.Docs[doc].ID, Title: ix.Docs[doc].Title}, Score: s})
		}
	}
	hits = topK(hits, k)
	// Only the winners are read from disk, which is the point of the index.
	for i := range hits {
		b, err := os.ReadFile(filepath.Join(root, dir, hits[i].Doc.ID))
		if err != nil {
			continue
		}
		hits[i].Doc.Text = string(b)
	}
	return hits, nil
}

// queryTerms applies the same common-word rule the unindexed path uses.
func (ix *Index) queryTerms(terms []string) []string {
	n := len(ix.Docs)
	if n < CommonWordMinDocs {
		return terms
	}
	limit := int(float64(n) * CommonWordShare)
	var rare []string
	for _, w := range terms {
		if len(ix.Postings[w]) <= limit {
			rare = append(rare, w)
		}
	}
	if len(rare) > 0 {
		return rare
	}
	return terms
}

// fingerprint counts the documents and takes the newest modification time.
func fingerprint(dir string) (Fingerprint, error) {
	var fp Fingerprint
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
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
		info, err := d.Info()
		if err != nil {
			return nil
		}
		fp.Count++
		if m := info.ModTime().Unix(); m > fp.MTime {
			fp.MTime = m
		}
		return nil
	})
	return fp, err
}

// IndexPath is where the index for a corpus is stored.
func IndexPath(root, dir string) string {
	name := strings.ReplaceAll(filepath.ToSlash(dir), "/", "_") + ".json"
	return filepath.Join(root, IndexDir, name)
}

// Save writes the index.
func (ix *Index) Save(root string) error {
	p := IndexPath(root, ix.Dir)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(ix)
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o644)
}

// LoadIndex reads a saved index, or returns nil when there is none.
func LoadIndex(root, dir string) (*Index, error) {
	b, err := os.ReadFile(IndexPath(root, dir))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ix Index
	if err := json.Unmarshal(b, &ix); err != nil {
		return nil, fmt.Errorf("the index is unreadable; delete %s and build it again", IndexPath(root, dir))
	}
	if ix.Version != IndexVersion {
		return nil, nil // a stale format rebuilds rather than mis-scoring
	}
	return &ix, nil
}

// UpToDate reports whether the saved index still matches the corpus.
func (ix *Index) UpToDate(root string) bool {
	fp, err := fingerprint(filepath.Join(root, ix.Dir))
	if err != nil {
		return false
	}
	return fp == ix.Stamp
}

// Stats describes an index for `loom index`.
func (ix *Index) Stats() (docs, terms int) {
	return len(ix.Docs), len(ix.Postings)
}

// SortedTerms is for tests and debugging.
func (ix *Index) SortedTerms() []string {
	out := make([]string, 0, len(ix.Postings))
	for w := range ix.Postings {
		out = append(out, w)
	}
	sort.Strings(out)
	return out
}
