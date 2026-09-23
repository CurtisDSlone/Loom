// Package search ranks documents against a query with BM25, and keeps a postings index so a large
// corpus can be searched without reading all of it.
//
// The ranking core is Ratchet's, with the same constants and tokenizer, so a corpus moved between
// the two ranks identically.
package search

import (
	"math"
	"regexp"
	"sort"
	"strings"
)

// Doc is one searchable document: an id (its path, relative to the corpus) and its text.
type Doc struct {
	ID    string
	Title string
	Text  string
}

// Hit is one result.
type Hit struct {
	Doc   Doc
	Score float64
}

const (
	// BM25's usual parameters. Ratchet uses the same two, so rankings match.
	K1 = 1.5
	B  = 0.75

	// A word in more than this share of a corpus this size tells you nothing about which document
	// you want. Measured on a 24,537-document corpus: "how do I P/Invoke GetWindowText" matched 8,627
	// documents, with "how", "do" and "i" outweighing the words that meant something.
	CommonWordShare   = 0.10
	CommonWordMinDocs = 50
)

var tokenRe = regexp.MustCompile(`[a-z0-9_]+`)

// Tokens splits text the way both the index and a query are split.
func Tokens(text string) []string {
	return tokenRe.FindAllString(strings.ToLower(text), -1)
}

// Stem removes the few endings that change a word's form but not its meaning. It is deliberately
// light: an aggressive stemmer conflates words an operator wrote on purpose.
//
// Plurals only. "ing" and "ed" are left alone because a technical corpus is full of nouns that end
// that way - "string" is not "str", "thread" is not "thre" - and a wrong stem does not just miss a
// document, it makes a word match documents that never used it.
//
// The order matters: "ies" before "es" before "s", or "files" stems to "fil" and stops matching
// "file".
func Stem(w string) string {
	switch {
	case len(w) > 4 && strings.HasSuffix(w, "ies"):
		return w[:len(w)-3] + "y"
	case len(w) > 4 && hasAnySuffix(w, "ses", "xes", "zes", "ches", "shes"):
		return w[:len(w)-2]
	case len(w) > 3 && strings.HasSuffix(w, "s") &&
		!hasAnySuffix(w, "ss", "us", "is"):
		return w[:len(w)-1]
	}
	return w
}

func hasAnySuffix(w string, suffixes ...string) bool {
	for _, s := range suffixes {
		if strings.HasSuffix(w, s) {
			return true
		}
	}
	return false
}

// Analyze turns text into the terms that are scored.
func Analyze(text string) []string {
	toks := Tokens(text)
	out := make([]string, 0, len(toks))
	for _, t := range toks {
		out = append(out, Stem(t))
	}
	return out
}

// Rank scores documents against a query and returns the hits with a score above zero, best first.
func Rank(docs []Doc, query string, k int) []Hit {
	n := len(docs)
	if n == 0 {
		return nil
	}
	tf := make([]map[string]int, n)
	length := make([]int, n)
	df := map[string]int{}
	total := 0
	for i, d := range docs {
		terms := Analyze(d.Title + " " + d.Text)
		h := map[string]int{}
		for _, w := range terms {
			h[w]++
		}
		tf[i] = h
		length[i] = len(terms)
		total += len(terms)
		for w := range h {
			df[w]++
		}
	}
	avgdl := float64(total) / float64(n)
	if avgdl == 0 {
		avgdl = 1
	}

	terms := queryTerms(Analyze(query), df, n)
	scores := make([]Hit, 0, n)
	for i, d := range docs {
		var s float64
		for _, w := range terms {
			f := float64(tf[i][w])
			if f == 0 {
				continue
			}
			idf := math.Log(1 + (float64(n)-float64(df[w])+0.5)/(float64(df[w])+0.5))
			s += idf * (f * (K1 + 1)) / (f + K1*(1-B+B*float64(length[i])/avgdl))
		}
		if s > 0 {
			scores = append(scores, Hit{Doc: d, Score: s})
		}
	}
	return topK(scores, k)
}

// queryTerms drops words that are too common to discriminate, but only while a rarer word is on
// offer: a query made entirely of common words still has to match something.
func queryTerms(terms []string, df map[string]int, n int) []string {
	if n < CommonWordMinDocs {
		return terms
	}
	limit := int(float64(n) * CommonWordShare)
	var rare []string
	for _, w := range terms {
		if df[w] <= limit {
			rare = append(rare, w)
		}
	}
	if len(rare) > 0 {
		return rare
	}
	return terms
}

// topK sorts by score, breaking ties by id so a run is reproducible.
func topK(hits []Hit, k int) []Hit {
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Doc.ID < hits[j].Doc.ID
	})
	if k > 0 && len(hits) > k {
		hits = hits[:k]
	}
	return hits
}
